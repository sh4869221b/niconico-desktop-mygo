//go:build mygo_measure58 && (amd64 || arm64)

package main

import "sync/atomic"

type gpuFixture struct {
	required       bool
	split          bool
	proven         atomic.Int32
	rendered       bool
	arm            func()
	transport      func() string
	audioSubmitted func() int64
}
