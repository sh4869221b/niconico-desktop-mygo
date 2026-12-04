//go:build !windows || !amd64 || mygo_nowebview || !mygo_auth_sta_diagnostic

package main

func (b *browser) tryDiagnosticAuthTick() bool { return false }

func authCheckTiming(int) func() { return func() {} }

func authSTADisposition(uint64, int) {}
