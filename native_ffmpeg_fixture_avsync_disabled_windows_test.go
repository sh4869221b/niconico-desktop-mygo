//go:build mygo_measure58 && !mygo_avsync_fixture && (amd64 || arm64)

package main

import "testing"

func openFixtureAV(t *testing.T, mode, _ string) *fixtureAVSession {
	t.Helper()
	if fixtureAVMode(mode) {
		t.Fatal("A/V unverified: build with mygo_avsync_fixture")
	}
	return nil
}
