//go:build mygo_measure58 && (amd64 || arm64)

package main

import "time"

type fixtureAVSession struct {
	arm    func()
	seek   func(time.Duration)
	report func() error
	stop   func()
}
