//go:build !windows || !amd64 || !mygo_experiment_mpv || !mygo_compare_output

package main

import (
	"net/http"
	"os"
)

func prepareFixtureOutput(_ *os.Root, args []string) ([]string, error) { return args, nil }
func fixtureOutputHideBackendDetails(bool) bool                        { return false }
func fixtureOutputStartup(bool, string)                                {}
func fixtureOutputHTTP(next http.Handler) http.Handler                 { return next }
