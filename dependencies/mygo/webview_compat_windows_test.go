//go:build windows && mygo_webview_regression

package mygo_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/internal/wait"
	win "github.com/egoist/mygo/internal/windows"
	"github.com/egoist/mygo/ui"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "mygo-webview-regression-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	mygo.App.SetPath(mygo.PathUserData, dir)
	mygo.App.OnWindowAllClosed(func() {})
	result := make(chan int, 1)
	mygo.App.WhenReady(func() {
		go func() {
			result <- m.Run()
			mygo.App.Quit()
		}()
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = os.RemoveAll(dir)
	select {
	case code := <-result:
		os.Exit(code)
	default:
		fmt.Fprintln(os.Stderr, "the application quit before completing WebView2 tests")
		os.Exit(1)
	}
}

func TestVideoFullScreenDoesNotPersistAcrossPlayerWindows(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><button id="fullscreen" style="width:140px;height:50px">Full screen</button>
<video controls></video>
<script>
let result = "";
document.querySelector("button").onclick = async function () {
  const active = navigator.userActivation.isActive;
  try {
    await document.querySelector("video").requestFullscreen();
    result = "entered";
  } catch (e) {
    result = e.name + ": " + e.message + " (fullscreenEnabled=" + document.fullscreenEnabled + ", userActivation=" + active + ")";
  }
}
</script>`)
	}))
	t.Cleanup(fixture.Close)
	session := mygo.NewSession("official-player-fixture")
	openPlayer := func() (*mygo.Window, *mygo.Page) {
		var view *mygo.WebView
		host := mygo.NewWindow(mygo.WindowOptions{
			Title: "Player", StateKey: "player", Width: 620, Height: 460,
			Content: ui.View(func(c *ui.Context) {
				if view != nil {
					ui.WebView(c, view).Fill()
				}
			}),
		})
		t.Cleanup(host.Destroy)
		v, err := host.NewWebView(mygo.WebViewOptions{Page: mygo.PageOptions{
			Untrusted: true, DevTools: mygo.DevToolsDisabled, Session: session, ZoomControl: true,
		}})
		if err != nil {
			t.Fatal(err)
		}
		host.Update(func() { view = v })
		p := v.Page()
		if err := p.LoadURL(fixture.URL); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), wait.Guard)
		defer cancel()
		wait.Until(t, "video document ready", func() bool {
			ready, err := p.EvalContext(ctx, "document.querySelector('button')?.onclick != null")
			return err == nil && ready == true
		})
		var zoom, ok bool
		mygo.RunOnMain(func() { zoom, ok = win.TestZoomControl(host.NativeHandle(), 0) })
		if !ok || !zoom {
			t.Fatal("embedded official player has no Ctrl+wheel zoom")
		}
		v.Focus()
		return host, p
	}

	player, page := openPlayer()
	normal := player.Bounds()
	ctx, cancel := context.WithTimeout(context.Background(), wait.Guard)
	defer cancel()
	var clicked bool
	mygo.RunOnMain(func() { clicked = win.TestClickEmbeddedPage(player.NativeHandle(), 0, 30, 30) })
	if !clicked {
		t.Fatal("the embedded player could not receive the fullscreen button click")
	}
	wait.Until(t, "the fullscreen request to complete", func() bool {
		value, err := page.EvalContext(ctx, "result")
		if err != nil || value == "" {
			return false
		}
		if value != "entered" {
			t.Fatalf("WebView2 fullscreen request failed: %v", value)
		}
		return true
	})
	wait.Until(t, "video makes the player window full screen", player.IsFullScreen)
	player.Close()

	reopened, _ := openPlayer()
	if reopened.IsFullScreen() || reopened.Bounds().Width != normal.Width || reopened.Bounds().Height != normal.Height {
		t.Fatalf("player reopened with full screen %v and bounds %+v, wanted normal bounds %+v", reopened.IsFullScreen(), reopened.Bounds(), normal)
	}
	reopened.SetFullScreen(true)
	reopened.Close()

	appFullScreen, _ := openPlayer()
	if !appFullScreen.IsFullScreen() {
		t.Fatal("the app's explicit full screen did not persist")
	}
	appFullScreen.SetFullScreen(false)
	if appFullScreen.IsFullScreen() {
		t.Fatal("could not return to a normal player window")
	}
}

func TestWebView2PreservesProfileGeneralAutofill(t *testing.T) {
	session := mygo.NewSession("form-settings-fixture")
	ctx, cancel := context.WithTimeout(context.Background(), wait.Guard)
	defer cancel()
	open := func(want bool) *mygo.Window {
		w := mygo.NewWindow(mygo.WindowOptions{Title: "Form settings", Page: mygo.PageOptions{Session: session}})
		t.Cleanup(w.Destroy)
		if _, err := w.Page().EvalContext(ctx, "true"); err != nil {
			t.Fatal(err)
		}
		var on, ok bool
		mygo.RunOnMain(func() { on, ok = win.TestGeneralAutofill(w.NativeHandle()) })
		if !ok || on != want {
			t.Fatalf("general form suggestions supported=%v enabled=%v, want enabled=%v", ok, on, want)
		}
		return w
	}
	w := open(true) // WebView2's defaults for a fresh profile.
	var set bool
	mygo.RunOnMain(func() { set = win.TestSetGeneralAutofill(w.NativeHandle(), false) })
	if !set {
		t.Fatal("could not turn off general form suggestions in the isolated test profile")
	}
	open(false)
}
