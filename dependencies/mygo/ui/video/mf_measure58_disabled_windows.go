//go:build !mygo_measure58 && (amd64 || arm64)

package video

import "time"

func traceMeasure58Seek(time.Duration, uintptr) {}

func (*mfEngine) traceMeasure58Frame(uintptr, int64, bool, bool, bool, uintptr) {}
