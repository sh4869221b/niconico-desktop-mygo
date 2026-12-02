//go:build mygo_experiment_mpv && mygo_compare_native_ui

package main

import "testing"

func TestNativeComparisonUIRequiresExplicitOptIn(t *testing.T) {
	for _, value := range []string{"", "0", "true", " 1 ", "1"} {
		t.Setenv("MYGO_COMPARE_NATIVE_UI", value)
		if got := nativeComparisonUIEnabled(); got != (value == "1") {
			t.Fatalf("comparison UI with %q = %t", value, got)
		}
	}
}
