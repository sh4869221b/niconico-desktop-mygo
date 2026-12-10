//go:build mygo_measure58 && !mygo_avsync_fixture && (amd64 || arm64)

package main

import "testing"

func openFixtureAV(t *testing.T, mode, _ string) *fixtureAVSession {
	t.Helper()
	if mode == "avsync" || mode == "avsync-video" {
		t.Fatal("build the fixture with mygo_avsync_fixture for A/V measurements")
	}
	return nil
}
