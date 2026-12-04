package main

import (
	"time"

	"github.com/egoist/mygo"
)

const loginIdleDelay = 500 * time.Millisecond

// The browser owns one logical playback window. A queued native request
// counts before it creates or reuses that window.
func (b *browser) blocksPeriodicLogin() bool {
	if b.nativeOpenQueued || b.nativeQualityQueued != 0 {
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

func (b *browser) periodicLoginTick() {
	if b.loginClosing() {
		return
	}
	if b.blocksPeriodicLogin() {
		b.loginDeferred = true
	} else if !b.loginDeferred && !b.loginBusy {
		b.checkLogin()
	}
	b.scheduleDeferredLogin()
}

func (b *browser) loginClosing() bool {
	return b.closed || b.libraryClosePreparing || b.libraryCloseReady || b.librarySessionEnding
}

func (b *browser) scheduleDeferredLogin() {
	b.armDeferredLogin(func(delay time.Duration, run func()) {
		time.AfterFunc(delay, func() { mygo.RunOnMain(run) })
	}, b.checkLogin)
}

// Keep the reservation until the timer's UI callback runs. An intervening
// playback transition invalidates that callback without creating another timer.
func (b *browser) armDeferredLogin(after func(time.Duration, func()), check func()) {
	if !b.loginDeferred || b.loginClosing() || b.loginBusy || b.blocksPeriodicLogin() {
		b.loginDrainInvalid = true
		return
	}
	if b.loginDrainQueued {
		return
	}
	b.loginDrainQueued, b.loginDrainInvalid = true, false
	after(loginIdleDelay, func() {
		b.loginDrainQueued = false
		if b.loginDrainInvalid || !b.loginDeferred {
			b.armDeferredLogin(after, check)
			return
		}
		if !b.loginClosing() && !b.loginBusy && !b.blocksPeriodicLogin() {
			check()
		}
	})
}
