//go:build mygo_experiment_mpv && mygo_compare_native_ui

package main

import "os"

func nativeComparisonUIEnabled() bool {
	return os.Getenv("MYGO_COMPARE_NATIVE_UI") == "1"
}
