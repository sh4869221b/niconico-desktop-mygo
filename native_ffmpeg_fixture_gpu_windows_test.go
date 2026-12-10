//go:build mygo_measure58 && (amd64 || arm64)

package main

import "sync/atomic"

type gpuFixture struct {
	acceptWindow   atomic.Int32
	registerPlan   func(string, *certifiedVideoSeek) func()
	required       bool
	split          bool
	proven         atomic.Int32
	rendered       bool
	arm            func()
	transport      func() string
	audioSubmitted func() int64
}
