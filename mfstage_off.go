//go:build !windows || !mygo_mf_stage_diag

package main

import "time"

type nativeStage struct{}

func (*nativeStage) start(*playerWindow)                                                   {}
func (*nativeStage) stop()                                                                 {}
func (*nativeStage) observe(time.Duration, bool, bool, float32, float32, bool, bool, bool) {}
func (*nativeStage) seek()                                                                 {}
