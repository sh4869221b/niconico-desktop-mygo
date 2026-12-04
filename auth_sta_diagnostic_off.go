//go:build !windows || !amd64 || mygo_nowebview || !mygo_auth_sta_diagnostic

package main

import "github.com/egoist/mygo"

func (b *browser) tryDiagnosticAuthTick() bool { return false }

func authCheckTiming(int) func() { return func() {} }

func newAuthSTATiming() *mygo.DiagnosticAuthSTATiming { return nil }

func authSTADisposition(uint64, int, *mygo.DiagnosticAuthSTATiming) {}

type diagnosticAuthWarm struct{}

func (b *browser) prewarmDiagnosticAuthSTA()       {}
func (b *browser) diagnosticAuthPlaybackStarting() {}
func (b *browser) retireDiagnosticAuthSTA()        {}
