//go:build mygo_compare_native_ui && mygo_mf_stall_observer && !mygo_mf_stall_fixture

package main

import "os"

func nativeComparisonUIEnabled() bool { return os.Getenv("MYGO_COMPARE_NATIVE_UI") == "1" }
