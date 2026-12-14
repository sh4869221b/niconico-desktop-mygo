package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/settingsfile"
)

const appName = "Niconico Desktop MyGo"

// Set by the release workflow. It does not change the WebView2 profile name.
var version = "dev"

// TODO(mygo 1.0): ui.Element is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
type browser struct {
	ngRevision          *ui.Signal[uint64]
	footerRevision      *ui.Signal[uint64]
	closeHelpVisible    *ui.Signal[bool]
	sidebarLayout       *ui.Signal[sidebarLayoutState]
	sidebarFilter       *ui.Signal[sidebarFilterState]
	libraryListRevision *ui.Signal[uint64]
	catalogRevision     *ui.Signal[uint64]
	surface             *ui.Signal[browseSurface]
	settingsOpen        *ui.Signal[bool]

	loginWindowPending            bool
	loginWindow                   *loginWindow
	themeCache                    appThemeCache
	win                           *mygo.Window
	web                           *mygo.WebView
	source, title, status         string
	searchInput                   searchInput
	libraryPath, storeWarning     string
	commentLanguageWarning        bool
	data                          library
	pendingLibraryEdits           []func(*library) bool
	librarySaves                  *librarySaveSession
	libraryCloseReady             bool
	libraryClosePreparing         bool
	resumingSaveClose             func()
	checkingSaveClose             bool
	saveCloseNotice               string
	librarySessionEnding          bool
	undoPending                   *libraryRemoval
	pendingPinAdds                map[string]int
	history, loaded, closed       bool
	showLibrary                   bool
	libraryQuery, libraryKind     string
	libraryExpanded, focusContent bool
	pinnedLibrary, watchedLibrary libraryList
	undoRemoval                   *libraryRemoval

	historySettingsPath, historyPeriod, historyNotice string
	historySettingsErr                                error
	historyDisabled                                   bool
	historyRecordingSignal                            *ui.Signal[historyRecordingControl]
	historySettingsChecked                            time.Time
	historySettingPending                             bool
	historyErasePending                               []entry

	storageOpen, storageBusy, playbackBlocked bool
	storageFiles                              []profileFile
	storageNotice, ngReadWarning              string

	layoutPath                   string
	layoutLoadErr                error
	layoutRevision               uint64
	searchText                   *ui.Signal[string]
	searchMode                   *ui.Signal[searchRouteMode]
	closeHelpPath                string
	closeHelpAcknowledged        bool
	session                      *mygo.Session
	loginState                   loginState
	loginBusy                    bool
	loginCheck                   uint64
	loginCancel                  context.CancelFunc
	loginEvidence                loginEvidence
	loginRequired                bool
	loginCheckUncertain          bool
	officialLogin                officialLoginVisit
	official, openingOfficial    bool
	officialLoading              bool
	loginHelp                    bool
	officialTarget               string
	officialTitleSource          string
	catalog                      catalog
	thumbnails                   *thumbnails
	navigation                   []screenRoute
	nativeVisits                 []*catalogVisit
	activeSearchTagLookup        *searchTagLookup
	searchTagCache               searchTagCache
	dispatchCatalog              func(func())
	index                        int
	userNames                    map[string]string
	result                       catalogPage
	knownVideoDetails            map[string]videoDetails
	resultErr                    error
	busy                         bool
	cancel                       context.CancelFunc
	epoch                        uint64
	player                       *playerWindow
	playbackRequest              uint64
	playMode                     playbackMode
	showPlaybackSettings         bool
	playbackPath, playbackNotice string
	commentNG                    commentNG
	settingsNG                   nativePlayer
	commentNGSaves               *commentNGSaver
	nativeVolume                 float64
	statusAnnouncements          []string
	loginToolbarRevision         *ui.Signal[uint64]
	announcedResult              string
	announcedResultEpoch         uint64
	nativeDisplay                nativeDisplayPreferences
	nativeDisplayNotice          string
	danmakuFontSize              danmakuFontSize
	danmakuFontNotice            string
	nativeMuted                  bool
	nativeAudioNotice            string
	nativeAudioSaves             *nativeAudioSaver
	nativeQuality                streamQuality
	nativeQualityNotice          string
	nativeQualitySaves           *nativeQualitySaver

	searchFocus, libraryFocus, contentFocus ui.Element
	libraryRegion, contentRegion            ui.Element

	searchSortPath, searchSortNotice string
	searchDefault                    searchSortPreference
	pendingSearchOrders              map[string]*searchSortPreference
}

