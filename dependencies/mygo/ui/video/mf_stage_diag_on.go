//go:build windows && mygo_mf_stage_diag

package video

import "github.com/egoist/mygo/mfstage"

type mfStageBinding struct{ r *mfstage.Recorder }

func (s *mfStageBinding) bind()                       { s.r = mfstage.BindEngine() }
func (s mfStageBinding) recording() *mfstage.Recorder { return s.r }
