//go:build windows && (amd64 || arm64) && !mygo_compare_output

package video

type mfOutputTrace struct{}

func (e *mfEngine) outputVideoTick(uintptr, int64, bool)                     {}
func (e *mfEngine) outputMediaClock()                                        {}
func (e *mfEngine) outputTransfer(uint64, string, uintptr, uintptr, uintptr) {}
func (e *mfEngine) outputTransferResult(uint64, uintptr, uintptr, uintptr)   {}
func (e *mfEngine) closeOutput()                                             {}
func (e *mfEngine) outputStartup(string, uintptr)                            {}
func (e *mfEngine) outputStartGate(float64, float64, int64)                  {}
func (e *mfEngine) outputStartEnd(string)                                    {}
