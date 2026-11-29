package main

import (
	"fmt"
	"image"
	"image/color"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestPlayerTagKeyboardActivationDrawsResultFocusRing(t *testing.T) {
	const tag = "音楽"
	const button = "タグ検索 " + tag
	const heading = "タグ検索結果 " + tag
	ring := color.RGBA{R: 247, B: 193, A: 255}

	for _, tc := range []struct {
		name, response, announcement string
	}{
		{"success", `{"meta":{"status":200},"data":{"items":[{"id":"sm9","title":"正常応答","tags":[]}]}}`, "このページに1件の結果を読み込みました。"},
		{"empty", `{"meta":{"status":200},"data":{"items":[]}}`, "このページに0件の結果を読み込みました。"},
		{"format error", `{"meta":{"status":200},"data":{"items":{}}}`, "未対応の応答形式です"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tagBackSynctest(t, func(t *testing.T) {
				stream, err := testNativePlaybackStream()
				if err != nil {
					t.Fatal(err)
				}
				defer stream.Close()
				p := &playerWindow{native: &nativePlayer{stream: stream, recorded: true, tags: []string{tag}, tagNotice: "タグはありません。"}}
				callbacks := make(chan func(), 2)
				b := &browser{
					index: -1, closed: true, player: p, closeHelpAcknowledged: true,
					catalog: newCatalog(nil), dispatchCatalog: func(fn func()) { callbacks <- fn },
				}
				b.catalog.http.Transport = requestFunc(func(req *http.Request) (*http.Response, error) {
					if req.URL.Host != apiHost || req.URL.Path != accountSearchPath || req.URL.Query().Get("tag") != tag {
						return nil, fmt.Errorf("unexpected fixture route: %s", req.URL)
					}
					return testResponse(200, tc.response), nil
				})
				main := ui.NewTester(func(c *ui.Context) {
					theme := ui.LightTheme()
					theme.Focus = ui.RGB(ring.R, ring.G, ring.B)
					c.SetTheme(theme)
					b.draw(c)
				}, 1000, 700)
				main.UseScreenReader()
				main.SetFocused(false)
				player := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 1000, 700)
				for i := 0; i < 80 && !player.Focused(button); i++ {
					player.Key(0, ui.KeyTab)
				}
				if !player.Focused(button) {
					t.Fatal("the standalone tag was not keyboard reachable")
				}
				player.Key(0, ui.KeyEnter)
				main.Frame()

				// The tester owns window focus and dispatch. Start the normal
				// catalog loader once the keyboard has selected the route.
				b.win, b.closed = new(mygo.Window), false
				b.refreshNative()
				main.SetFocused(true)
				assertRing := func(stage string) {
					t.Helper()
					info, ok := main.Access(heading)
					if !ok || info.Role != ui.RoleHeading || !info.Focused {
						t.Fatalf("%s: result heading lacks accessibility focus: %+v", stage, info)
					}
					bounds := info.Bounds
					pic := main.Image()
					area := image.Rect(int(bounds.X), int(bounds.Y), int(bounds.X+bounds.W), int(bounds.Y+bounds.H)).
						Inset(-6).Intersect(pic.Bounds())
					for y := area.Min.Y; y < area.Max.Y; y++ {
						for x := area.Min.X; x < area.Max.X; x++ {
							if pic.RGBAAt(x, y) == ring {
								return
							}
						}
					}
					t.Fatalf("%s: the focused heading has no painted focus ring", stage)
				}
				assertRing("while loading")
				main.Announcements()
				synctest.Wait()
				select {
				case publish := <-callbacks:
					publish()
				default:
					t.Fatal("the fixture did not complete the search")
				}
				main.Frame()
				main.Frame()
				assertRing("after loading")
				if got := main.Announcements(); !slices.Equal(got, []string{tc.announcement}) {
					t.Fatalf("completion announced %q, want %q once", got, tc.announcement)
				}
			})
		})
	}
}
