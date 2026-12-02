//go:build mygo_experiment_mpv

package main

import (
	"fmt"
	"os"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

func useNativeMPV() bool { return os.Getenv("MYGO_NATIVE_BACKEND") == "libmpv-d3d11" }

func nativeVideoBackend() string {
	if useNativeMPV() {
		return "libmpv"
	}
	return "Windows の動画再生機能"
}

func openNativeVideo(url string, origin time.Time) (*ui.VideoPlayer, func() string, func() video.MPVTerminal, error) {
	if !useNativeMPV() {
		s, err := video.OpenURL(url)
		return s, nil, nil, err
	}
	cache := !origin.IsZero() && os.Getenv("MYGO_COMPARE_NATIVE_CACHE") == "1"
	s, stats, terminal, err := video.OpenD3D11MPVURLObservedTimeline(url, os.Getenv("MYGO_LIBMPV_DLL"),
		os.Getenv("MYGO_LIBMPV_HWDEC") != "off", origin, cache)
	if err != nil {
		return nil, nil, nil, err
	}
	var text string
	var next time.Time
	var previous video.D3D11MPVStats
	return s, func() string {
		now, current := time.Now(), stats()
		if !now.Before(next) || current.FirstPresented != previous.FirstPresented ||
			current.Decoder != previous.Decoder || current.AudioOut != previous.AudioOut ||
			current.Volume != previous.Volume || current.Muted != previous.Muted {
			text = nativeMPVDiagnostic(current)
			previous, next = current, now.Add(250*time.Millisecond)
		}
		return text
	}, terminal, nil
}

func nativeMPVDiagnostic(d video.D3D11MPVStats) string {
	decoder := d.Decoder
	switch {
	case decoder == "":
		decoder = "確認中"
	case decoder == "no" && d.HardwareRequested:
		decoder = "ソフトウェアへフォールバック"
	case decoder == "no":
		decoder = "ソフトウェア指定"
	}
	audioOut := d.AudioOut
	if audioOut == "" {
		audioOut = "未検出"
	}
	presented := "待機中"
	if d.FirstPresented {
		presented = "表示済み"
	}
	clock := func(t time.Duration, known bool) string {
		if !known {
			return "—"
		}
		return fmt.Sprintf("%d ms", t.Milliseconds())
	}
	return fmt.Sprintf("%s / D3D11 Render API (%s) / %d×%d / %d GPU 書込 / 初回 %s / 復号 %s / 音声 %s / 音声時計 %s / A/V差 %s / 音量 %.0f%% / ミュート %t / ドロップ %d (復号)・%d (出力)",
		d.Version, d.VideoOut, d.Width, d.Height, d.Rendered, presented, decoder, audioOut, clock(d.AudioPTS, d.AudioClock),
		clock(d.AVSync, d.AVSyncKnown), d.Volume, d.Muted, d.DecoderDrops, d.OutputDrops)
}
