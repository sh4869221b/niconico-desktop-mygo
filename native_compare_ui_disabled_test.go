//go:build !windows || !amd64 || !mygo_experiment_mpv || !mygo_compare_native_ui

package main

import "testing"

func TestNativeComparisonUISettingIsIgnoredInOrdinaryBuild(t *testing.T) {
	t.Setenv("MYGO_COMPARE_NATIVE_UI", "1")
	if nativeComparisonUIEnabled() {
		t.Fatal("ordinary build enabled the comparison UI")
	}
}
