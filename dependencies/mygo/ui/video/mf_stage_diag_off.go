//go:build windows && !mygo_mf_stage_diag

package video

import "github.com/egoist/mygo/mfstage"

type mfStageBinding struct{}

func (*mfStageBinding) bind()                       {}
func (mfStageBinding) recording() *mfstage.Recorder { return nil }
