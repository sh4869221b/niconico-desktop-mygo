// Package mfstall instruments the existing MF and window calls in a
// diagnostic build. It does not own a media engine or a GPU resource.
package mfstall

type Stage uint8

const (
	View Stage = iota
	Overlay
	Tick
	ReadKey
	Present
	FirstPresented
	StartupSeek
	Seek
	NewSurface
	ResizeObserved
	Close
	DanmakuWork
	CommentInstall
	ReadRelease
	Readback
	stageCount
)

const (
	Acquired = iota
	TransferEnter
	TransferReturn
	ReleaseEnter
	ReleaseReturn
	boundaries
)