func main() {
	mygo.App.SetName(appName)
	// Read local files while MyGo initializes its platform backend. Only
	// the UI thread owns the browser after receiving it from the worker.
	ready := make(chan *browser, 1)
	go func() {
		b := &browser{index: -1, showLibrary: true}
		b.loadStartupSettings()
		ready <- b
	}()
	initial := home
	if len(os.Args) > 1 && nicourl.ParseNavigation(os.Args[1]) != nil {
		initial = os.Args[1]
	}
	mygo.App.WhenReady(func() {
		b := <-ready
		b.start(initial)
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func (b *browser) loadStartupSettings() {
	b.playMode = webPlayback
	b.nativeVolume = defaultNativeVolume
	if dir, err := os.UserConfigDir(); err == nil {
		profileDir := filepath.Join(dir, "NiconicoDesktopMyGo")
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
		b.commentNG, err = loadCommentNG(ngPath)
		if err != nil {
			b.ngReadWarning = "NG設定を読み込めません。元ファイルを保護しています: " + ngPath
		}
		b.data, err = loadLibrary(b.libraryPath)
		if err != nil {
			b.storeWarning = "保存ファイルを読み込めません。上書きは行いません: " + b.libraryPath
		}
	} else {
		b.storeWarning = "保存先を取得できません。"
	}
}

func (b *browser) start(initial string) {
	b.win = mygo.NewWindow(mygo.WindowOptions{
		StateKey: "main", Title: appName + " " + version, Width: 1260, Height: 850, MinWidth: 640, MinHeight: 520,
		Content: ui.View(b.draw), Page: mygo.PageOptions{DevTools: mygo.DevToolsDisabled},
	})
	_ = b.win.SetIcon(appIconPNG)
	if b.storeWarning == "" {
		b.startLibrarySaves(mygo.RunOnMain)
	}
	b.startNativeAudioSaves(mygo.RunOnMain)
	b.startCommentNGSaves(mygo.RunOnMain)
	b.startNativeQualitySaves(mygo.RunOnMain)
	b.win.OnClose(func(event *mygo.CloseEvent) {
		if !b.requestAppSaveClose(b.win.Close) {
			event.PreventDefault()
		}
	})
	removeQuitListener := mygo.App.OnBeforeQuit(func(event *mygo.QuitEvent) {
		if event.SessionEnding {
			b.librarySessionEnding = true
			b.nativeAudioSaves.finishSession()
			return
		}
		if !b.requestAppSaveClose(b.win.Close) {
			event.PreventDefault()
		}
	})
	b.session = mygo.NewSession("niconico-desktop-mygo")
	b.catalog = newCatalog(func(target string) (*http.Cookie, error) {
		return readSessionCookie(b.session.Cookies.List, target, time.Now())
	})
	b.thumbnails = newThumbnails(nil)
	b.win.OnClosed(func() {
		b.closed = true
		if w := b.loginWindow; w != nil {
			w.win.Close()
		}
		removeQuitListener()
		if b.loginCancel != nil {
			b.loginCancel()
		}
		b.cancelLoad()
		if play := b.player; play != nil {
			play.win.Close()
		}
		if b.librarySaves != nil {
			close(b.librarySaves.queue.stop)
		}
	})
	b.openNative(routeFor(home), true)
	b.checkLogin()
	if initial != home {
		b.navigate(initial)
	}
}

func (b *browser) officialWebViewOptions(preload string) mygo.WebViewOptions {
	return mygo.WebViewOptions{Page: mygo.PageOptions{
		Untrusted: true, DevTools: mygo.DevToolsDisabled, Session: b.session,
		PreloadScript: preload, ZoomControl: true,
	}}
}

func (b *browser) attachOfficial() {
	if b.closed || !b.official || b.web != nil || b.openingOfficial {
		return
	}
	b.openingOfficial = true
	defer func() { b.openingOfficial = false }()
	b.commentLanguageWarning = setJapaneseComments(b.session.Cookies.Set, time.Now()) != nil
	if b.closed || !b.official {
		return
	}
	view, err := b.win.NewWebView(b.officialWebViewOptions(""))
	if err != nil {
		b.officialLoading = false
		b.reportStatus("WebView2を起動できません。Microsoft Edge WebView2 Runtimeを確認してください。")
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
		b.win.Invalidate()
		return
	}
	if b.closed || !b.official {
		view.Destroy()
		return
	}
	b.web = view
	b.updateBrowseSurface()
	p := view.Page()
	active := func() bool { return !b.closed && b.official && b.web == view }
	p.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if !active() {
			e.PreventDefault()
			return
		}
		if nicourl.ParseNavigation(e.URL) == nil {
			e.PreventDefault()
			message := "ニコニコ以外への移動をブロックしました。"
			if b.officialTarget == login {
				message += "外部事業者のログインは利用できません。"
				b.loginHelp = true
				b.updateBrowseSurface()
			}
			b.reportStatus(message)
		} else if b.routeOfficialSignIn(e.URL) || b.playOfficialLink(view, e.URL, false) {
			e.PreventDefault()
		} else {
			b.trackOfficialLogin(&b.officialLogin, e.URL)
			b.loading()
		}
		b.win.Invalidate()
	})
	p.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		if !active() {
			return nil
		}
		u := nicourl.ParseNavigation(req.URL)
		if u != nil && (req.UserInitiated || strings.EqualFold(u.Hostname(), "account.nicovideo.jp")) {
			target := u.String()
			if b.routeOfficialSignIn(target) || b.playOfficialLink(view, target, false) {
				return nil
			}
			// Do not re-enter the WebView2 callback to navigate.
			go mygo.RunOnMain(func() {
				if active() {
					b.beginOfficialLoading()
					b.loadOfficial(target)
				}
			})
		} else {
			message := "アプリ外の新規ウィンドウは開きません。"
			if b.officialTarget == login {
				message += "ニコニコのログイン方法を選んでください。"
				b.loginHelp = true
				b.updateBrowseSurface()
			}
			b.reportStatus(message)
		}
		return nil
	})
	p.OnDidNavigate(func(raw string) {
		if !active() {
			return
		}
		b.trackOfficialLogin(&b.officialLogin, raw)
		b.loading()
		b.playOfficialLink(view, raw, true)
		b.win.Invalidate()
	})
	p.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
		e.PreventDefault()
		if !active() {
			return
		}
		b.title, b.officialTitleSource = e.Title, p.URL()
		if !p.IsLoading() {
			b.updateOfficialPinTitle()
		}
		b.win.Invalidate()
	})
	p.OnDidFinishLoad(func() {
		if !active() {
			return
		}
		raw := p.URL()
		if b.playOfficialLink(view, raw, true) {
			return
		}
		b.finishOfficialLogin(&b.officialLogin, raw)
		b.finishOfficialPage(raw)
		b.showSearchRoute(routeFor(raw))
		if b.loaded {
			b.reportStatus("ニコニコ公式ページ")
		} else {
			b.reportStatus("対応するページを開いてください。")
		}
		b.win.Invalidate()
	})
	p.OnDidFailLoad(func(_ *mygo.LoadError) {
		if !active() {
			return
		}
		b.loaded = false
		b.officialLoading = false
		b.reportStatus("ページを読み込めませんでした。接続を確認してください。")
		b.win.Invalidate()
	})
	p.OnRenderProcessGone(func(_ string) {
		if !active() {
			return
		}
		b.loaded = false
		b.officialLoading = false
		b.reportStatus("表示が終了しました。「更新」で再読み込みできます。")
		b.win.Invalidate()
	})
	b.loadOfficial(b.officialTarget)
	// pushState and hash changes do not always emit a new-document event.
	watchWebSource(active, func() {
		raw := p.URL()
		if !b.playOfficialLink(view, raw, true) && b.loaded && raw != b.source {
			b.source = raw
			b.footerChanged()
			b.showSearchRoute(routeFor(raw))
			b.win.Invalidate()
		}
	})
}

