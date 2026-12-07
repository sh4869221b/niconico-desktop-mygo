package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/egoist/mygo/ui"
)

func TestCatalogThumbnails(t *testing.T) {
	const preview = "https://img.cdn.nimg.jp/s/nicovideo/thumbnails/9/9.original/r320x180l.webp?key=fixture"
	for _, tc := range []struct{ target, response string }{
		{home + "search/猫", `{"items":[{"id":"sm9","thumbnail":{"listingUrl":"` + preview + `"}}]}`},
		{home + "mylist/3", `{"mylist":{"items":[{"watchId":"sm9","video":{"title":"動画","thumbnail":{"listingUrl":"` + preview + `"}}}]}}`},
		{mylists + "#/3", `{"mylist":{"items":[{"video":{"id":"sm9","thumbnail":{"listingUrl":"` + preview + `"}}}]}}`},
		{home + "user/123/mylist", `{"mylists":[{"id":3,"isPublic":true,"sampleItems":[{"video":{"thumbnail":{"listingUrl":"` + preview + `"}}}]}]}`},
		{mylists, `{"mylists":[{"id":3,"sampleItems":[{"video":{"thumbnail":{"listingUrl":"` + preview + `"}}}]}]}`},
	} {
		t.Run(tc.target, func(t *testing.T) {
			c := newCatalog(func(string) (*http.Cookie, error) {
				return &http.Cookie{Name: "user_session", Value: "fixture", Secure: true}, nil
			})
			c.http.Transport = requestFunc(func(r *http.Request) (*http.Response, error) {
				if route := routeFor(tc.target); (route.kind == screenUserLists || route.kind == screenOwnLists) && r.URL.Query().Get("sampleItemCount") != "1" {
					t.Fatal("directory request did not ask for cover samples")
				}
				return testResponse(200, `{"meta":{"status":200},"data":`+tc.response+`}`), nil
			})
			page, err := c.load(t.Context(), routeFor(tc.target))
			if err != nil || len(page.items) != 1 || page.items[0].thumbnail != preview {
				t.Fatalf("thumbnail data = %+v, %v", page, err)
			}
		})
	}
}

func TestThumbnailFetch(t *testing.T) {
	const target = "https://nicovideo.cdn.nimg.jp/thumbnails/9/9"
	for _, raw := range []string{
		"https://example.com/thumbnails/9/9", "https://nicovideo.cdn.nimg.jp.evil.example/thumbnails/9/9",
		"https://user@nicovideo.cdn.nimg.jp/thumbnails/9/9", "https://nicovideo.cdn.nimg.jp:446/thumbnails/9/9",
	} {
		if normalizeThumbnailURL(raw) != "" {
			t.Errorf("accepted %q", raw)
		}
	}
	if got := normalizeThumbnailURL("http" + target[5:]); got != target {
		t.Fatalf("HTTP thumbnail normalized to %q", got)
	}
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	s := newThumbnails(nil)
	calls := 0
	s.client.Transport = requestFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != target || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Fatalf("unexpected thumbnail request: %s", r.URL)
		}
		if calls == 2 {
			resp := testResponse(302, "")
			resp.Header.Set("Location", "https://example.com/")
			return resp, nil
		}
		return testResponse(200, data.String()), nil
	})
	decoded := fetchThumbnail(t.Context(), s.client, target)
	if decoded == nil {
		t.Fatal("thumbnail did not decode")
	}
	if w, h := decoded.Size(); w != 320 || h != 180 {
		t.Fatalf("thumbnail dimensions %d x %d", w, h)
	}
	if fetchThumbnail(t.Context(), s.client, target) != nil || calls != 2 {
		t.Fatal("redirected thumbnail was followed")
	}
}

type finalThumbnailBytes struct {
	*bytes.Reader
	atEnd func()
}

func (r finalThumbnailBytes) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n != 0 && r.Reader.Len() == 0 {
		r.atEnd()
	}
	return n, err
}

