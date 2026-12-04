//go:build !windows || !mygo_mf_stage_diag || !mygo_mf_stage_recheck

package main

import (
	"time"
)

const mfRecheckBuild = false

type mfRecheckScenario struct{}

func (*mfRecheckScenario) stateKey(key string) string { return key }

func (*mfRecheckScenario) configure([]string) int                                         { return 0 }
func (*mfRecheckScenario) appReturned(bool) int                                           { return 0 }
func (*mfRecheckScenario) active() bool                                                   { return false }
func (*mfRecheckScenario) settingsDir() string                                            { return "" }
func (*mfRecheckScenario) applySettings(*browser)                                         {}
func (*mfRecheckScenario) beforeStartupLogin(uint64)                                      {}
func (*mfRecheckScenario) loginResult(*browser, uint64, loginState, bool, bool, string)   {}
func (*mfRecheckScenario) startVideo(*browser, *playerWindow, *nativePlayer) bool         { return false }
func (*mfRecheckScenario) fail(string)                                                    {}
func (*mfRecheckScenario) streamFailed(*playerWindow, *nativePlayer, error)               {}
func (*mfRecheckScenario) noStream(*playerWindow, *nativePlayer)                          {}
func (*mfRecheckScenario) observeVideo(*playerWindow, *nativePlayer, time.Duration, bool) {}

func (*mfRecheckScenario) playerClosed(*playerWindow) {}