func (b *browser) beginOfficialLoading() {
	b.officialLoading = false
	b.loading()
}

func (b *browser) loading() {
	b.loaded = false
	if !b.officialLoading {
		b.officialLoading = true
		b.reportStatus("読み込み中…")
	}
	b.title, b.officialTitleSource = "", ""
}

func (b *browser) loadOfficial(target string) {
	if b.web == nil || nicourl.ParseNavigation(target) == nil {
		return
	}
	b.trackOfficialLogin(&b.officialLogin, target)
	b.loading()
	if err := b.web.Page().LoadURL(target); err != nil {
		b.officialLoading = false
		b.reportStatus("ページを開けませんでした。")
	}
	// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
	b.win.Invalidate()
}

func (b *browser) current() string {
	if b.official {
		if b.loaded && b.web != nil {
			return b.source
		}
		return ""
	}
	if b.index < 0 {
		return ""
	}
	return b.navigation[b.index].target
}

func (b *browser) currentTitle() string {
	if b.official {
		return b.title
	}
	title := b.result.title
	if b.index >= 0 && b.navigation[b.index].kind == screenSearch && title != "" {
		title = searchOrderTitle(title, b.navigation[b.index])
	}
	return title
}

func persistLibraryEdits(path string, pendingEdits []func(*library) bool, edit func(*library) bool) (latest library, changed bool, err error) {
	latest, changed, _, err = persistLibraryTransaction(path, pendingEdits, edit, libraryProgress{}, nil)
	return latest, changed, err
}