func TestThumbnailCancelsAfterReceivingTheLastByte(t *testing.T) {
	const target = "https://nicovideo.cdn.nimg.jp/thumbnails/9/9"
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 1920, 1080))); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	client := &http.Client{Transport: requestFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(finalThumbnailBytes{bytes.NewReader(data.Bytes()), cancel})}, nil
	})}
	if got := fetchThumbnail(ctx, client, target); got != nil || ctx.Err() != context.Canceled || calls != 1 {
		t.Fatalf("finished body did not stop before decoding: bitmap=%v, err=%v, calls=%d", got != nil, ctx.Err(), calls)
	}
	got := fetchThumbnail(t.Context(), client, target)
	if got == nil || calls != 2 {
		t.Fatalf("same URL did not decode on the next uncanceled request: calls=%d", calls)
	}
	if w, h := got.Size(); w != 320 || h != 180 {
		t.Fatalf("uncanceled thumbnail dimensions %d x %d", w, h)
	}
}

func TestThumbnailRejectsFailedAndOversizedResponses(t *testing.T) {
	const target = "https://nicovideo.cdn.nimg.jp/thumbnails/9/9"
	for _, tc := range []struct {
		name   string
		code   int
		body   string
		length int64
	}{
		{name: "HTTP error", code: 503},
		{name: "declared size exceeds limit", code: 200, length: thumbnailByteLimit + 1},
		{name: "actual size exceeds limit", code: 200, body: string(make([]byte, thumbnailByteLimit+1)), length: -1},
		{name: "malformed image", code: 200, body: "not an image"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: requestFunc(func(req *http.Request) (*http.Response, error) {
				resp := testResponse(tc.code, tc.body)
				resp.ContentLength = tc.length
				return resp, nil
			})}
			if fetchThumbnail(t.Context(), client, target) != nil {
				t.Fatal("invalid thumbnail response produced a bitmap")
			}
		})
	}
}

func TestThumbnailCancelledViewportJobsDoNotHideVisibleRows(t *testing.T) {
	tagBackSynctest(t, func(t *testing.T) {
		var pngData bytes.Buffer
		if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 640, 360))); err != nil {
			t.Fatal(err)
		}
		release := make(chan struct{})
		var releaseOnce sync.Once
		finishReads := func() { releaseOnce.Do(func() { close(release) }) }
		defer finishReads()
		queue := make(chan func(), 16)
		s := newThumbnails(func() {})
		s.dispatch = func(fn func()) { queue <- fn }
		var mu sync.Mutex
		counts := make(map[string]int)
		s.client.Timeout = 0
		s.client.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
			mu.Lock()
			counts[req.URL.String()]++
			mu.Unlock()
			// Even if canceled, return the valid final bytes. This makes
			// the worker reach the exact decode handoff under test.
			body := finalThumbnailBytes{bytes.NewReader(pngData.Bytes()), func() { <-release }}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
		})
		items := make([]card, 50)
		for i := range items {
			items[i] = card{link: fmt.Sprintf("%swatch/sm%d", home, i+1), title: fmt.Sprintf("Fixture %02d", i),
				thumbnail: fmt.Sprintf("https://nicovideo.cdn.nimg.jp/thumbnails/fixture/%d", i)}
		}
		app := &browser{navigation: []screenRoute{routeFor(home + "mylist/3")}, result: catalogPage{items: items},
			thumbnails: s, closeHelpAcknowledged: true}
		view := ui.NewTester(app.draw, 960, 680)
		pump := func() {
			for {
				synctest.Wait()
				select {
				case fn := <-queue:
					fn()
				default:
					view.Frame()
					return
				}
			}
		}
		pump()
		first, ok := view.AccessNamed(items[0].title)
		target := items[0].thumbnail
		if !ok || len(s.active) != thumbnailWorkers || s.active[target] == nil {
			t.Fatal("starting viewport did not fill the thumbnail worker slots")
		}
		x, y := first.Bounds.X+10, first.Bounds.Y+10
		for range 3 {
			view.Scroll(ui.Point{X: x, Y: y}, 0, 760)
		}
		pump()
		if len(s.wanted) == 0 || s.wanted[0] == target || s.active[target] == nil {
			t.Fatal("viewport did not change while cancelled work was still active")
		}
		visible := s.wanted[0]
		finishReads()
		pump()
		if s.image(visible) == nil || s.image(target) != nil || s.failed(target) {
			t.Fatal("obsolete requests polluted the cache or prevented the visible image from loading")
		}
		for range 3 {
			view.Scroll(ui.Point{X: x, Y: y}, 0, -760)
		}
		pump()
		mu.Lock()
		firstRequests, visibleRequests := counts[target], counts[visible]
		mu.Unlock()
		if s.image(target) == nil || firstRequests != 2 || visibleRequests != 1 {
			t.Fatalf("returning did not fetch exactly the previously canceled image: first=%d visible=%d", firstRequests, visibleRequests)
		}
	})
}

