//go:build mygo_libvlc && (windows || linux) && (amd64 || arm64)

package video

import (
	"bytes"
	"testing"
	"time"
	"unsafe"

	"github.com/egoist/mygo/internal/media"
)

func TestLibVLCPaddedPlanesAndPendingSeek(t *testing.T) {
	e := &vlcEngine{status: media.Loading, blocked: true}
	id := nextVLCID()
	vlcSessions.Store(id, e)
	defer vlcSessions.Delete(id)
	format := id
	var chroma [4]byte
	var pitches, lines [5]uint32
	w, h := uint32(3), uint32(3)
	if n := vlcSetupPicture(&format, &chroma, &w, &h, &pitches, &lines); n != 1 {
		t.Fatalf("configured %d pictures", n)
	}
	defer vlcCleanupPicture(format)

	var planes [5]unsafe.Pointer
	vlcLockPicture(format, &planes)
	for i, stride := range pitches[:3] {
		if uintptr(planes[i])%32 != 0 || stride != 32 || lines[i] != 32 {
			t.Fatalf("plane %d has unexpected alignment or size", i)
		}
	}
	for i, rows := range [][][]byte{
		{{1, 2, 3}, {4, 5, 6}, {7, 8, 9}},
		{{11, 12}, {13, 14}},
		{{21, 22}, {23, 24}},
	} {
		dst := unsafe.Slice((*byte)(planes[i]), int(pitches[i]*lines[i]))
		for y, row := range rows {
			copy(dst[y*int(pitches[i]):], row)
		}
	}
	vlcDisplayPicture(format, 0)
	now := time.Time{}
	if _, _, ok := e.Frame(now); ok {
		t.Fatal("showed a frame before startup confirmation")
	}
	e.publish(e.controls, vlcPlaying, 2*time.Second, time.Minute, false)
	pic, changed, ok := e.Frame(now)
	if !ok || !changed || pic.W != 3 || pic.H != 3 {
		t.Fatalf("unexpected frame: %dx%d, changed=%v, ok=%v", pic.W, pic.H, changed, ok)
	}
	if y, uv := pic.Surface.Planes[0].Pix, pic.Surface.Planes[1].Pix; !bytes.Equal(y, []byte{1, 2, 3, 4, 5, 6, 7, 8, 9}) ||
		!bytes.Equal(uv, []byte{11, 21, 12, 22, 13, 23, 14, 24}) {
		t.Fatalf("unexpected NV12 planes: %v, %v", y, uv)
	}

	old := e.controls
	e.Seek(20 * time.Second)
	vlcDisplayPicture(format, 0)
	e.publish(old, vlcPlaying, 19*time.Second, time.Minute, false)
	if _, changed, _ := e.Frame(now); changed {
		t.Fatal("showed a new frame for an outdated seek")
	}
	if pos, valid := e.ConfirmedPosition(); valid || pos != 2*time.Second {
		t.Fatalf("seek replaced the last confirmed position: %v, %v", pos, valid)
	}
}
