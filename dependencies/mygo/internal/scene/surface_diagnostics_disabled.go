//go:build !windows || !mygo_frameserver || mygo_measure58

package scene

type videoDiagnostics struct{}

func (*Surface) NoteRasterVideoView()                              {}
func (*Surface) ProbeStartVideoReadback(bool, func([]byte) []byte) {}
