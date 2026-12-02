//go:build mygo_libvlc && (windows || linux) && (amd64 || arm64)

package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

const libvlcDirectoryEnv = "MYGO_LIBVLC_DIR"

func openNativePlayback(local string, fixture bool) (*ui.VideoPlayer, func() string, error) {
	if directory := os.Getenv(libvlcDirectoryEnv); directory != "" {
		if fixture && os.Getenv("MYGO_LIBVLC_DIAGNOSTICS") == "1" {
			return video.OpenLibVLCURLDiagnostic(local, directory)
		}
		player, err := video.OpenLibVLCURL(local, directory)
		return player, nil, err
	}
	player, err := video.OpenURL(local)
	return player, nil, err
}

func nativeDecoderName() string {
	if os.Getenv(libvlcDirectoryEnv) != "" {
		return "LibVLC"
	}
	if runtime.GOOS == "linux" {
		return "GStreamer"
	}
	return "Windows の動画再生機能"
}

func waitNativePlayback() { video.WaitLibVLC() }

func playbackFixture(args []string) (func(), error) {
	if len(args) == 0 || args[0] != "--playback-fixture" {
		return nil, nil
	}
	if len(args) != 2 {
		return nil, errors.New("usage: --playback-fixture http://127.0.0.1:8765/")
	}
	root, err := url.Parse(args[1])
	if err != nil || root.Scheme != "http" || root.Hostname() != "127.0.0.1" || root.User != nil ||
		root.Opaque != "" || root.RawQuery != "" || root.Fragment != "" || (root.Path != "" && root.Path != "/") {
		return nil, errors.New("the playback fixture needs an HTTP loopback root URL on 127.0.0.1")
	}
	fixture := &nativePlaybackFixture{
		playlists: [3]string{
			root.JoinPath("index.m3u8").String(),
			root.JoinPath("low", "index.m3u8").String(),
			root.JoinPath("high", "index.m3u8").String(),
		},
	}
	for sec := 0; sec < 1800; sec += 2 {
		fixture.comments = append(fixture.comments,
			timedComment{Body: fmt.Sprintf("合成弾幕 %02d:%02d", sec/60, sec%60), VposMs: int64(sec) * 1000, Commands: []string{"ue", "yellow"}},
			timedComment{Body: fmt.Sprintf("弾幕 %02d:%02d", sec/60, sec%60), VposMs: int64(sec)*1000 + 1000},
		)
	}
	return func() {
		p := &playerWindow{mode: nativePlayback}
		b := &browser{player: p, nativeFixture: fixture, nativeVolume: 20}
		title := "MyGo HLS fixture / " + nativeDecoderName()
		p.title = title
		p.win = mygo.NewWindow(mygo.WindowOptions{
			Title: title, Width: 1060, Height: 700, MinWidth: 560, MinHeight: 420,
			Content: ui.View(func(c *ui.Context) { b.drawPlayer(p, c) }),
		})
		p.win.OnBlur(p.cancelNativeScrub)
		p.win.OnClosed(func() {
			b.closed = true
			p.stopNative()
			mygo.App.Quit()
		})
		b.loadNativePlayer(p, screenRoute{})
	}, nil
}
