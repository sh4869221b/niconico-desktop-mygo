//go:build !windows || !amd64 || !mygo_experiment_mpv || !mygo_compare_danmaku

package main

import "errors"

const fixtureDanmakuDiagnostic = false

func prepareFixtureDanmaku(args []string) (func(*browser), error) {
	if len(args) != 0 {
		return nil, errors.New("usage: --libmpv-fixture <synthetic HLS directory>")
	}
	return nil, nil
}
