// Package mfstage measures the stock player in an opt-in diagnostic build.
package mfstage

// Stage identifies a measured application boundary.
type Stage uint8

const (
	View Stage = iota
	UIPrepare
	CommentInstall
	Danmaku
	TextMeasure
	LanePlace
	CommentPanel
	CommentFollow
	CommentRow
	MFTick
	MFAcquire
	MFTransfer
	MFRelease
	RendererDraw
	RendererAcquire
	RendererRelease
	LatencyTake
	LatencyWait
	DisplayWait
	Present
	MFWaiting
	MFBuffering
	CommentPrewarm
	stageCount
)

// Geometry describes the observed view size in DIPs and comment options.
type Geometry struct {
	WidthDIP  float32 `json:"width_dip"`
	HeightDIP float32 `json:"height_dip"`
	Danmaku   bool    `json:"danmaku"`
	List      bool    `json:"comment_list"`
	Follow    bool    `json:"auto_follow"`
}
