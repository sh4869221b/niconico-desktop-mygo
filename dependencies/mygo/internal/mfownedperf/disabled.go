//go:build !windows || (!amd64 && !arm64) || !mygo_frameserver || !mygo_mf_owned_fixture || !mygo_mf_owned_perf || mygo_measure58 || mygo_measure60

package mfownedperf

import "time"

func Owner() bool                          { return false }
func OwnedBitmap(uint64) bool              { return false }
func MarkBitmap(uint64)                    {}
func UploadStart(uint64, uint64) time.Time { return time.Time{} }
func ReusedBitmap(uint64, uint64)          {}
func Stamp() time.Time                     { return time.Time{} }
func Done(Stage, time.Time, uint64, bool)  {}
func Transferred(int64)                    {}
func Framebuffer(int, int)                 {}