func persistLibraryTransaction(path string, pendingEdits []func(*library) bool, edit func(*library) bool, progress libraryProgress, snapshot *libraryProgressSnapshot) (latest library, changed, unchangedSnapshot bool, err error) {
	if len(pendingEdits) != 0 {
		snapshot = nil
	}
	err = observeLibrary60("transaction", func() error {
		return settingsfile.WithLock(path, func() error {
			raw, err := readLibrary(path)
			if err != nil {
				return err
			}
			if snapshot != nil {
				if snapshot.matches(progress, raw) {
					unchangedSnapshot = true
					return nil
				}
				*snapshot = libraryProgressSnapshot{}
			}
			latest, err = decodeLibrary(raw)
			if err != nil {
				return err
			}
			dirty := false
			for _, pending := range pendingEdits {
				dirty = pending(&latest) || dirty
			}
			changed = edit(&latest)
			if dirty || changed {
				return saveLibrary(path, latest)
			}
			if snapshot != nil && cap(raw) <= maxProgressSnapshotBytes && progress.recorded(latest.History) {
				*snapshot = libraryProgressSnapshot{progress: progress, raw: raw}
			}
			return nil
		})
	})
	return latest, changed, unchangedSnapshot, err
}

func (b *browser) changeLibrary(edit func(*library) bool) (changed, saved bool) {
	defer b.forgetRemovedPlayerPreviousView()
	defer b.invalidateLibraryLists()
	if b.storeWarning != "" {
		return edit(&b.data), false
	}
	latest, changed, err := persistLibraryEdits(b.libraryPath, b.pendingLibraryEdits, edit)
	if err != nil {
		changed = edit(&b.data)
		if changed {
			b.pendingLibraryEdits = append(b.pendingLibraryEdits, edit)
		}
		b.reportStatus("保存に失敗しました。次に登録や履歴を操作したときに再試行します。")
		return changed, false
	}
	b.pendingLibraryEdits = nil
	b.data = latest
	return changed, true
}

func (b *browser) recordVideo(p *playerWindow, raw, title string) bool {
	e, ok := makeEntry(raw, title)
	if p == nil || b.player != p || !ok || e.Kind != "動画" {
		return true
	}
	b.rememberPlayerPreviousView(p, e.URL)
	if p.historyTarget != "" {
		if saved, ok := makeEntry(p.historyTarget, title); ok && saved.URL == e.URL {
			e = saved
		} else {
			p.historyTarget = ""
		}
	}
	suppressHistory := p.historySuppressed[e.URL]
	newVisit := p.historyVisitURL != e.URL
	async := b.librarySaves != nil
	visit := p.queuedHistoryVisit
	if newVisit || visit == nil {
		visit = new(time.Time)
	}
	canRecord := b.canRecordHistory
	if async {
		path := b.historySettingsPath
		canRecord = func() bool { return canRecordAt(path) }
	}
	visitedAt := time.Now().UTC()
	recording := false
	var recordedAt time.Time
	edit := func(data *library) bool {
		recordedAt = time.Time{}
		pinUpdated := data.fillPinTitle(e)
		recording = !suppressHistory && canRecord()
		if !recording {
			return pinUpdated
		}
		next := e
		next.LastViewedAt = visitedAt
		i := slices.IndexFunc(data.History, func(x entry) bool { return x.URL == e.URL })
		if async && !visit.IsZero() && (i < 0 || !data.History[i].LastViewedAt.Equal(*visit)) {
			// A title event for an existing visit must not resurrect a removed
			// entry or replace another process's newer visit.
			return pinUpdated
		}
		if i >= 0 {
			previous := data.History[i]
			if async && visit.IsZero() && previous.LastViewedAt.After(visitedAt) {
				return pinUpdated
			}
			next = copyHistoryProgress(next, previous)
			if next.Title == next.URL {
				next.Title = previous.Title
			}
			sameVisit := !newVisit
			if async {
				sameVisit = !visit.IsZero()
			}
			if !previous.LastViewedAt.IsZero() && (sameVisit || previous.LastViewedAt.After(visitedAt)) {
				next.LastViewedAt = previous.LastViewedAt
			}
		}
		recordedAt = next.LastViewedAt
		if len(data.History) > 0 && data.History[0] == next {
			return pinUpdated
		}
		data.History = putFirst(data.History, next, 100)
		return true
	}
	if async {
		request := librarySaveRequest{edit: edit, committed: func() {
			if !recordedAt.IsZero() {
				*visit = recordedAt
			}
		}}
		accepted := b.submitLibrarySave(request)
		if accepted && !suppressHistory {
			if newVisit || p.queuedHistoryVisit == nil {
				p.lastHistoryWrite = time.Time{}
			}
			p.historyVisitURL, p.queuedHistoryVisit = e.URL, visit
		}
		return accepted
	}
	b.changeLibrary(edit)
	if recording {
		if newVisit || p.historyVisitAt.IsZero() {
			p.historyVisitAt, p.lastHistoryWrite = recordedAt, time.Time{}
		}
		p.historyVisitURL = e.URL
	}
	if b.win != nil {
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
		b.win.Invalidate()
	}
	return true
}

