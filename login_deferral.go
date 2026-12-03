package main

import "github.com/egoist/mygo"

// The browser owns one logical playback window. A queued native request
// counts before it creates or reuses that window.
func (b *browser) blocksPeriodicLogin() bool {
	if b.nativeOpenQueued {
		return true
	}
	p := b.player
	if p == nil || p.native == nil {
		return false
	}
	n := p.native
	if n.loadingStream {
		return true
	}
	s := n.stream
	return s != nil && (s.Preparing() || (!s.Paused() && !s.Ended() && s.Err() == nil))
}

func (b *browser) periodicLoginTick(id uint64) {
	if candidate, ok := b.periodicLoginCandidate(id, deferPeriodicLogin()); ok {
		b.checkLoginObserved(candidate)
	}
}

func (b *browser) periodicLoginCandidate(id uint64, deferral bool) (uint64, bool) {
	if b.closed || b.libraryClosePreparing || b.libraryCloseReady || b.librarySessionEnding {
		if id != 0 {
			markLogin(id, loginSkipped)
		}
		return 0, false
	}
	if deferral && b.blocksPeriodicLogin() {
		if b.loginDeferred == 0 {
			b.loginDeferred = id
		}
		if id != 0 {
			markLogin(id, loginDeferredTick)
		}
		return 0, false
	}
	if b.loginBusy {
		if id != 0 {
			markLogin(id, loginSkipped)
		}
		return 0, false
	}
	if b.loginDeferred != 0 {
		id = b.loginDeferred
		markLogin(id, loginCatchUp)
	}
	return id, true
}

// A pause, terminal draw or closed window can release the pending check.
// Revalidate after the current UI event, including any resume or new Play.
func (b *browser) scheduleDeferredLogin() {
	if b.loginDeferred == 0 || b.loginDrainQueued || b.closed || b.loginBusy || b.blocksPeriodicLogin() {
		return
	}
	b.loginDrainQueued = true
	go mygo.RunOnMain(func() {
		b.loginDrainQueued = false
		if b.loginDeferred != 0 && !b.blocksPeriodicLogin() {
			b.periodicLoginTick(b.loginDeferred)
		}
	})
}
