package main

import "path/filepath"

// newBrowser loads local preferences without building windows or querying
// remote services. Each failed read keeps its own fallback and write guard.
func newBrowser(configDir string) *browser {
	b := &browser{index: -1, showLibrary: true, playMode: webPlayback, nativeVolume: defaultNativeVolume}
	if configDir == "" {
		b.storeWarning = "保存先を取得できません。"
		return b
	}
	profileDir := filepath.Join(configDir, "NiconicoDesktopMyGo")
	b.playbackPath = filepath.Join(profileDir, "playback.json")
	b.historySettingsPath = filepath.Join(profileDir, "history.json")
	b.historyDisabled, b.historySettingsErr = loadHistoryRecording(b.historySettingsPath)
	if prefs, err := loadNativeDisplay(b.nativeDisplayPath()); err == nil {
		b.nativeDisplay = prefs
	} else {
		b.nativeDisplayNotice = "表示設定を読み込めませんでした。"
	}

	b.layoutPath = filepath.Join(profileDir, "layout.json")
	b.showLibrary, b.layoutLoadErr = loadSidebarVisibility(b.layoutPath)
	if audio, err := loadNativeAudio(b.nativeAudioPath()); err == nil {
		b.nativeVolume, b.nativeMuted = audio.Volume, audio.Muted
	} else {
		b.nativeAudioNotice = "音量・ミュート設定を読み込めませんでした。"
	}

	b.closeHelpPath = filepath.Join(profileDir, "close-help.json")
	b.closeHelpAcknowledged = loadCloseHelp(b.closeHelpPath)
	b.searchSortPath = filepath.Join(profileDir, "search-sort.json")
	b.searchDefault = loadSearchSort(b.searchSortPath)
	if prefs, err := loadPlayback(b.playbackPath); err == nil {
		b.playMode, b.nativeQuality = prefs.Player, prefs.streamQuality()
		b.danmakuFontSize = prefs.DanmakuFontSize
	} else {
		b.playbackNotice = "再生設定を読み込めませんでした。既定の公式プレーヤーを使います。"
		b.playbackBlocked = true
	}

	b.libraryPath = filepath.Join(profileDir, "library.json")
	ngPath := filepath.Join(profileDir, "comment-ng.json")
	var err error
	b.commentNG, err = loadCommentNG(ngPath)
	if err != nil {
		b.ngReadWarning = "NG設定を読み込めません。元ファイルを保護しています: " + ngPath
	}
	b.data, err = loadLibrary(b.libraryPath)
	if err != nil {
		b.storeWarning = "保存ファイルを読み込めません。上書きは行いません: " + b.libraryPath
	}
	return b
}