func (b *browser) updatePinTitle(raw, title string) {
	if e, ok := makeEntry(raw, title); ok && b.storeWarning == "" && (b.data.pinTitleUpdate(e) >= 0 || b.pendingPinAdds[e.URL] > 0 && e.Title != e.URL) {
		b.mutateLibrary(func(data *library) bool { return data.fillPinTitle(e) }, nil)
	}
}

func (b *browser) updateOfficialPinTitle() {
	if b.loaded && b.officialTitleSource == b.source {
		b.updatePinTitle(b.source, b.title)
	}
}

func (b *browser) finishOfficialPage(raw string) {
	b.source, b.loaded = raw, nicourl.ParseNavigation(raw) != nil
	b.officialLoading = false
	b.footerChanged()
	b.updateOfficialPinTitle()
}

func (b *browser) pinCurrent() {
	e, ok := makeEntry(b.current(), b.currentTitle())
	if !ok {
		return
	}
	if b.storeWarning != "" {
		b.reportStatus(b.storeWarning)
		return
	}
	var added, renamed, duplicate bool
	layoutRevision := b.layoutRevision
	if b.mutateLibrary(func(data *library) bool {
		added, renamed = false, false
		duplicate = slices.ContainsFunc(data.Pins, func(item entry) bool { return item.URL == e.URL })
		if duplicate {
			renamed = data.fillPinTitle(e)
			return renamed
		}
		if len(data.Pins) >= 500 {
			return false
		}
		data.Pins = putFirst(data.Pins, e, 500)
		added = true
		return true
	}, func(_, saved bool) {
		if b.pendingPinAdds[e.URL] > 1 {
			b.pendingPinAdds[e.URL]--
		} else {
			delete(b.pendingPinAdds, e.URL)
		}
		if added && b.layoutRevision == layoutRevision {
			b.showLibrary = true
		}
		if !saved {
			return
		}
		switch {
		case renamed:
			b.reportStatus("登録済みの仮の名前を更新しました。")
		case duplicate:
			b.reportStatus("登録済みです。")
		case added:
			b.reportStatus(e.Kind + "を登録しました。")
		default:
			b.reportStatus("登録は500件までです。登録済みタブから不要な項目を削除してください。")
			b.history, b.showLibrary = false, true
		}
	}) && b.librarySaves != nil {
		if b.pendingPinAdds == nil {
			b.pendingPinAdds = make(map[string]int)
		}
		b.pendingPinAdds[e.URL]++
	}
}

func (b *browser) copyCurrent() {
	target := goNicoListURL(b.current())
	if target == "" {
		return
	}
	if err := mygo.Clipboard.Write(transfer.TextData(target)); err != nil {
		b.reportStatus("クリップボードにコピーできませんでした。")
	} else {
		message := "go-nico-list用のURLをコピーしました。"
		if notice := mylistCopyCondition(b.current()); notice != "" {
			message += " " + notice
		}
		b.reportStatus(message)
	}
}

type browseSurface struct {
	loginHelp, official bool
	target              string
	web                 *mygo.WebView
}

func (b *browser) updateBrowseSurface() {
	value := browseSurface{b.loginHelp, b.official, b.officialTarget, b.web}
	if b.surface == nil {
		b.surface = ui.NewSignal(value)
	} else {
		b.surface.Set(value)
	}
}

type sidebarLayoutState struct{ visible, expanded bool }
type sidebarFilterState struct {
	history     bool
	query, kind string
}

func (b *browser) updateSidebar() {
	layout := sidebarLayoutState{b.showLibrary, b.libraryExpanded}
	filter := sidebarFilterState{b.history, b.libraryQuery, b.libraryKind}
	if b.sidebarLayout == nil {
		b.sidebarLayout = ui.NewSignal(layout)
		b.sidebarFilter = ui.NewSignal(filter)
		return
	}
	b.sidebarLayout.Set(layout)
	b.sidebarFilter.Set(filter)
}

