//go:build !windows || !amd64 || !mygo_mfgpudiag || mygo_measure58 || mygo_measure60

package mfownedperf

import "time"

func Stamp() time.Time                                       { return time.Time{} }
func Done(Stage, time.Time, bool)                            {}
func Mark(Stage)                                             {}
func Transferred(int64)                                      {}
func MFHardware(bool)                                        {}
func PresentResult(uintptr, time.Time, bool, int, int, bool) {}
func RealStamp() time.Time                                   { return time.Time{} }
func Decoded(int, int)                                       {}
func Buffering(bool)                                         {}
