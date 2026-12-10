//go:build !mygo_experiment_mpv || !windows || !amd64

package main

const mpvFixtureBuilt = false

func runMPVFixture([]string) bool { return false }