func (b *browser) draw() {
	c := ui.Current()
	b.updateBrowseSurface()
	b.updateSidebar()
	if b.settingsOpen == nil {
		b.settingsOpen = ui.NewSignal(b.showPlaybackSettings)
	}
	ui.Shortcut(0, ui.KeyF6, func() { b.focusRegionShortcut(false) })
	ui.Shortcut(ui.Shift, ui.KeyF6, func() { b.focusRegionShortcut(true) })

	ui.Themed(func() *ui.Theme { return b.themeCache.theme(c.Theme()) }).Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		b.toolbar()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if b.saveCloseNotice != "" {
			ui.Row().Style(s.Width(s.Fill), s.Padding(8, 12)).Children(func() {
				ui.Text(b.saveCloseNotice).Role(ui.RoleStatus)
			})
		}
		if b.closeHelpVisible == nil {
			b.closeHelpVisible = ui.NewSignal(!b.closeHelpAcknowledged)
		}
		ui.Show(b.closeHelpVisible, b.drawCloseHelp)
		ui.Show(b.settingsOpen, func() {
			// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
			height := func() float32 { return c.Size().Get().Height * 0.45 }
			// TODO(mygo 1.0): .MaxHeight(height * 0.45) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.ScrollView().Key("settings-panel").Style(s.Width(s.Fill), s.MaxHeight(height)).Children(func() { b.drawPlaybackSettings() })
		})
		ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
			ui.Show(func() bool { return b.sidebarLayout.Get().visible }, b.sidebar)
			ui.Show(func() bool { return !b.sidebarLayout.Get().expanded }, func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				ui.DynamicOn(b.surface.Get, func(view browseSurface) {
					if view.loginHelp {
						b.drawLoginHelp(view.official && view.target == login)
					} else if !view.official {
						b.drawNative()
					} else if view.web != nil {
						ui.WebView(view.web).Style(s.Grow(1), s.MinWidth(0))
					} else {
						ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
							ui.Text(b.status)
							if view.target == login {
								b.drawLoginHelp(true)
							}
						})
					}
				})
				if b.focusContent && (b.loginHelp || !b.official) {
					b.focusContent = false
					b.contentFocus.Focus()
				}
			})
		})
		ui.DynamicOn(b.footerRevision.Get, func(uint64) {
			for _, message := range b.statusAnnouncements {
				c.Announce(message)
			}
			clear(b.statusAnnouncements)
			b.statusAnnouncements = b.statusAnnouncements[:0]
			savingLibrary := b.librarySaves != nil && b.librarySaves.pending != 0
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if savingLibrary || b.undoRemoval != nil || b.ngReadWarning != "" || b.status != "" || b.storeWarning != "" || b.official && b.commentLanguageWarning {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Padding(5, 12), s.Gap(8), s.Background(s.Palette.Surface)).Children(func() {
					b.drawLibrarySaveStatus()
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					if b.undoRemoval != nil {
						ui.Button("元に戻す").Disabled(b.undoPending != nil).OnClick(b.undoLibraryRemoval)
					}
					if b.status != "" {
						ui.Text(b.status).Style(s.TextColor(s.Palette.TextMuted))
					}
					if b.official && b.commentLanguageWarning {
						ui.Text(commentLanguageWarning).Style(s.TextColor(s.Palette.TextMuted))
					}
					if b.ngReadWarning != "" {
						ui.Text(b.ngReadWarning).Style(s.TextColor(s.Palette.TextMuted))
					}
					if b.storeWarning != "" {
						ui.Text(b.storeWarning).Style(s.TextColor(s.Palette.TextMuted))
					}
				})
			}
		})

	})
}

func (b *browser) footerChanged() {
	if b.footerRevision != nil {
		b.footerRevision.Set(b.footerRevision.Peek() + 1)
	}
}

func (b *browser) reportStatus(message string) {
	b.status = message
	if message != "" {
		b.statusAnnouncements = append(b.statusAnnouncements, message)
	}
	b.footerChanged()
	if b.win != nil {
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
		b.win.Invalidate()
	}
}

func (b *browser) officialPage() *mygo.Page {
	if b.official && b.web != nil {
		return b.web.Page()
	}
	return nil
}

