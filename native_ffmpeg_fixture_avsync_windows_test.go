//go:build mygo_measure58 && (amd64 || arm64)

package main

import "time"

type fixtureAVSession struct {
	arm    func()
	seek   func()
	report func() error
	stop   func()
}

func fixtureAVMode(mode string) bool { return mode == "avsync" || mode == "present-only" }

func fixtureLongSet(set string) bool { return set == "long" || set == "long-offset" }

const fixtureAVSeekTarget = 176750 * time.Millisecond
