package main

import (
	"bytes"
	"encoding/json"
	"image"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/delivery"
	"github.com/sh4869221b/niconico-mygo-shared/danmaku"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

func TestDanmakuFontSizePreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playback.json")
	prefs, err := loadPlayback(path)
	if err != nil || prefs.DanmakuFontSize.effective() != 26 {
		t.Fatalf("missing settings: %+v, %v", prefs, err)
	}
	for _, tc := range []struct {
		value string
		want  int
	}{
		{"", 26}, {"null", 26}, {`""`, 26}, {`"large"`, 26}, {"0", 26},
		{"-2", 26}, {"73", 26}, {"12.5", 26}, {"12", 12}, {"26", 26}, {"72", 72},
	} {
		data := `{"player":"native","nativeQuality":"high"`
		if tc.value != "" {
			data += `,"danmakuFontSize":` + tc.value
		}
		data += "}"
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		prefs, err := loadPlayback(path)
		if err != nil || int(prefs.DanmakuFontSize.effective()) != tc.want || prefs.Player != nativePlayback || prefs.streamQuality() != delivery.High {
			t.Errorf("%s: %+v, %v", data, prefs, err)
		}
	}
}

func TestDanmakuRelativeFontSizes(t *testing.T) {
	for _, base := range []danmakuFontSize{0, 13, 26, 39, 53} {
		for _, height := range []float32{60, 180, 360, 540} {
			d := danmakuOverlay{Overlay: danmaku.Overlay{Width: 1200, Height: height}}
			d.setFontSize(base)
			logical := float32(base)
			if base == 0 {
				logical = 26
			}
			for _, tc := range []struct {
				command string
				old     float32
			}{{"", 26}, {"medium big", 26}, {"small", 15}, {"big", 38}, {"ue big small", 38}, {"shita small big", 15}} {
				style := danmaku.ParseStyle(strings.Fields(tc.command))
				got := d.MeasureCue(danmaku.Cue{Body: "TEST", Style: style})
				want := max(float32(6), tc.old*logical/26*height/360)
				if math.Abs(float64(got.FontSize-want)) > 0.0001 {
					t.Fatalf("standard %d, height %g, %q: font size %g, want %g", base, height, tc.command, got.FontSize, want)
				}
				if height == 360 && tc.old == 26 && got.FontSize != logical {
					t.Fatalf("standard comment uses %g logical pixels, want %g", got.FontSize, logical)
				}
				width, h := ui.ShapeText("TEST", ui.Font{Family: "Arial", Size: want, Weight: 700, Lang: "ja", LineHeight: 1.15}, 0).Size()
				if got.Width != width || got.Height != h {
					t.Fatalf("standard %d, %q: measured %gx%g, want %gx%g", base, tc.command, got.Width, got.Height, width, h)
				}
			}
		}
	}
}

