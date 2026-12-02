//go:build mygo_compare_native_ui

package main

import (
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestNativeGeometryReceiptUsesOneExplicitComparisonCapture(t *testing.T) {
	collect := func(backend string) nativeGeometryReceipt {
		t.Helper()
		s, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 160, 90))})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		var receipts []nativeGeometryReceipt
		b := &browser{nativeComparisonUI: true, nativeDisplay: nativeDisplayPreferences{Danmaku: "show"},
			nativeGeometry: &nativeGeometryProbe{emit: func(receipt nativeGeometryReceipt) { receipts = append(receipts, receipt) }}}
		comments := []timedComment{{Body: "synthetic-list-only", VposMs: 0, Commands: []string{"ue", "red"}}}
		n := &nativePlayer{stream: s, backendLabel: backend, recorded: true, displayPending: true,
			allComments: comments, allCues: makeDanmakuCues(comments), backendDiagnostic: func() string { return "synthetic backend status" }}
		n.applyCommentNG(nil)
		p := &playerWindow{native: n}
		view := ui.NewTesterWith(func(c *ui.Context) { b.drawPlayer(p, c) }, 1044, 661,
			ui.TesterOptions{Now: time.Unix(10, 0)})
		view.SetScale(1.25)
		view.Frame()
		if len(receipts) != 0 || b.nativeGeometry.first != nil {
			t.Fatal("paint sampled before the operator requested it")
		}
		view.Key(ui.Ctrl|ui.Shift, ui.KeyF8)
		view.Frame()
		if len(receipts) != 1 || !receipts[0].VideoSettled || !receipts[0].CommentsSettled || receipts[0].Samples != 2 {
			t.Fatalf("expected one stable two-paint receipt, got %+v", receipts)
		}
		view.SetSize(1030, 655)
		view.Key(ui.Ctrl|ui.Shift, ui.KeyF8)
		view.Frame()
		if len(receipts) != 1 || b.nativeGeometry.target != nil || b.nativeGeometry.stream != nil {
			t.Fatal("one-shot receipt sampled again or kept the player alive")
		}
		return receipts[0]
	}
	mf, mpv := collect("Windows の動画再生機能"), collect("libmpv")
	if mf.Backend != "mf" || mpv.Backend != "libmpv-d3d11" || mf.Geometry != mpv.Geometry || mf.Geometry.DPI != 120 ||
		mf.Geometry.Framebuffer != [2]int{1305, 827} || mf.Geometry.Video == mf.Geometry.Viewport {
		t.Fatalf("wrong physical geometry: MF %+v, libmpv %+v", mf, mpv)
	}
}

func TestNativeGeometryReceiptTreatsSurfacesIndependentlyAndDoesNotOverwrite(t *testing.T) {
	first := nativeGeometryPaint{videoReady: true, commentReady: true,
		frame: nativeGeometryFrame{Framebuffer: [2]int{640, 480}, Scale: 1, WindowScale: 1, DPI: 96,
			Viewport: [4]float32{0, 0, 400, 300}, Video: [4]float32{0, 0, 400, 300},
			Overlay: [4]float32{0, 0, 400, 300}, Panel: [4]float32{450, 0, 190, 400}, List: [4]float32{450, 30, 190, 370}}}
	second := first
	second.frame.List[1]++
	receipt := settledNativeGeometry("mf", first, second)
	if !receipt.VideoSettled || receipt.CommentsSettled {
		t.Fatal("list motion was hidden by the stable video")
	}
	second = first
	second.videoReady = false
	if got := settledNativeGeometry("libmpv-d3d11", first, second); got.VideoSettled || !got.CommentsSettled {
		t.Fatal("video preparation was hidden by stable comments")
	}
	path := filepath.Join(t.TempDir(), "receipt.json")
	if err := writeNewComparisonJSON(path, receipt); err != nil {
		t.Fatal(err)
	}
	if err := writeNewComparisonJSON(path, nativeGeometryReceipt{}); err == nil {
		t.Fatal("existing receipt was overwritten")
	}
	data, err := os.ReadFile(path)
	var read nativeGeometryReceipt
	if err != nil || json.Unmarshal(data, &read) != nil || read != receipt {
		t.Fatalf("wrong preserved receipt: %v, %+v", err, read)
	}
}

func TestNativeGeometryRequiresComparisonModeAndNewAbsolutePath(t *testing.T) {
	b := &browser{}
	path := filepath.Join(t.TempDir(), "geometry.json")
	t.Setenv("MYGO_COMPARE_NATIVE_GEOMETRY", path)
	if err := b.configureNativeGeometry(); err == nil || b.nativeGeometry != nil {
		t.Fatal("geometry receipt enabled outside comparison mode")
	}
	b.nativeComparisonUI = true
	t.Setenv("MYGO_COMPARE_NATIVE_GEOMETRY", "relative.json")
	if err := b.configureNativeGeometry(); err == nil || b.nativeGeometry != nil {
		t.Fatal("relative receipt path was admitted")
	}
	t.Setenv("MYGO_COMPARE_NATIVE_GEOMETRY", path)
	if err := b.configureNativeGeometry(); err != nil || b.nativeGeometry == nil {
		t.Fatalf("valid dry configuration: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("a file was created before operator capture")
	}
}

func TestNativeGeometryAutomaticCaptureWaitsForSettledCommentCanvas(t *testing.T) {
	stream, err := ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0, 0, 160, 90))})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var receipts []nativeGeometryReceipt
	g := &nativeGeometryProbe{auto: true, backend: "mf", emit: func(e nativeGeometryReceipt) { receipts = append(receipts, e) }}
	b := &browser{nativeComparisonUI: true, nativeDisplay: nativeDisplayPreferences{Danmaku: "show"}, nativeGeometry: g}
	comments := []timedComment{{Body: "synthetic later overlay", VposMs: 4000, Commands: []string{"ue", "red"}}}
	n := &nativePlayer{stream: stream, recorded: true, displayPending: true, allComments: comments, allCues: makeDanmakuCues(comments)}
	n.applyCommentNG(nil)
	p := &playerWindow{native: n}
	view := ui.NewTesterWith(func(c *ui.Context) { b.drawPlayer(p, c) }, 1044, 661,
		ui.TesterOptions{Now: time.Unix(10, 0)})
	if g.attempts != 1 || len(receipts) != 0 {
		t.Fatalf("geometry finalized before the comment canvas painted: %d, %+v", g.attempts, receipts)
	}
	view.Advance(2990 * time.Millisecond)
	if g.attempts != 1 {
		t.Fatal("automatic probe retried before its bounded delay")
	}
	stream.Seek(5 * time.Second)
	view.Advance(100 * time.Millisecond)
	view.Frame()
	if len(receipts) != 1 || !receipts[0].VideoSettled || !receipts[0].CommentsSettled || receipts[0].Samples != 2 || g.attempts != 2 {
		t.Fatalf("automatic probe did not retain a settled two-paint result: attempts %d, receipts %+v", g.attempts, receipts)
	}
	g.expireAuto()
	view.Frame()
	if len(receipts) != 1 {
		t.Fatal("successful receipt was replaced at the warmup boundary")
	}
}
