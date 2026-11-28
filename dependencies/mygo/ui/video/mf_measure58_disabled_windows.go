//go:build !mygo_measure58 && (amd64 || arm64)

package video

import "time"

func traceMeasure58Seek(time.Duration, uintptr) {}

type measure58Stamp struct{}

func stampMeasure58Step() measure58Stamp { return measure58Stamp{} }

func (*mfEngine) recordMeasure58StepCompleted() {}

func (*mfEngine) traceMeasure58Frame(uintptr, int64, bool, mfStepDecision, measure58Stamp, uintptr) {}
