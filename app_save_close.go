package main

import "time"

// Both ordinary window close and app quit start every save drain. One
// completion can resume the close only after all drains have finished.
func (b *browser) requestAppSaveClose(resume func()) bool {
	if b.closed || b.librarySessionEnding {
		return true
	}
	if b.checkingSaveClose {
		return false
	}
	b.checkingSaveClose = true
	defer func() { b.checkingSaveClose = false }()
	b.resumingSaveClose = resume
	// Final web progress may pump a callback. Read the other queues afterward.
	libraryReady := b.requestLibraryClose()
	audioReady := b.requestNativeAudioClose()
	if libraryReady && audioReady && b.resumingSaveClose != nil {
		b.resumingSaveClose = nil
		return true
	}
	if b.librarySaves != nil && b.librarySaves.failed {
		b.cancelAppSaveClose()
	}
	return false
}

func (b *browser) continueAppSaveClose() {
	if resume := b.resumingSaveClose; resume != nil && !b.closed && !b.librarySessionEnding && b.requestAppSaveClose(resume) {
		resume()
	}
}

func (b *browser) cancelAppSaveClose() bool {
	if b.resumingSaveClose == nil {
		return false
	}
	b.resumingSaveClose = nil
	b.libraryCloseReady = false
	if b.librarySaves != nil {
		b.librarySaves.closeBy = time.Time{}
	}
	return true
}