func TestDanmakuFontSizeFromSettings(t *testing.T) {
	const sizeLabel = "標準コメントの文字サイズ"
	const applyLabel = "弾幕の文字サイズを適用"
	const resetLabel = "弾幕の文字サイズを標準に戻す"
	stream, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 40, 30))})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	stream.Pause()
	stream.Seek(2 * time.Second)
	cues := makeDanmakuCues([]timedComment{
		{Body: "ABC", VposMs: 1000, Commands: []string{"ue", "red"}},
		{Body: "DEF", VposMs: 1000, Commands: []string{"ue", "big", "green"}},
		{Body: "future", VposMs: 3400, Commands: []string{"shita", "small"}},
	})
	follow := commentFollow{manual: true, positioned: true, lastRow: 1, lastAt: time.Second}
	n := &nativePlayer{stream: stream, recorded: true, showComments: true, hideCommentPanel: true, comments: cues, quality: delivery.High, follow: follow}
	p := &playerWindow{native: n}
	b := &browser{index: -1, closed: true, player: p, playMode: nativePlayback, closeHelpAcknowledged: true,
		nativeDisplay: nativeDisplayPreferences{Danmaku: "show", HideComments: true},
		playbackPath:  filepath.Join(t.TempDir(), "playback.json")}
	if err := os.WriteFile(b.playbackPath, []byte(`{"player":"native","nativeQuality":"high"}`), 0600); err != nil {
		t.Fatal(err)
	}
	opts := ui.TesterOptions{Now: time.Unix(1, 0)}
	view := ui.NewTesterWith(func(c *ui.Context) { b.drawPlayer(p, c) }, 960, 620, opts)
	view.SetScale(1.25)
	settings := ui.NewTesterWith(b.drawSettingsWindow, 1200, 1050, opts)
	click := func(label string) {
		t.Helper()
		if err := settings.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	enter := func(value string) {
		t.Helper()
		click(sizeLabel)
		settings.Key(ui.Ctrl, ui.KeyA)
		settings.Key(0, ui.KeyBackspace)
		if value != "" {
			settings.Type(value)
		}
	}
	if a, ok := settings.Access(sizeLabel); !ok || a.Value != "26" {
		t.Fatalf("initial size input: %+v, found=%v", a, ok)
	}
	if len(n.danmaku.Active) != 2 {
		t.Fatalf("initial active cues: %v", n.danmaku.Active)
	}
	original := slices.Clone(n.danmaku.Active)
	pixels := slices.Clone(view.Image().Pix)
	current := stream.Position()
	for _, bad := range []string{"", "abc", "11", "73", "20.5"} {
		enter(bad)
		if a, ok := settings.Access(applyLabel); !ok || !a.Disabled {
			t.Fatalf("apply enabled for %q", bad)
		}
		settings.Key(0, ui.KeyEnter)
		if b.danmakuFontSize.effective() != 26 {
			t.Fatalf("accepted %q", bad)
		}
	}
	d := &n.danmaku
	d.prepareUpcoming(cues, d.Last, func() bool { return true })
	future := measureKey(cues[2])
	prepared, ok := d.Prewarm.Prepared[future]
	if !ok {
		t.Fatal("missing old size in the speculative cache")
	}
	oldRevision := d.Prewarm.Revision
	enter("39")
	if danmaku.EffectiveFontSize(d.FontSize) != 26 || d.Prewarm.Revision != oldRevision || !slices.Equal(d.Active, original) {
		t.Fatal("editing the size changed the overlay before confirmation")
	}
	click(applyLabel)
	if !d.LayoutDirty || len(d.Measures) != 0 || len(d.Prewarm.Prepared) != 0 {
		t.Fatal("confirmed size did not invalidate lane placement and both measurement caches")
	}
	view.Frame()
	if !stream.Paused() || stream.Position() != current || n.stream != stream || n.quality != delivery.High || n.follow != follow {
		t.Fatal("applying size disturbed playback or comment-list follow")
	}
	if len(d.Active) != len(original) || d.Active[0].Height <= original[0].Height || d.Active[1].Y <= original[1].Y ||
		d.Active[0].Start != original[0].Start || d.Active[1].End != original[1].End || bytes.Equal(pixels, view.Image().Pix) {
		t.Fatalf("active text and lanes did not resize at current position: %v", d.Active)
	}
	d.prepareFrame(ui.Rect{W: d.Width, H: d.Height}, d.Prewarm.Scale, cues, d.Last, time.Unix(2, 0), oldRevision)
	if len(d.Prewarm.Prepared) != 0 {
		t.Fatal("stale paint callback repopulated cache")
	}
	d.prepareUpcoming(cues, d.Last, func() bool { return true })
	if got := d.Prewarm.Prepared[future]; got.FontSize <= prepared.FontSize {
		t.Fatalf("upcoming glyph still uses old measurement: %v vs %v", got, prepared)
	}
	prefs, err := loadPlayback(b.playbackPath)
	if err != nil || prefs.DanmakuFontSize != 39 || prefs.Player != nativePlayback || prefs.streamQuality() != delivery.High {
		t.Fatalf("reloaded player settings: %+v, %v", prefs, err)
	}
	restarted := &browser{danmakuFontSize: prefs.DanmakuFontSize}
	reopened := ui.NewTester(restarted.drawNativeDisplaySettings, 850, 200)
	if a, ok := reopened.Access(sizeLabel); !ok || a.Value != "39" {
		t.Fatalf("reopened size input: %+v", a)
	}
	large := slices.Clone(d.Active)
	enter("13")
	settings.Key(0, ui.KeyEnter)
	view.Frame()
	if len(d.Active) != 2 || d.Active[0].Width >= original[0].Width || d.Active[1].FontSize >= large[1].FontSize || d.Active[1].Y >= original[1].Y {
		t.Fatalf("smaller size not applied: %v", d.Active)
	}
	stream.Play()
	click(resetLabel)
	view.Frame()
	if !stream.Playing() || n.stream != stream || n.quality != delivery.High || n.follow != follow {
		t.Fatal("reset disturbed playback or comment-list follow")
	}
	stream.Pause()
	stream.Seek(current)
	view.Frame()
	if !slices.Equal(d.Active, original) || !bytes.Equal(view.Image().Pix, pixels) {
		t.Fatal("default did not restore original lanes and pixels")
	}
	if a, ok := settings.Access(sizeLabel); !ok || a.Value != "26" {
		t.Fatalf("reset input: %+v", a)
	}
	data, err := os.ReadFile(b.playbackPath)
	var persisted struct {
		Size int `json:"danmakuFontSize"`
	}
	if err != nil || json.Unmarshal(data, &persisted) != nil || persisted.Size != 26 {
		t.Fatalf("default was not persisted: %s, %v", data, err)
	}
}
