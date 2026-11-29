package main

import (
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// This covers the app's native accessibility tree and keyboard route only.
// Windows UIA focus events and Narrator/NVDA speech need the real-machine run.
func TestTagTransitionKeepsNativeResultKeyboardAccessible(t *testing.T) {
	const tag = "初音ミク + ロック"
	b, view := detailWithTagForTransitionTest(tag)
	view.UseScreenReader()
	label := "タグ検索 " + tag
	focus := func(name string) {
		t.Helper()
		for range 80 {
			if view.Focused(name) {
				return
			}
			view.Key(0, ui.KeyTab)
		}
		t.Fatalf("keyboard did not reach %q", name)
	}
	focus(label)
	info, ok := view.Access(label)
	if !ok || info.Role != ui.RoleButton || !info.Focused || !info.Focusable || info.Description != tag {
		t.Fatalf("tag lacks accessible activation: %+v", info)
	}
	view.Key(0, ui.KeyEnter)
	if r := b.navigation[b.index]; r.kind != screenSearch || r.key != tag || accountSearchParameters(r).Get("tag") != tag {
		t.Fatalf("tag opened wrong route: %+v", r)
	}
	view.Frame()
	if info, ok := view.Access("タグ検索結果 " + tag); !ok || info.Role != ui.RoleHeading || !info.Focused {
		view.Key(0, ui.KeyTab)
		t.Fatalf("keyboard activation did not focus the result heading during loading: focused=%t, next Tab on Back=%t", info.Focused, view.Focused("戻る"))
	}
	if got := view.Announcements(); !slices.Equal(got, []string{"読み込み中…"}) {
		t.Fatalf("opening tag results queued %v", got)
	}
	view.Key(0, ui.KeyTab)
	if view.Focused("戻る") || view.Focused("タグ検索結果 "+tag) {
		t.Fatal("Tab did not advance from the result heading into the results")
	}
	view.Key(ui.Ctrl, ui.KeyL)
	// The async loader is disabled. Supply the completed result it would publish.
	b.presentNativeResult(catalogPage{title: tag, items: []card{{title: "検証結果の動画", link: home + "watch/sm9"}}}, nil)
	view.Frame()
	if !view.Focused("キーワード、タグ、動画IDまたはURL") {
		t.Fatal("the completed search displaced the user's new focus")
	}
	if got := view.Announcements(); !slices.Equal(got, []string{"このページに1件の結果を読み込みました。"}) {
		t.Fatalf("finished tag search queued %v", got)
	}
	focus("検証結果の動画")
	info, ok = view.Access("検証結果の動画")
	if !ok || !info.Focused || !info.Focusable || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
		t.Fatalf("result lost accessible focus: %+v", info)
	}
	view.Key(0, ui.KeyEnter)
	if b.navigation[b.index].kind != screenVideo || b.navigation[b.index].key != "sm9" {
		t.Fatal("focused result did not activate the video")
	}
}