func TestThumbnailViewportAndCache(t *testing.T) {
	s := newThumbnails(nil)
	var contexts []context.Context
	for i := range thumbnailWorkers {
		ctx, cancel := context.WithCancel(t.Context())
		contexts = append(contexts, ctx)
		s.active[strconv.Itoa(i)] = cancel
	}
	s.setVisible([]card{{thumbnail: "2"}, {thumbnail: "new"}, {thumbnail: "2"}})
	if len(s.active) != thumbnailWorkers || len(s.wanted) != 2 || s.wanted[0] != "2" || s.wanted[1] != "new" {
		t.Fatalf("unexpected viewport: %v, %d jobs", s.wanted, len(s.active))
	}
	for i, ctx := range contexts {
		if (ctx.Err() == nil) != (i == 2) {
			t.Errorf("request %d cancel state: %v", i, ctx.Err())
		}
	}
	for i := range thumbnailCacheSize {
		s.store(strconv.Itoa(i), nil)
	}
	_ = s.image("0")
	s.store("new", nil)
	if _, exists := s.cache["1"]; exists || len(s.cache) != thumbnailCacheSize {
		t.Fatal("cache did not evict the least recently used entry")
	}
}

func TestCatalogRendersThumbnailInLightAndDark(t *testing.T) {
	const target = "https://nicovideo.cdn.nimg.jp/thumbnails/9/9"
	want := color.RGBA{R: 0x29, G: 0xcf, B: 0x78, A: 255}
	preview := image.NewRGBA(image.Rect(0, 0, 112, 63))
	for y := range 63 {
		for x := range 112 {
			preview.SetRGBA(x, y, want)
		}
	}
	for _, theme := range []*ui.Theme{ui.LightTheme(), ui.DarkTheme()} {
		r := routeFor(home + "mylist/3")
		app := browser{
			navigation: []screenRoute{r},
			result: catalogPage{title: "マイリスト", items: []card{
				{link: home + "watch/sm9", title: "画像のある動画", thumbnail: target},
				{link: home + "watch/sm10", title: "画像のない動画"},
			}},
			thumbnails:  newThumbnails(nil),
			showLibrary: true,
			closed:      true,
		}
		view := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(theme)
			app.draw()
		}, 640, 520)
		app.thumbnails.store(target, ui.NewBitmap(preview))
		view.Frame()
		rendered := view.Image()
		found := false
		for y := range rendered.Bounds().Dy() {
			for x := range rendered.Bounds().Dx() {
				found = found || rendered.RGBAAt(x, y) == want
			}
		}
		if !found {
			t.Fatal("thumbnail pixels are missing")
		}
		view.Scroll(ui.Point{X: 490, Y: 430}, 0, 240)
		if err := view.Click("画像のない動画"); err != nil {
			t.Fatal(err)
		}
		if app.navigation[app.index].target != home+"watch/sm10" {
			t.Fatal("missing thumbnail prevented opening a video")
		}
	}
}
