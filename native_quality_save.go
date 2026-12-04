package main

// The UI supplies the most recent explicit choice to one writer. Saving
// that field always rereads playback.json under its existing cross-process
// lock so it cannot overwrite another writer's player mode.
type nativeQualitySaver struct {
	dispatch func(func())
	pending  string
	running  bool
	closing  bool
}

func (b *browser) startNativeQualitySaves(dispatch func(func())) {
	b.nativeQualitySaves = &nativeQualitySaver{dispatch: dispatch}
}

func (b *browser) startNextNativeQualitySave() {
	s := b.nativeQualitySaves
	if s.running || s.pending == "" {
		return
	}
	path, token := b.playbackPath, s.pending
	s.running, s.pending = true, ""
	go func() {
		err := saveNativeQuality(path, token)
		s.dispatch(func() {
			s.running = false
			if b.closed {
				return
			}
			if s.pending != "" {
				b.startNextNativeQualitySave()
				return
			}
			b.reportNativeQualitySave(err)
			if s.closing {
				s.closing = false
				if err != nil {
					b.cancelAppSaveClose()
					b.reportSaveCloseError("画質設定を保存できなかったため、終了を中止しました。")
					return
				}
				b.continueAppSaveClose()
			}
		})
	}()
}

func (b *browser) reportNativeQualitySave(err error) {
	if err != nil {
		b.nativeQualityNotice = "画質設定を保存できませんでした。この起動中だけ適用します。"
		if p := b.player; p != nil && p.win != nil {
			p.win.Invalidate()
		} else if b.player == nil {
			b.reportStatus(b.nativeQualityNotice)
		}
	}
}

func (b *browser) requestNativeQualityClose() bool {
	s := b.nativeQualitySaves
	if s == nil || b.closed || b.librarySessionEnding {
		return true
	}
	s.closing = s.running || s.pending != ""
	return !s.closing
}
