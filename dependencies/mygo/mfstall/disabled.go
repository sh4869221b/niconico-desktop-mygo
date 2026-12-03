//go:build !mygo_mf_stall_observer

package mfstall

type Span struct{}
type Writer struct{}
type Generation struct{}
type RendererKey = uintptr

func (*Generation) Bump()                           {}
func Active() bool                                  { return false }
func Begin(Stage, uint64) Span                      { return Span{} }
func (Span) End(uintptr)                            {}
func BeginWriter(uint64, uint64, Generation) Writer { return Writer{} }
func (*Writer) At(int, uintptr)                     {}
func (*Writer) End()                                {}
func (*Writer) FixtureHold()                        {}

func NewVideoSurface(uint64, uint64)                       {}
func FirstPicture(uint64)                                  {}
func BeginReader(uintptr, uint64) Span                     { return Span{} }
func TrackRendererKey(mutex uintptr, _ uint64) RendererKey { return mutex }
func RendererMutex(key RendererKey) uintptr                { return key }
func BeginReaderRelease(uintptr, RendererKey) Span         { return Span{} }
func BeginPresent(uintptr) Span                            { return Span{} }

func (Span) FrameCandidate(uint64, int64) {}
func DanmakuPass(int, int, int, bool)     {}
func CommentsInstalled(int)               {}
