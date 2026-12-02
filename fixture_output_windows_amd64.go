//go:build mygo_experiment_mpv && mygo_compare_output

package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/compareoutput"
)

func prepareFixtureOutput(root *os.Root, args []string) ([]string, error) {
	if len(args) == 0 || args[0] != "--diagnostic-output" {
		return args, nil
	}
	startup := len(args) == 5 && args[4] == "--diagnostic-mf-startup"
	if !fixtureDanmakuDiagnostic || (len(args) != 4 && !startup) || !filepath.IsAbs(args[1]) || args[2] != "--diagnostic-danmaku-on" {
		return nil, errors.New("usage: --libmpv-fixture <synthetic HLS directory> --diagnostic-output <new absolute JSON path> --diagnostic-danmaku-on <new absolute JSON path> [--diagnostic-mf-startup]")
	}
	if os.Getenv("MYGO_UNCAPPED") != "" {
		return nil, errors.New("output fixture requires normal paced presents")
	}
	f, err := root.Open("fixture-sha256.json")
	if err != nil {
		return nil, errors.New("fixed synthetic HLS receipt required")
	}
	payload, err := io.ReadAll(io.LimitReader(f, 32769))
	f.Close()
	if err != nil || len(payload) > 32768 {
		return nil, errors.New("fixed synthetic HLS receipt unreadable")
	}
	var receipt struct {
		Schema   string          `json:"schema"`
		Size     [2]int          `json:"native_size"`
		FPS      int             `json:"frame_rate"`
		Duration int             `json:"duration_seconds"`
		Hold     json.RawMessage `json:"video_hold"`
	}
	if json.Unmarshal(payload, &receipt) != nil || receipt.Schema != "mygo-fixed-high-fixture-v1" ||
		receipt.Size != [2]int{compareoutput.Width, compareoutput.Height} ||
		(receipt.FPS != 30 && receipt.FPS != 60) || receipt.Duration != 30 {
		return nil, errors.New("unexpected fixed synthetic HLS receipt")
	}
	exeSHA, err := fixtureExeSHA()
	if err != nil {
		return nil, err
	}
	backend := "mf"
	if useNativeMPV() {
		backend = "libmpv-d3d11"
	}
	if startup && (backend != "mf" || receipt.FPS != 30) {
		return nil, errors.New("startup diagnostics require the fixed MF 30 fps fixture")
	}
	out, err := os.OpenFile(args[1], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, errors.New("could not create the new output receipt")
	}
	if err := compareoutput.Start(backend, fmt.Sprintf("%x", sha256.Sum256(payload)), exeSHA, receipt.FPS, len(receipt.Hold) == 0); err != nil {
		out.Close()
		return nil, err
	}
	if startup {
		compareoutput.Active().MFStartup = compareoutput.NewMFStartup()
	}
	mygo.App.OnQuit(func() {
		result := compareoutput.Finish()
		err := json.NewEncoder(out).Encode(result)
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "could not write the output receipt")
		}
	})
	return args[2:4], nil
}

func fixtureOutputHideBackendDetails(fixture bool) bool {
	trace := compareoutput.Active()
	return fixture && trace != nil && trace.FPS == 30
}

func fixtureOutputStartup(fixture bool, outcome string) {
	if trace := compareoutput.Active(); fixture && trace != nil && trace.MFStartup != nil {
		if outcome == "" {
			trace.MFStartup.Open(compareoutput.Tick())
		} else {
			trace.MFStartup.Finish(outcome, compareoutput.Tick)
		}
	}
}

func fixtureOutputHTTP(next http.Handler) http.Handler {
	trace := compareoutput.Active()
	if trace == nil || trace.MFStartup == nil {
		return next
	}
	startup := trace.MFStartup
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			startup.Request(compareoutput.StartupRequestClass(r.URL.Path), compareoutput.Tick)
		}
		next.ServeHTTP(w, r)
	})
}

func fixtureExeSHA() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", errors.New("diagnostic executable identity unavailable")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("diagnostic executable identity unavailable")
	}
	defer f.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return "", errors.New("diagnostic executable identity unavailable")
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}