func (b *browser) toolbar() {
	if b.footerRevision == nil {
		b.footerRevision = ui.NewSignal(uint64(0))
	}
	if b.sidebarLayout == nil {
		b.updateSidebar()
	}
	if b.surface == nil {
		b.updateBrowseSurface()
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(8, 10), s.Background(s.Palette.Surface)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
			back := func() {
				page := b.officialPage()
				if !b.loginHelp && !b.official && b.index <= 0 {
					return
				}
				b.libraryExpanded = false
				b.loginHelp = false
				b.updateBrowseSurface()
				switch {
				case page != nil && page.CanGoBack():
					page.GoBack()
				case b.official:
					b.leaveOfficial()
				default:
					b.moveNative(-1)
				}
			}
			forward := func() {
				page := b.officialPage()
				if page != nil && !page.CanGoForward() || page == nil && (b.official || b.index+1 >= len(b.navigation)) {
					return
				}
				b.libraryExpanded = false
				b.loginHelp = false
				b.updateBrowseSurface()
				if page != nil {
					page.GoForward()
				} else {
					b.moveNative(1)
				}
			}
			reload := func() {
				if page := b.officialPage(); page != nil {
					b.beginOfficialLoading()
					page.Reload()
				} else if b.official {
					go mygo.RunOnMain(b.attachOfficial)
				} else {
					b.refreshNative()
				}
			}
			ui.Button("‹").Label("戻る").OnClick(back)
			ui.Button("›").Label("進む").OnClick(forward)
			ui.Button("更新").OnClick(reload)
			ui.Shortcut(ui.Alt, ui.KeyLeft, back)
			ui.Shortcut(ui.Alt, ui.KeyRight, forward)
			ui.Shortcut(0, ui.KeyF5, reload)
			ui.Button("ホーム").OnClick(func() {
				b.navigate(home)
			})
			b.syncSearchControls()
			ui.TextInput(b.searchText).
				OnChange(func() { b.searchInput.field = b.searchText.Peek() }).
				OnSubmit(func() { b.search(b.searchInput.byTag) }).
				Placeholder("キーワード・タグ・動画ID・URL").
				Label("キーワード、タグ、動画IDまたはURL").
				Style(s.Grow(1), s.MinWidth(0)).Ref(&b.searchFocus)
			ui.Shortcut(ui.Ctrl, ui.KeyL, func() { b.searchFocus.Focus() })
			ui.PrimaryButton("検索").Tooltip("キーワード検索").Checked(func() bool {
				mode := b.searchMode.Get()
				return mode.active && !mode.byTag
			}).OnClick(func() { b.search(false) })
			ui.Button("タグ検索").Checked(func() bool {
				mode := b.searchMode.Get()
				return mode.active && mode.byTag
			}).OnClick(func() { b.search(true) })

		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true), s.Align(s.Center)).Children(func() {
			ui.Show(func() bool { return b.surface.Get().official }, func() {
				ui.Button("独自UIに戻る").OnClick(b.leaveOfficial)
			})
			// TODO(mygo 1.0): this handler changes b.libraryExpanded, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button("登録・履歴").Checked(func() bool { return b.sidebarLayout.Get().visible }).OnClick(func() {
				b.toggleLibrary()
				if !b.showLibrary {
					b.libraryExpanded = false
				}
				b.updateSidebar()
			})
			ui.Button("結果へ移動").Disabled(func() bool { surface := b.surface.Get(); return surface.official && !surface.loginHelp }).Tooltip("本文へ移動（F6 で領域間を移動、Shift+F6 で逆順）").OnClick(func() {
				b.focusResults()
			})
			ui.Button("マイリスト").OnClick(func() {
				b.navigate(mylists)
			})
			if b.catalogRevision == nil {
				b.catalogRevision = ui.NewSignal(uint64(0))
			}
			if b.libraryListRevision == nil {
				b.libraryListRevision = ui.NewSignal(uint64(0))
			}
			current := func() string {
				b.surface.Get()
				b.catalogRevision.Get()
				b.footerRevision.Get()
				return b.current()
			}
			ui.Button(func() string {
				b.libraryListRevision.Get()
				pin, ok := makeEntry(current(), "")
				if ok && slices.ContainsFunc(b.data.Pins, func(item entry) bool { return item.URL == pin.URL }) {
					return "★ 登録済み"
				}
				return "☆ 登録"
			}).Tooltip("表示中のページを登録").Disabled(func() bool {
				_, canPin := makeEntry(current(), "")
				return !canPin
			}).OnClick(b.pinCurrent)
			ui.Button("go-nico-list用URLをコピー").Tooltip("go-nico-list用のURLをコピー").Disabled(func() bool {
				return goNicoListURL(current()) == ""
			}).OnClick(b.copyCurrent)
			ui.Button(func() string {
				_, label := ordinaryShareURL(current())
				return label
			}).Disabled(func() bool {
				target, _ := ordinaryShareURL(current())
				return target == ""
			}).OnClick(func() {
				target, _ := ordinaryShareURL(b.current())
				copyURL(target, b.reportStatus)
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if notice := mylistCopyCondition(b.current()); notice != "" {
				ui.Text(notice).Style(s.TextColor(s.Palette.TextMuted))
			}
			// TODO(mygo 1.0): this handler changes b.showPlaybackSettings, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button("設定").OnClick(func() {
				b.showPlaybackSettings = !b.showPlaybackSettings
				if !b.showPlaybackSettings {
					b.historySettingsChecked = time.Time{}
				}
				b.settingsOpen.Set(b.showPlaybackSettings)
			})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if b.loginToolbarRevision == nil {
				b.loginToolbarRevision = ui.NewSignal(uint64(0))
			}
			ui.Show(func() bool {
				b.loginToolbarRevision.Get()
				return b.loginState == loginAuthenticated
			}, func() {
				ui.Button("アカウント").OnClick(func() { b.navigate(accountSettings) })
			})
			ui.Button(func() string {
				b.loginToolbarRevision.Get()
				if b.loginRequired {
					return "ニコニコにログイン"
				}
				return "ログイン"
			}).OnClick(func() { b.navigate(login) })
			ui.Text(func() string {
				b.loginToolbarRevision.Get()
				if b.loginBusy {
					return loginChecking.label()
				}
				if b.loginCheckUncertain && !b.loginRequired {
					return loginUnknown.label()
				}
				return b.loginState.label()
			}).Role(ui.RoleStatus).Style(s.TextColor(s.Palette.TextMuted))
			ui.Button("再確認").Label("ログイン状態を再確認").Disabled(func() bool {
				b.loginToolbarRevision.Get()
				return b.loginBusy
			}).OnClick(b.checkLogin)
		})
	})
}

