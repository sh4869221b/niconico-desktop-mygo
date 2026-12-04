//go:build !mygo_mf_stage_diag

package mfstage

const Enabled = false

type Recorder struct{}
type Span struct{}

func (*Recorder) BindRenderer(uintptr) bool       { return false }
func (*Recorder) MatchesWindow(uintptr) bool      { return false }
func Current() *Recorder                          { return nil }
func BindEngine() *Recorder                       { return nil }
func Begin(Stage) Span                            { return Span{} }
func (*Recorder) Begin(Stage) Span                { return Span{} }
func (*Recorder) Picture(uint32, uint32, uintptr) {}
func (*Recorder) Signal(Stage, bool)              {}
func (Span) End(uintptr)                          {}

func CommentFrame(int64, int, int, bool) {}
func CommentPrepared(int64, int)         {}
