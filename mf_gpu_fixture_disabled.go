//go:build !windows || !amd64 || !mygo_mfgpudiag || mygo_measure58 || mygo_measure60

package main

func loadMFGPUFixture(*browser, *playerWindow, *nativePlayer) bool { return false }

func mfGPUFixtureBounds() bool { return false }
func mfGPUFixtureOverlay()     {}
