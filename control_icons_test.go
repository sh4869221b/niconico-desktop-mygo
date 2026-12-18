package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func checkActionIcon(t *testing.T, v *ui.Tester, name, hint string, checked bool) {
	t.Helper()
	a, ok := v.Access(name)
	if !ok || a.Role != ui.RoleButton || a.Name != name || a.Checked != checked || !strings.Contains(a.Description, hint) || a.Bounds.W < 24 || a.Bounds.H < 24 {
		t.Fatalf("unexpected button for %s: %+v", name, a)
	}
	if !a.Disabled && !a.Focusable {
		t.Fatalf("%s is not focusable", name)
	}
}

func focusActionIcon(t *testing.T, v *ui.Tester, name string) {
	t.Helper()
	for i := 0; i < 50 && !v.Focused(name); i++ {
		v.Key(0, ui.KeyTab)
	}
	if !v.Focused(name) {
		t.Fatalf("could not Tab to %s", name)
	}
}

func TestMainActionIcons(t *testing.T) {
	for _, dark := range []bool{false, true} {
		b := &browser{index: -1, closed: true, closeHelpAcknowledged: true}
		b.searchInput.field = "星"
		v := ui.NewTesterWith(b.draw, 1100, 760, ui.TesterOptions{Dark: dark})
		if dark {
			v.SetScale(1.5)
		}
		for _, name := range []string{"戻る", "進む", "更新", "ホーム", "検索", "設定"} {
			checkActionIcon(t, v, name, name, false)
		}
		r, _ := v.Find("検索")
		v.Move(r.X+r.W/2, r.Y+r.H/2)
		v.Advance(time.Second)
		if !v.HasText("キーワード検索") {
			t.Fatal("missing search tooltip")
		}
		focusActionIcon(t, v, "検索")
		v.Key(0, ui.KeyEnter)
		checkActionIcon(t, v, "検索", "キーワード検索", true)
		if !v.HasText("タグ検索") || !v.HasText("星") {
			t.Fatal("search results or tag action missing")
		}
		focusActionIcon(t, v, "設定")
		v.Key(0, ui.KeySpace)
		if v.HasText("再生プレーヤー") || !v.HasText("星") {
			t.Fatal("settings displaced the search results")
		}
		settings := ui.NewTesterWith(b.drawSettingsWindow, 720, 680, ui.TesterOptions{Dark: dark})
		checkActionIcon(t, settings, "閉じる", "設定を閉じる", false)
		if !settings.Focused("再生プレーヤー") {
			t.Fatal("settings did not focus the player choice")
		}
		checkActionIcon(t, v, "設定", "設定を開く", false)
	}
}

// Sample the button interior, excluding its border and focus ring. An
// accessible name alone would still pass if the SVG failed to paint.
func checkIconContrast(t *testing.T, v *ui.Tester, name string, scale float32) {
	t.Helper()
	button, _ := v.Access(name)
	r := button.Bounds
	img := v.Image()
	read := func(x, y float32) ui.Color {
		pixel := img.RGBAAt(int(x*scale), int(y*scale))
		return ui.RGB(pixel.R, pixel.G, pixel.B)
	}
	bg := read(r.X+4, r.Y+r.H/2)
	for y := r.Y + 5; y < r.Y+r.H-5; y++ {
		for x := r.X + 5; x < r.X+r.W-5; x++ {
			if colorContrast(bg, read(x, y)) >= 3 {
				return
			}
		}
	}
	t.Fatalf("%s: no visible icon at scale %v", name, scale)
}

func TestPlayerActionIcons(t *testing.T) {
	s, err := testNativePlaybackStream()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Pause()
	p := &playerWindow{native: &nativePlayer{stream: s, recorded: true, hideCommentPanel: true}}
	b := &browser{playbackPath: filepath.Join(t.TempDir(), "playback.json")}
	v := ui.NewTester(func(c *ui.Context) { b.drawPlayer(p, c) }, 960, 620)
	for _, dark := range []bool{false, true} {
		scale := float32(1)
		if dark {
			scale = 1.5
			v.SetDark(true)
			v.SetScale(scale)
			v.SetSize(780, 560)
		}
		checkActionIcon(t, v, "全画面", "F11", false)
		checkActionIcon(t, v, "再生", "Space", false)
		checkActionIcon(t, v, "ミュート", "ミュート", false)
		checkIconContrast(t, v, "再生", scale)
		checkIconContrast(t, v, "ミュート", scale)
		if !v.HasText("100%") || !v.HasText("/ 1:00") || !v.HasText("1×") || !v.HasText("自動") {
			t.Fatalf("missing control values: %v", v.Texts())
		}
		focusActionIcon(t, v, "再生")
		v.Key(0, ui.KeyEnter)
		checkActionIcon(t, v, "一時停止", "Space", false)
		v.Key(0, ui.KeySpace)
		if s.Playing() {
			t.Fatal("Space did not pause")
		}
		focusActionIcon(t, v, "ミュート")
		v.Key(0, ui.KeySpace)
		checkActionIcon(t, v, "ミュート解除", "ミュート解除", true)
		v.Key(0, ui.KeyEnter)
		if s.Muted() {
			t.Fatal("Enter did not unmute")
		}
	}
}

func TestFullscreenIconKeyboardAndState(t *testing.T) {
	full := false
	v := ui.NewTester(func(c *ui.Context) {
		if playerToggleButton(c, fullscreenButton(c, full)) {
			full = !full
		}
	}, 160, 80)
	focusActionIcon(t, v, "全画面")
	v.Key(0, ui.KeyEnter)
	checkActionIcon(t, v, "全画面を解除", "Esc", true)
	v.Key(0, ui.KeySpace)
	checkActionIcon(t, v, "全画面", "F11", false)
}
