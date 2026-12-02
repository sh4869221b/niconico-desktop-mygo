//go:build !windows || !amd64 || !mygo_experiment_mpv || !mygo_compare_output

package main

import "os"

func prepareFixtureOutput(_ *os.Root, args []string) ([]string, error) { return args, nil }
func fixtureOutputHideBackendDetails(bool) bool                        { return false }