func TestTagLookupCompletionPreservesNativeFocus(t *testing.T) {
	const tag = "音楽"
	const tagButton = "タグ検索 " + tag
	const heading = "タグ検索結果 " + tag
	const search = "キーワード、タグ、動画IDまたはURL"

	for _, focus := range []string{heading, search} {
		t.Run(focus, func(t *testing.T) {
			tagBackSynctest(t, func(t *testing.T) {
				release := make(chan struct{})
				started := false
				b, v, pump := newTagBackFixture(t, func(req *http.Request) (*http.Response, error) {
					started = true
					select {
					case <-release:
						return testResponse(200, `{"meta":{"status":200},"data":[{"contentId":"sm1","tags":"補完タグ"}]}`), nil
					case <-req.Context().Done():
						return nil, req.Context().Err()
					}
				})
				defer func() {
					if b.activeSearchTagLookup != nil {
						b.cancelSearchTagLookup(errors.New("test finished"))
					}
				}()
				b.navigation[0] = routeFor(home + "watch/sm9")
				b.result = catalogPage{title: "動画詳細", tags: []string{tag}}
				v.Frame()
				v.UseScreenReader()

				for range 80 {
					if v.Focused(tagButton) {
						break
					}
					v.Key(0, ui.KeyTab)
				}
				if !v.Focused(tagButton) {
					t.Fatal("the detail tag was not keyboard reachable")
				}
				// First drive activation without a native window, then run the
				// route's real loader with the fixture's dispatch and transport.
				win := b.win
				b.win, b.closed = nil, true
				v.Key(0, ui.KeyEnter)
				if !v.Focused(heading) {
					t.Fatal("the detail tag did not move focus to the result heading")
				}
				b.win, b.closed = win, false
				b.refreshNative()
				pump()
				if route := b.navigation[b.index]; route.kind != screenSearch || route.key != tag {
					t.Fatalf("the tag opened the wrong route: %+v", route)
				}
				if !started || b.busy || !v.Focused(heading) || b.result.hasSnapshotTags {
					t.Fatal("the base results did not retain the heading with tag lookup pending")
				}
				if focus == search {
					v.Key(ui.Ctrl, ui.KeyL)
				}
				if !v.Focused(focus) {
					t.Fatalf("could not establish focus on %q before tag lookup completed", focus)
				}

				close(release)
				pump()
				if !b.result.hasSnapshotTags || !slices.Equal(b.result.items[0].tags, []string{"補完タグ"}) {
					t.Fatal("the completed lookup did not publish its tags")
				}
				if _, ok := v.Access("タグ検索 補完タグ"); !ok {
					t.Fatal("the supplement did not appear in the rendered results")
				}
				if access, ok := v.Access(focus); !v.Focused(focus) || !ok || !access.Focused {
					t.Fatalf("the supplement displaced focus from %q: %+v", focus, access)
				}
			})
		})
	}
}

func detailWithTagForTransitionTest(tag string) (*browser, *ui.Tester) {
	start := routeFor(home + "watch/sm9")
	b := &browser{navigation: []screenRoute{start}, closed: true, result: catalogPage{title: "元の動画", tags: []string{tag}}}
	v := ui.NewTester(func(c *ui.Context) {
		if b.navigation[b.index].kind == screenSearch && b.result.title == "元の動画" {
			// Model the loader clearing the prior result while the request is pending.
			b.result, b.busy = catalogPage{}, true
		}
		b.draw(c)
	}, 1000, 700)
	return b, v
}

func TestTagResultsKeepHeadingOnEmptyOrFailedLoad(t *testing.T) {
	const tag = "音楽"
	const loadFailure = "テスト用の通信エラー"
	for _, tc := range []struct {
		name, visible, announcement string
		err                         error
	}{
		{name: "no matches", visible: "該当する動画はありません。", announcement: "このページに0件の結果を読み込みました。"},
		{name: "load error", visible: "再試行", announcement: loadFailure, err: errors.New(loadFailure)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, v := detailWithTagForTransitionTest(tag)
			v.UseScreenReader()
			for i := 0; i < 80 && !v.Focused("タグ検索 "+tag); i++ {
				v.Key(0, ui.KeyTab)
			}
			if !v.Focused("タグ検索 " + tag) {
				t.Fatal("keyboard did not reach the detail tag")
			}
			v.Key(0, ui.KeyEnter)
			v.Frame()
			heading := "タグ検索結果 " + tag
			if !b.busy || !v.Focused(heading) {
				t.Fatal("the result heading was not focused while loading")
			}
			v.Announcements()
			b.presentNativeResult(catalogPage{title: tag}, tc.err)
			v.Frame()
			v.Frame()
			if !v.Focused(heading) || !slices.Contains(v.Texts(), tc.visible) {
				t.Fatalf("after loading, the heading lost focus or %q was missing", tc.visible)
			}
			if got := v.Announcements(); !slices.Equal(got, []string{tc.announcement}) {
				t.Fatalf("completion queued %v, want %q once", got, tc.announcement)
			}
			if tc.err != nil {
				for i := 0; i < 30 && !v.Focused("再試行"); i++ {
					v.Key(0, ui.KeyTab)
				}
				if !v.Focused("再試行") {
					t.Fatal("Retry was not keyboard reachable")
				}
			}
		})
	}
}

