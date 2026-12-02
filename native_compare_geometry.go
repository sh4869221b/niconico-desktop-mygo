//go:build mygo_compare_native_ui

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
)

const nativeGeometryPanel, nativeGeometryList, nativeGeometryOverlay = 0, 1, 2

type nativeGeometryFrame struct {
	Framebuffer [2]int     `json:"framebuffer_px"`
	Scale       float32    `json:"framebuffer_scale"`
	WindowScale float32    `json:"window_scale"`
	DPI         int        `json:"window_dpi"`
	Viewport    [4]float32 `json:"viewport_xywh_px"`
	Video       [4]float32 `json:"clipped_video_xywh_px"`
	Overlay     [4]float32 `json:"danmaku_canvas_xywh_px"`
	Panel       [4]float32 `json:"comment_panel_xywh_px"`
	List        [4]float32 `json:"comment_list_xywh_px"`
}

type nativeGeometryReceipt struct {
	Schema          string              `json:"schema"`
	Backend         string              `json:"backend"`
	Samples         int                 `json:"paint_samples"`
	VideoSettled    bool                `json:"video_settled"`
	CommentsSettled bool                `json:"comments_settled"`
	Geometry        nativeGeometryFrame `json:"geometry"`
}

type nativeGeometryProbe struct {
	auto     bool
	backend  string
	attempts int
	retryAt  time.Time
	target   *nativePlayer
	stream   *ui.VideoPlayer
	first    *nativeGeometryPaint
	done     bool
	emit     func(nativeGeometryReceipt)
}

type nativeGeometryPaint struct {
	frame        nativeGeometryFrame
	completed    bool
	videoReady   bool
	commentReady bool
}

func (b *browser) configureNativeGeometry() error {
	path := os.Getenv("MYGO_COMPARE_NATIVE_GEOMETRY")
	if path == "" {
		return nil
	}
	if !b.nativeComparisonUI || !filepath.IsAbs(path) {
		return errors.New("geometry receipt requires MYGO_COMPARE_NATIVE_UI=1 and a new absolute receipt path")
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return errors.New("geometry receipt path is not new or is unavailable")
	}
	b.nativeGeometry = &nativeGeometryProbe{emit: func(receipt nativeGeometryReceipt) {
		go func() {
			if err := writeNewComparisonJSON(path, receipt); err != nil {
				fmt.Fprintln(os.Stderr, "could not write the comparison geometry receipt")
			}
		}()
	}}
	return nil
}

func writeNewComparisonJSON(path string, receipt any) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(receipt)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

func (b *browser) captureNativeGeometry(c *ui.Context, n *nativePlayer, root ui.Element) *nativeGeometryPaint {
	g := b.nativeGeometry
	if !b.nativeComparisonUI || g == nil || g.done {
		return nil
	}
	if g.target == nil {
		if !g.auto {
			c.OnWindowShortcut(ui.Ctrl|ui.Shift, ui.KeyF8, func() {
				if g.target == nil && !c.ShortcutRepeated() {
					g.target, g.stream = n, n.stream
					c.Invalidate()
				}
			})
			return nil
		}
		if c.Now().Before(g.retryAt) || n.stream == nil || !n.stream.Ready() || n.stream.Preparing() ||
			n.stream.Buffering() || !n.stream.Playing() || !n.showComments || n.hideCommentPanel || n.follow.manual ||
			n.commentsLoading || n.commentsFailed || len(n.comments) == 0 {
			return nil
		}
		g.target, g.stream = n, n.stream
		g.attempts++
	}
	sample := &nativeGeometryPaint{}
	visible := !c.WindowHidden()
	root.DrawOver(func(*ui.Painter, ui.Rect) {
		if sample.completed || g.done {
			return
		}
		sample.completed = true
		sameStream := g.target == n && g.stream != nil && g.stream == n.stream
		sample.videoReady = visible && sameStream && n.stream.Ready() && !n.stream.Preparing() && !n.stream.Buffering() && n.stream.Playing() &&
			positiveGeometryRect(sample.frame.Viewport) && positiveGeometryRect(sample.frame.Video)
		sample.commentReady = visible && sameStream && n.showComments && !n.hideCommentPanel && !n.follow.manual && n.follow.positioned &&
			!n.commentsLoading && !n.commentsFailed && positiveGeometryRect(sample.frame.Overlay) &&
			positiveGeometryRect(sample.frame.Panel) && positiveGeometryRect(sample.frame.List)
		if g.first == nil {
			g.first = sample
			c.Invalidate() // Request exactly one further full view build.
			return
		}
		backend := "mf"
		if n.backendLabel == "libmpv" {
			backend = "libmpv-d3d11"
		}
		result := settledNativeGeometry(backend, *g.first, *sample)
		g.target, g.stream, g.first = nil, nil, nil
		if g.auto && !(result.VideoSettled && result.CommentsSettled) && g.attempts < 40 {
			const retryDelay = 3 * time.Second
			g.retryAt = c.Now().Add(retryDelay)
			c.After(retryDelay)
			return
		}
		g.done = true
		g.emit(result)
	})
	return sample
}

func (g *nativeGeometryProbe) expireAuto() {
	if g.auto && !g.done {
		g.done = true
		g.target, g.stream, g.first = nil, nil, nil
		g.emit(nativeGeometryReceipt{Schema: "mygo-native-comparison-geometry-v1", Backend: g.backend})
	}
}

func settledNativeGeometry(backend string, first, last nativeGeometryPaint) nativeGeometryReceipt {
	a, b := first.frame, last.frame
	sameFrame := a.Framebuffer == b.Framebuffer && a.Scale == b.Scale && a.WindowScale == b.WindowScale && a.DPI == b.DPI &&
		b.Framebuffer[0] > 0 && b.Framebuffer[1] > 0 && b.Scale > 0 && b.DPI > 0
	return nativeGeometryReceipt{
		Schema: "mygo-native-comparison-geometry-v1", Backend: backend, Samples: 2, Geometry: b,
		VideoSettled: sameFrame && first.videoReady && last.videoReady && a.Viewport == b.Viewport && a.Video == b.Video,
		CommentsSettled: sameFrame && first.commentReady && last.commentReady &&
			a.Overlay == b.Overlay && a.Panel == b.Panel && a.List == b.List,
	}
}

func (s *nativeGeometryPaint) observeVideo(e ui.Element, p *ui.VideoPlayer) {
	if s != nil {
		e.ObserveComparisonPaint(p, func(observed ui.ComparisonPaintGeometry) {
			s.frame.Framebuffer = observed.Framebuffer
			s.frame.Scale, s.frame.WindowScale = observed.Scale, observed.WindowScale
			s.frame.DPI = int(math.Round(96 * float64(observed.WindowScale)))
			s.frame.Viewport, s.frame.Video = geometryRect(observed.Box), geometryRect(observed.Picture)
		})
	}
}

func (s *nativeGeometryPaint) observeBox(e ui.Element, which int) {
	if s == nil || !e.Valid() {
		return
	}
	e.ObserveComparisonPaint(nil, func(observed ui.ComparisonPaintGeometry) {
		box := geometryRect(observed.Box)
		switch which {
		case nativeGeometryPanel:
			s.frame.Panel = box
		case nativeGeometryList:
			s.frame.List = box
		case nativeGeometryOverlay:
			s.frame.Overlay = box
		}
	})
}

func geometryRect(r ui.Rect) [4]float32      { return [4]float32{r.X, r.Y, r.W, r.H} }
func positiveGeometryRect(r [4]float32) bool { return r[2] > 0 && r[3] > 0 }
