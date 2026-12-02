//go:build !windows || !amd64 || !mygo_experiment_mpv || !mygo_compare_native_ui

package main

func nativeComparisonUIEnabled() bool { return false }
