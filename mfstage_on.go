//go:build windows && mygo_mf_stage_diag

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/egoist/mygo/mfstage"
)

type nativeStage struct {
	rec *mfstage.Recorder
	out *os.File
}

func (s *nativeStage) start(p *playerWindow) {
	path := os.Getenv("MYGO_MF_STAGE_REPORT")
	if path == "" || mfstage.Current() != nil {
		return
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		fmt.Fprintln(os.Stderr, "MF stage report destination unavailable")
		return
	}
	rec := mfstage.Start(p.win.NativeHandle())
	if rec == nil {
		out.Close()
		return
	}
	s.rec, s.out = rec, out
}

func (s *nativeStage) stop() {
	if s.rec == nil {
		return
	}
	result := s.rec.Stop()
	if s.out == nil {
		s.rec = nil
		return
	}
	err := json.NewEncoder(s.out).Encode(result)
	closeErr := s.out.Close()
	if err != nil || closeErr != nil {
		fmt.Fprintln(os.Stderr, "MF stage report write failed")
	}
	s.rec, s.out = nil, nil
}

func (s *nativeStage) observe(pos time.Duration, confirmed, paused bool, w, h float32, comments, list, follow bool) {
	s.rec.Observe(pos, confirmed, paused, mfstage.Geometry{
		WidthDIP: w, HeightDIP: h, Danmaku: comments, List: list, Follow: follow,
	})
}
func (s *nativeStage) seek() {
	s.rec.Abort("seek")
}