func (b *browser) sidebar() {
	c := ui.Current()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	width := c.Size().Get().Width
	sidebarWidth := float32(218)
	if width < 900 {
		sidebarWidth = 174
	}
	// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
	pane := ui.Column().Ref(&b.libraryRegion).Style(s.Background(s.Palette.Surface), s.Padding(10), s.Gap(8))
	pane.Style(s.Dynamic(func() s.Attr {
		if b.sidebarLayout.Get().expanded {
			return s.Of(s.Grow(1), s.MinWidth(0))
		}
		return s.Width(sidebarWidth)
	}))
	pane.Children(func() {
		ui.Text("登録・履歴").Style(s.FontWeight(s.Bold)).Focusable().Label("登録・履歴領域").Ref(&b.libraryFocus)
		ui.Row().Style(s.Gap(5)).Children(func() {
			// TODO(mygo 1.0): this handler changes b.history, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button("登録済み").Disabled(func() bool { return !b.sidebarFilter.Get().history }).OnClick(func() {
				b.history = false
				b.updateSidebar()
			})
			ui.Button("視聴履歴").Disabled(func() bool { return b.sidebarFilter.Get().history }).OnClick(func() {
				b.history = true
				b.updateSidebar()
			})
		})
		ui.Button(func() string {
			if b.sidebarLayout.Get().expanded {
				return "通常表示に戻る"
			}
			return "ライブラリを広く表示"
		}).OnClick(func() {
			b.libraryExpanded = !b.libraryExpanded
			b.updateSidebar()
		})
		query := ui.NewSignal(b.libraryQuery)
		ui.TextInput(query).OnChange(func() { b.libraryQuery = query.Peek(); b.updateSidebar() }).Placeholder("タイトル・URLを検索").Label("ライブラリ内を検索").Style(s.Width(s.Fill), s.MinWidth(0))
		kind := b.libraryKind
		if kind == "" {
			kind = "すべての種類"
		}
		// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep kind in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		kindSignal := ui.NewSignal(kind)
		ui.Select(kindSignal, libraryKinds).Label("保存した項目の種類").Style(s.Width(s.Fill)).OnChange(func() {
			b.libraryKind = kindSignal.Peek()
			b.updateSidebar()
		})
		ui.DynamicOn(func() struct {
			filter sidebarFilterState
			layout sidebarLayoutState
		} {
			return struct {
				filter sidebarFilterState
				layout sidebarLayoutState
			}{b.sidebarFilter.Get(), b.sidebarLayout.Get()}
		}, func(state struct {
			filter sidebarFilterState
			layout sidebarLayoutState
		}) {
			kind := state.filter.kind
			if kind == "" {
				kind = "すべての種類"
			}
			b.drawLibraryList(kind)
		})
	})
}

func (b *browser) drawLoginHelp(retry bool) {
	// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
	ui.Column().Ref(&b.contentRegion).Style(s.Grow(1), s.MinWidth(0), s.Padding(20), s.Gap(12)).Children(func() {
		ui.Text("公式ログインを開く前に").Style(s.FontSize(24), s.FontWeight(s.Bold)).Focusable().Ref(&b.contentFocus)
		ui.Text("Windowsでは Microsoft Edge WebView2 Runtime が必要です。ニコニコの公式ログインを同じアプリ内で開きます。")
		ui.Text("ニコニコのアカウントでログインしてください。外部事業者の認証先とアプリ外の別窓への移動には対応していません。")
		label := "公式ログインを開く"
		if retry {
			label = "ログイン画面を再試行"
		}
		// TODO(mygo 1.0): this handler changes b.loginHelp, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.PrimaryButton(label).OnClick(func() {
			b.loginHelp = false
			b.updateBrowseSurface()
			go mygo.RunOnMain(b.requestLoginWindow)
		})
		ui.Button("検索へ戻る").OnClick(func() {
			b.loginHelp = false
			b.updateBrowseSurface()
			b.navigate(home)
		})
		ui.Button("WebView2 Runtime の公式案内（外部ブラウザー）").OnClick(func() {
			if err := mygo.Shell.OpenExternal("https://developer.microsoft.com/microsoft-edge/webview2/"); err != nil {
				b.reportStatus("Runtimeの案内を開けませんでした。")
			}
		})
	})
}

func mylistCopyCondition(raw string) string {
	if _, kind := canonical(raw); kind == "マイリスト" && goNicoListURL(raw) != "" {
		return "非公開のリストは外部ツールでは取得できません。"
	}
	return ""
}
