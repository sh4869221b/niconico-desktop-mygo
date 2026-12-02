//go:build mygo_experiment_mpv

package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
)

// The fixture opens the same player window and exercises the same quality
// reload path. It supplies local playlists and comments in place of APIs.
func startNativeExperiment(args []string) bool {
	if len(args) == 0 || args[0] != "--libmpv-fixture" {
		return false
	}
	if len(args) < 2 || !fixtureDanmakuDiagnostic && len(args) != 2 {
		fixtureExit(errors.New("--libmpv-fixture <合成 HLS のディレクトリ>"))
	}
	root, err := os.OpenRoot(args[1])
	if err != nil {
		fixtureExit(err)
	}
	for _, name := range []string{"master.m3u8", "economy/index.m3u8", "high/index.m3u8"} {
		if _, err := root.Stat(name); err != nil {
			fixtureExit(err)
		}
	}
	flags, err := prepareFixtureOutput(root, args[2:])
	if err != nil {
		fixtureExit(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		fixtureExit(err)
	}
	danmaku, err := prepareFixtureDanmaku(flags)
	if err != nil {
		fixtureExit(err)
	}
	settings, err := os.MkdirTemp("", "mygo-libmpv-fixture-")
	if err != nil {
		fixtureExit(err)
	}
	server := &http.Server{Handler: fixtureOutputHTTP(http.FileServerFS(root.FS())), ReadHeaderTimeout: 3 * time.Second}
	go server.Serve(listener)
	mygo.App.SetName("Niconico Desktop MyGo Libmpv Fixture")
	mygo.App.OnQuit(func() {
		_ = server.Close()
		_ = root.Close()
		_ = os.RemoveAll(settings)
	})
	mygo.App.WhenReady(func() {
		b := &browser{nativeFixture: "http://" + listener.Addr().String(), nativeVolume: defaultNativeVolume,
			playbackPath: filepath.Join(settings, "playback.json"), historyDisabled: true}
		if danmaku != nil {
			danmaku(b)
		}
		route := routeFor("https://www.nicovideo.jp/watch/sm1")
		b.showPlayer(route.target, route, nativePlayback, "")
	})
	return true
}

func fixtureExit(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(2)
}

func (b *browser) openNativeFixture(p *playerWindow, n *nativePlayer, restore *nativeQualityState) {
	playlist := "master.m3u8"
	switch n.quality {
	case qualityEconomy:
		playlist = "economy/index.m3u8"
	case qualityHigh:
		playlist = "high/index.m3u8"
	}
	var comments []timedComment
	for seconds := 2; seconds < 72; seconds += 2 {
		comments = append(comments, timedComment{Body: fmt.Sprintf("合成コメント %02d 秒", seconds), VposMs: int64(seconds) * 1000})
	}
	n.stagedComments = &nativeCommentData{rows: comments, cues: makeDanmakuCues(comments)}
	n.loadingStream, n.recorded = false, true
	n.commentNotice, n.tagNotice = "", ""
	b.openNativeVideo(p, n, b.nativeFixture+"/"+playlist, "合成 HLS · "+playlist, restore)
	p.win.Invalidate()
}
