//go:build !mygo_external_auth_demo

package main

import (
	"fmt"
	"os"

	"github.com/egoist/mygo"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
)

func main() {
	mygo.App.SetName(appName)
	b := &browser{index: -1, showLibrary: true}
	initial := home
	if len(os.Args) > 1 && nicourl.ParseNavigation(os.Args[1]) != nil {
		initial = os.Args[1]
	}
	mygo.App.WhenReady(func() { b.start(initial) })
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
