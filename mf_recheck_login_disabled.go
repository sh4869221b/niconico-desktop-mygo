//go:build !mygo_mf_stage_diag || !mygo_mf_stage_recheck

package main

import "context"

func recheckLoginState(context.Context, catalog) (loginState, string) { return loginUnknown, "" }
