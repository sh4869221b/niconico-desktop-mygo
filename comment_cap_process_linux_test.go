//go:build mygo_comment_budget

package main

// Windows CI supplies process working set via GetProcessMemoryInfo.
func auditWorkingSet() uint64 { return 0 }
