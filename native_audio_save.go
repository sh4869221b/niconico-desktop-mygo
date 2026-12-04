package main

import "time"

const nativeAudioSaveDelay = 150 * time.Millisecond

// The UI owns this queue. The worker only receives a value snapshot and
// writes it, so a slow disk cannot block playback controls or overlap writes.
type nativeAudioSaver struct {
	write    func(nativeAudioPreferences) error
	dispatch func(func())
	report   func(error)

	latest     nativeAudioPreferences
	deadline   time.Time
	timer      *time.Timer
	timerID    uint64
	inFlight   <-chan error
	pending    bool
	failed     bool
	closeAfter func()
	ending     bool
}

func (b *browser) startNativeAudioSaves(dispatch func(func())) {
	path := b.nativeAudioPath()
	b.nativeAudioSaves = &nativeAudioSaver{
		write:    func(prefs nativeAudioPreferences) error { return writeNativeAudio(path, prefs) },
		dispatch: dispatch,
		report: func(err error) {
			if b.closed {
				return
			}
			b.reportNativeAudioSave(err)
			closingFailed := err != nil && b.cancelAppSaveClose()
			if closingFailed {
				b.reportSaveCloseError("音量設定を保存できなかったため、終了を中止しました。")
			}
			if p := b.player; p != nil && p.win != nil {
				p.win.Invalidate()
			} else if err != nil && b.player == nil && !closingFailed {
				b.reportStatus(b.nativeAudioNotice)
			}
		},
	}
}

func (b *browser) requestNativeAudioClose() bool {
	if b.closed || b.nativeAudioSaves == nil {
		return true
	}
	return b.nativeAudioSaves.requestClose(b.continueAppSaveClose)
}

func (s *nativeAudioSaver) queue(prefs nativeAudioPreferences) {
	if s.ending {
		return
	}
	s.latest, s.pending = prefs, true
	s.deadline = time.Now().Add(nativeAudioSaveDelay)
	s.advance()
}

func (s *nativeAudioSaver) advance() {
	if s.inFlight != nil {
		return
	}
	if !s.pending {
		if close := s.closeAfter; close != nil {
			s.closeAfter = nil
			close()
		}
		return
	}
	delay := time.Until(s.deadline)
	if delay <= 0 || s.closeAfter != nil {
		s.stopTimer()
		s.startWrite()
		return
	}
	if s.timer == nil {
		id := s.timerID
		s.timer = time.AfterFunc(delay, func() {
			s.dispatch(func() {
				if id == s.timerID {
					s.timer = nil
					s.advance()
				}
			})
		})
	}
}

func (s *nativeAudioSaver) stopTimer() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
		s.timerID++
	}
}

func (s *nativeAudioSaver) startWrite() {
	value := s.latest
	write, dispatch := s.write, s.dispatch
	done := make(chan error, 1)
	s.inFlight, s.pending, s.failed = done, false, false
	go func() {
		err := write(value)
		done <- err
		dispatch(func() {
			if s.ending {
				return
			}
			s.inFlight, s.failed = nil, err != nil
			if err != nil {
				s.closeAfter = nil
			}
			s.report(err)
			s.advance()
		})
	}()
}

func (s *nativeAudioSaver) requestClose(close func()) bool {
	if s.ending || !s.pending && s.inFlight == nil && !s.failed {
		return true
	}
	s.closeAfter = close
	if s.failed {
		s.pending = true
	}
	s.advance()
	return false
}

// The OS cannot defer session shutdown. Give the same serial writer a
// bounded chance to finish, without relying on UI completion callbacks.
func (s *nativeAudioSaver) finishSession() {
	s.ending = true
	s.stopTimer()
	deadline := time.NewTimer(500 * time.Millisecond)
	defer deadline.Stop()
	if s.inFlight != nil {
		select {
		case err := <-s.inFlight:
			s.inFlight, s.failed = nil, err != nil
		case <-deadline.C:
			return
		}
	}
	if s.pending || s.failed {
		s.startWrite()
		select {
		case <-s.inFlight:
		case <-deadline.C:
		}
	}
}
