//go:build !mygo_frameserver || !windows || mygo_measure58 || (!amd64 && !arm64)

package main

func loadFrameServerFixture(*browser, *playerWindow, *nativePlayer) bool { return false }
