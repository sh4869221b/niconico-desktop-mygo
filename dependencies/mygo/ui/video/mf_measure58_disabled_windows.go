//go:build !mygo_measure58 && (amd64 || arm64)

package video

import "time"

type measure58SeekState struct{}

func (*mfEngine) beginMeasure58Seek() measure58Stamp { return measure58Stamp{} }

func (*mfEngine) traceMeasure58Seek(time.Duration, measure58Stamp, uintptr) {}

func skipMeasure58PausedStep() bool { return false }

func skipMeasure58PausedSeekWake() bool { return false }

func (*mfEngine) traceMeasure58PausedSeekPoll() {}

func traceMeasure58Playback(uint64, string, measure58Stamp, uintptr) {}

type measure58Stamp struct{}

func stampMeasure58Event() measure58Stamp { return measure58Stamp{} }

func (*mfEngine) recordMeasure58StepCompleted() {}

func (*mfEngine) recordMeasure58WakeEvent(uint32, bool) {}

func (*mfEngine) traceMeasure58Frame(uintptr, int64, bool, mfStepDecision, measure58Stamp, uintptr) {}
