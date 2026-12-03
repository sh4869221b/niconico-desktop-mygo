//go:build !mygo_mf_threadtime

package d3d11

type threadTiming = struct{}
type threadSample = struct{}

func (*Renderer) threadTimeStart() threadSample       { return threadSample{} }
func (*Renderer) threadTimeEnd(threadSample, uintptr) {}
func (*Renderer) threadTimeClose()                    {}
