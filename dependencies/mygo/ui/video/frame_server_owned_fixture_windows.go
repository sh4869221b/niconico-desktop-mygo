//go:build (amd64 || arm64) && mygo_frameserver && mygo_mf_owned_fixture && !mygo_measure58

package video

import (
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// OwnedClockFixture opens a generated local clip for the ownership trial.
// It is available only with the additional fixture tag.
type OwnedClockFixture struct {
	Player *ui.VideoPlayer
	server *mfFrameServer
}

func OpenOwnedClockFixture(path string, previous *OwnedClockFixture, hold func(<-chan struct{})) (*OwnedClockFixture, error) {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || !strings.EqualFold(filepath.Ext(path), ".mp4") {
		return nil, errors.New("video: the owned fixture needs a generated local MP4")
	}
	s := source{url: fileURL(path), path: path}
	experiment := &mfFrameExperiment{independent: true, ownedFixture: true, ownedHold: hold}
	if previous != nil {
		experiment.beforeOpen = func(stop <-chan struct{}) error {
			select {
			case <-previous.Done():
				return previous.CloseResult()
			case <-stop:
				return errFrameServerClosed
			}
		}
	}
	worker := openIndependentFrameServer(s, experiment)
	return &OwnedClockFixture{Player: ui.NewEngineVideoPlayer(worker), server: worker}, nil
}

// Preview returns an estimate for drawing comments and the ordinal of
// the last delivered immutable picture. It makes no Media Foundation call.
func (f *OwnedClockFixture) Preview(now time.Time) (position time.Duration, estimated bool, frame uint64) {
	s := f.server
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, false, s.preview.delivered
	}
	position, estimated = s.preview.estimate(now)
	return position, estimated, s.preview.delivered
}

func (f *OwnedClockFixture) Done() <-chan struct{} { return f.server.done }

func (f *OwnedClockFixture) CloseResult() error {
	s := f.server
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.preview.closeErr
}
