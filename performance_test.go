package main

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/delivery"
	"github.com/sh4869221b/niconico-mygo-shared/danmaku"
)

func BenchmarkCommentLoad(b *testing.B) {
	for _, count := range []int{1000, 15000, 20000} {
		data := []byte(`{"meta":{"status":200},"data":{"threads":[{"comments":[` + repeatedCommentJSON(count, "row", 2000) + `]}]}}`)
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			for b.Loop() {
				rows, err := decodeNativeCommentRows(data, "sm9")
				if err != nil || len(rows) != min(count, nativeCommentLimit) {
					b.Fatal(len(rows), err)
				}
			}
		})
	}
}

func BenchmarkCommentPreparation(b *testing.B) {
	rows := make([]timedComment, nativeCommentLimit)
	for i := range rows {
		rows[i] = timedComment{Body: "弾幕コメント", VposMs: int64(i * 5), author: commentAuthor{ID: "42"}}
		if i%9 == 0 {
			rows[i].Commands = []string{"ue"}
		}
	}
	b.Run("Cues", func(b *testing.B) {
		for b.Loop() {
			_ = makeDanmakuCues(rows)
		}
	})
	cues := makeDanmakuCues(rows)
	for _, ng := range []map[commentAuthor]bool{nil, {{ID: "1"}: true}} {
		b.Run(fmt.Sprintf("NG%d", len(ng)), func(b *testing.B) {
			for b.Loop() {
				n := nativePlayer{allComments: rows, allCues: cues}
				n.filterCommentNG(ng)
				if len(n.comments) != len(cues) {
					b.Fatal("lost comments")
				}
			}
		})
	}
	b.Run("WarmLookahead", func(b *testing.B) {
		d := danmakuOverlay{Overlay: danmaku.Overlay{Measures: make(map[danmaku.MeasureKey]danmaku.Metrics)}}
		for _, cue := range cues {
			d.Measures[measureKey(cue)] = danmaku.Metrics{}
		}
		for b.Loop() {
			d.prepareUpcoming(cues[300:], 0, func() bool { return true })
		}
	})
}

func BenchmarkPlaylist(b *testing.B) {
	base, err := url.Parse("https://" + delivery.Host + "/video/playlist.m3u8")
	if err != nil {
		b.Fatal(err)
	}
	p := hlsRelay{host: "127.0.0.1:1234", playlist: base.String()}
	var text strings.Builder
	text.WriteString("#EXTM3U\n")
	for i := range 1000 {
		fmt.Fprintf(&text, "#EXTINF:2.0,\nsegment%d.cmfv\n", i)
	}
	playlist := text.String()
	for b.Loop() {
		if _, err := delivery.RewritePlaylist(playlist, base, p.playlistRouter()); err != nil {
			b.Fatal(err)
		}
	}
}