func TestPlayerTagKeyboardActivationFocusesMainResultHeading(t *testing.T) {
	const tag = "音楽"
	stream, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	p := &playerWindow{native: &nativePlayer{stream: stream, recorded: true, tags: []string{tag}, tagNotice: "タグはありません。"}}
	b := &browser{index: -1, closed: true, player: p, closeHelpAcknowledged: true}
	main := ui.NewTester(b.draw, 1000, 700)
	player := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 1000, 700)
	for i := 0; i < 80 && !player.Focused("タグ検索 "+tag); i++ {
		player.Key(0, ui.KeyTab)
	}
	if !player.Focused("タグ検索 " + tag) {
		t.Fatal("keyboard did not reach the standalone player tag")
	}
	player.Key(0, ui.KeySpace)
	main.Frame()
	if heading, ok := main.Access("タグ検索結果 " + tag); !ok || !heading.Focused || heading.Role != ui.RoleHeading {
		t.Fatalf("the standalone player's tag did not focus the main result heading: %+v", heading)
	}
	if b.player != p || !stream.Playing() {
		t.Fatal("opening tag results changed playback")
	}
}

func TestPointerTagActivationKeepsExistingFocusBehavior(t *testing.T) {
	const tag = "音楽"
	const button = "タグ検索 " + tag
	for name, move := range map[string]float32{"still pointer": 0, "movement delivered with release": 2} {
		t.Run(name, func(t *testing.T) {
			b, v := detailWithTagForTransitionTest(tag)
			for i := 0; i < 80 && !v.Focused(button); i++ {
				v.Key(0, ui.KeyTab)
			}
			access, ok := v.Access(button)
			if !ok || !access.Focused {
				t.Fatal("could not establish keyboard focus on the tag before clicking it")
			}
			x, y := access.Bounds.X+access.Bounds.W/2, access.Bounds.Y+access.Bounds.H/2
			v.Press(x, y)
			// A release at a new coordinate delivers a move before the release,
			// without rendering a frame between those events.
			v.Release(x+move, y)
			b.presentNativeResult(catalogPage{title: tag}, nil)
			v.Frame()
			if route := b.navigation[b.index]; route.kind != screenSearch || route.key != tag {
				t.Fatalf("pointer activation loaded %+v", route)
			}
			v.Key(0, ui.KeyTab)
			if !v.Focused("戻る") {
				t.Fatal("pointer activation moved keyboard focus into the result region")
			}
		})
	}
}

func TestDetailReturnQueuesOneAppLoadedAnnouncement(t *testing.T) {
	start := routeFor(home + "watch/sm9")
	search := routeFor(home + "tag/test")
	b := &browser{navigation: []screenRoute{start, search}, index: 1, closed: true, closeHelpAcknowledged: true}
	v := ui.NewTester(b.draw, 1000, 700)
	v.UseScreenReader()
	// refreshNative normally sets this synchronously during a navigation.
	// The headless browser skips the request, so stage it before Back.
	b.busy = true
	v.Key(ui.Alt, ui.KeyLeft)
	if b.index != 0 {
		t.Fatal("Back did not return to the video detail")
	}
	if got := v.Announcements(); !slices.Equal(got, []string{"読み込み中…"}) {
		t.Fatalf("Back queued %v before the detail arrived", got)
	}
	b.presentNativeResult(catalogPage{title: "動画詳細"}, nil)
	v.Frame()
	v.Frame()
	if got := v.Announcements(); !slices.Equal(got, []string{"動画情報を読み込みました。"}) {
		t.Fatalf("Back queued %v after the detail arrived", got)
	}
}

