//go:build (!windows || !amd64) && mygo_compare_native_ui && mygo_mf_stall_observer && !mygo_mf_stall_fixture

package main

func nativeComparisonUIEnabled() bool { return false }
