package main

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/settingsfile"
	"github.com/sh4869221b/niconico-mygo-shared/bounded"
)

const maxLibraryBytes = 2_000_000

func loadLibrary(path string) (library, error) {
	raw, err := readLibrary(path)
	if err != nil {
		return library{}, err
	}
	return decodeLibrary(raw)
}

// A nil result denotes a missing file, distinct from an empty, invalid file.
func readLibrary(path string) ([]byte, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var size int64
	if info, err := f.Stat(); err == nil {
		size = info.Size()
	}
	raw, err := bounded.Read(f, size, maxLibraryBytes)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxLibraryBytes {
		return nil, errors.New("library exceeds size limit")
	}
	return raw, nil
}

func decodeLibrary(raw []byte) (library, error) {
	if raw == nil {
		return library{}, nil
	}
	var l *library
	if err := json.Unmarshal(raw, &l); err != nil {
		return library{}, err
	}
	if l == nil {
		return library{}, errors.New("library is not an object")
	}
	l.Pins = normalize(l.Pins, libraryPinLimit, false)
	l.History = normalize(l.History, libraryHistoryLimit, true)
	return *l, nil
}

func saveLibrary(path string, l library) error {
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	if len(data) > maxLibraryBytes {
		return errors.New("library exceeds size limit")
	}
	return settingsfile.WriteObserved(path, ".library-*.tmp", data, observeLibrary60)
}

func persistLibraryEdits(path string, pendingEdits []func(*library) bool, edit func(*library) bool) (latest library, changed bool, err error) {
	latest, changed, _, err = persistLibraryTransaction(path, pendingEdits, edit, libraryProgress{}, nil)
	return latest, changed, err
}

func persistLibraryTransaction(path string, pendingEdits []func(*library) bool, edit func(*library) bool, progress libraryProgress, snapshot *libraryProgressSnapshot) (latest library, changed, unchangedSnapshot bool, err error) {
	if len(pendingEdits) != 0 {
		snapshot = nil
	}
	err = observeLibrary60("transaction", func() error {
		return settingsfile.WithLock(path, func() error {
			raw, err := readLibrary(path)
			if err != nil {
				return err
			}
			if snapshot != nil {
				if snapshot.matches(progress, raw) {
					unchangedSnapshot = true
					return nil
				}
				*snapshot = libraryProgressSnapshot{}
			}
			latest, err = decodeLibrary(raw)
			if err != nil {
				return err
			}
			dirty := false
			for _, pending := range pendingEdits {
				dirty = pending(&latest) || dirty
			}
			changed = edit(&latest)
			if dirty || changed {
				return saveLibrary(path, latest)
			}
			if snapshot != nil && cap(raw) <= maxProgressSnapshotBytes && progress.recorded(latest.History) {
				*snapshot = libraryProgressSnapshot{progress: progress, raw: raw}
			}
			return nil
		})
	})
	return latest, changed, unchangedSnapshot, err
}