func TestTagSearchAnnouncesEachRepeatedCompletionAndOfficialReturn(t *testing.T) {
	tagBackSynctest(t, func(t *testing.T) {
		b, v, pump := newTagBackFixture(t, func(_ *http.Request) (*http.Response, error) {
			return testResponse(200, `{"meta":{"status":200},"data":[]}`), nil
		})
		v.UseScreenReader()
		const done = "このページに32件の結果を読み込みました。"
		for i, action := range []string{"タグ検索", "タグ検索", "独自UIに戻る"} {
			if i == 2 {
				// Represent an open official page without starting WebView2.
				b.official = true
				v.Frame()
			}
			clickTagBackFixture(t, v, action, pump)
			v.Frame()
			if b.official || b.busy || len(b.result.items) != 32 {
				t.Fatalf("action %d did not complete the native tag search", i+1)
			}
			if got := v.Announcements(); !slices.Equal(got, []string{"読み込み中…", done}) {
				t.Fatalf("action %d announced %q, want one loading and one completion", i+1, got)
			}
		}
	})
}

func TestNativeControlsReturnAfterOfficialModeIsDismissed(t *testing.T) {
	const returnLabel = "独自UIに戻る"
	for _, input := range []string{"pointer", "keyboard"} {
		t.Run(input, func(t *testing.T) {
			start := routeFor(home + "watch/sm9")
			b := &browser{navigation: []screenRoute{start}, closed: true, official: true, result: catalogPage{title: "戻る動画"}}
			view := ui.NewTester(b.draw, 1000, 700)
			if _, ok := view.Access("再生"); ok {
				t.Fatal("native result was exposed behind official mode")
			}
			if input == "keyboard" {
				for range 80 {
					if view.Focused(returnLabel) {
						break
					}
					view.Key(0, ui.KeyTab)
				}
				if !view.Focused(returnLabel) {
					t.Fatal("the return button was not keyboard reachable")
				}
				view.Key(0, ui.KeyEnter)
			} else if err := view.Click(returnLabel); err != nil {
				t.Fatal(err)
			}
			if b.official {
				t.Fatal("official mode remained active")
			}
			for range 80 {
				if view.Focused("再生") {
					info, ok := view.Access("再生")
					if !ok || !info.Focused || info.Role != ui.RoleButton {
						t.Fatal("focused Play control missing from native tree")
					}
					return
				}
				view.Key(0, ui.KeyTab)
			}
			t.Fatal("native play control was not keyboard reachable after return")
		})
	}
}

func TestPlaybackWindowFocusReturnKeepsTabAndF6InNativeRegions(t *testing.T) {
	const search, tag = "キーワード、タグ、動画IDまたはURL", "タグ検索 音楽"
	start := routeFor(home + "watch/sm1097445")
	b := &browser{
		navigation: []screenRoute{start}, closed: true, closeHelpAcknowledged: true,
		result: catalogPage{title: "動画詳細", tags: []string{"音楽"}},
	}
	v := ui.NewTester(b.draw, 1260, 850)
	v.UseScreenReader()
	assertFocus := func(name string) {
		t.Helper()
		access, ok := v.Access(name)
		if !v.Focused(name) || !ok || !access.Focused {
			t.Fatalf("keyboard and accessible focus did not agree on %q: %+v", name, access)
		}
		if name != search {
			if field, _ := v.Access(search); field.Focused {
				t.Fatal("search box retained accessibility focus after focus left it")
			}
		}
	}
	v.Key(ui.Ctrl, ui.KeyL)
	assertFocus(search)
	v.Key(0, ui.KeyF6)
	assertFocus("動画詳細")
	for range 20 {
		if v.Focused("再生") {
			break
		}
		v.Key(0, ui.KeyTab)
	}
	assertFocus("再生")
	// The native app window loses focus while the official player is open.
	v.SetFocused(false)
	v.SetFocused(true)
	assertFocus("再生")
	v.Key(0, ui.KeyTab)
	assertFocus(tag)
	v.Key(0, ui.KeyEnter)
	if route := b.navigation[b.index]; route.kind != screenSearch || route.key != "音楽" {
		t.Fatalf("the focused tag did not open its search: %+v", route)
	}
}
