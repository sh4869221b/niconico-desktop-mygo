package delivery

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestOutputsPreserveOrderAndMetadata(t *testing.T) {
	videos := []Track{
		{ID: "unavailable", QualityLevel: 50},
		{ID: "same-first", IsAvailable: true, QualityLevel: 4},
		{ID: "same-last", IsAvailable: true, QualityLevel: 4},
		{ID: "low", IsAvailable: true, QualityLevel: 1},
		{ID: "same-first", IsAvailable: true, QualityLevel: 0},
	}
	before := slices.Clone(videos)
	audio := []Track{{ID: "a", IsAvailable: true}}
	want := [][2]string{{"low", "a"}, {"same-first", "a"}, {"same-last", "a"}}
	if got := Outputs(videos, audio, Auto); !slices.Equal(got, want) {
		t.Fatalf("automatic pairs %v", got)
	}
	if got := Outputs(videos, audio, High); !slices.Equal(got, want[2:]) {
		t.Fatalf("high pair %v", got)
	}
	if got := Outputs(videos, audio, Economy); !slices.Equal(got, want[:1]) {
		t.Fatalf("economy pair %v", got)
	}
	if got := Outputs(videos, nil, Auto); got != nil {
		t.Fatalf("missing audio produced %v", got)
	}
	if !slices.Equal(videos, before) {
		t.Fatal("changed original tracks")
	}
}

func TestDeliveryReferencesAndExtensions(t *testing.T) {
	base, err := url.Parse("https://" + Host + "/vod/root")
	if err != nil {
		t.Fatal(err)
	}
	if !Allowed(base) || Extension(base.Path, true) != ".m3u8" || Extension(base.Path, false) != ".bin" || Extension("playlist.M3U8", false) != ".m3u8" {
		t.Fatal("playlist classification")
	}
	const asset = "https://asset.domand.nicovideo.jp/"
	for _, ref := range []string{"init.mp4", "track.m3u8", "../segment.m4s", asset + "audio.cmfa", asset + "video.cmfv"} {
		routed := 0
		playlist, err := RewritePlaylist("#EXTM3U\n"+ref+"\n", base, func(u *url.URL) string {
			routed++
			if !Allowed(u) || !u.IsAbs() {
				t.Errorf("unexpected reference %s", u)
			}
			return "local" + Extension(u.Path, false)
		})
		if err != nil || routed != 1 || !strings.HasPrefix(playlist, "#EXTM3U\nlocal.") {
			t.Errorf("ref %q: %q, %v", ref, playlist, err)
		}
	}
	for _, ref := range []string{asset + "master.m3u8", asset + "audio.mp4", "https://" + Host + ":443/manifest", "https://user@" + Host + "/vod", "track.ts#part", "http://" + Host + "/vod"} {
		if _, err := RewritePlaylist("#EXTM3U\n"+ref, base, func(*url.URL) string { t.Fatal("unexpected route"); return "" }); err == nil {
			t.Errorf("accepted %q", ref)
		}
	}
}
