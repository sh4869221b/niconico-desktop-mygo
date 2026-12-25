// Package settingsfile provides file I/O for local desktop settings.
package settingsfile

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// ErrMissing means the settings file was absent when opened.
var ErrMissing = errors.New("settings file does not exist")

// ReadJSON decodes one complete settings document of at most 4 KiB.
// Errors from reading or decoding an open file are returned to the caller.
func ReadJSON(path string, dst any) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return ErrMissing
	}
	if err != nil {
		return err
	}
	defer f.Close()
	return decodeJSON(f, dst)
}

func decodeJSON(r io.Reader, dst any) error {
	const limit = 4096
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}
	if len(data) > limit {
		return errors.New("settings exceed size limit")
	}
	return json.Unmarshal(data, dst)
}

// Write replaces path with a synced temporary file in the same directory.
func Write(path string, data []byte) error {
	return WriteObserved(path, ".settings-*.tmp", data, func(_ string, action func() error) error {
		return action()
	})
}

// WriteObserved uses the same replacement protocol as Write and lets the
// storage measurement wrap individual operations. A failed stage never
// advances to the next one. An open temporary file is closed before removal.
func WriteObserved(path, pattern string, data []byte, observe func(string, func() error) error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := observe("write", func() error { _, err := f.Write(data); return err }); err != nil {
		f.Close()
		return err
	}
	if err := observe("sync", f.Sync); err != nil {
		f.Close()
		return err
	}
	if err := observe("close", f.Close); err != nil {
		// The observer may fail without invoking Close.
		f.Close()
		return err
	}
	return observe("rename", func() error { return os.Rename(f.Name(), path) })
}
