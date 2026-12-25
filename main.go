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

	"github.com/sh4869221b/niconico-desktop-mygo/internal/delivery"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/nicourl"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/settingsfile"
	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/transfer"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

const appName = "Niconico Desktop MyGo"

// Set by the release workflow. It does not change the WebView2 profile name.
var version = "dev"

type browser struct {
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
	historySettingsChecked                            time.Time
	historySettingPending                             bool
	historyErasePending                               []entry

	storageOpen, storageBusy, playbackBlocked bool
	storageFiles                              []profileFile
	storageNotice, ngReadWarning              string

	layoutPath                   string
	layoutLoadErr                error
	layoutRevision               uint64
	focusSearch                  bool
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
	settingsWindow               *mygo.Window
	settingsButton               ui.Handle
	settingsTheme                appThemeCache
	playbackPath, playbackNotice string
	commentNG                    commentNG
	settingsNG                   nativePlayer
	commentNGSaves               *commentNGSaver
	nativeVolume                 float64
	statusAnnouncements          []string
	announcedResult              string
	announcedResultEpoch         uint64
	nativeDisplay                nativeDisplayPreferences
	nativeDisplayNotice          string
	danmakuFontSize              danmakuFontSize
	danmakuFontNotice            string
	nativeMuted                  bool
	nativeAudioNotice            string
	nativeAudioSaves             *nativeAudioSaver
	nativeQuality                delivery.Quality
	nativeQualityNotice          string
	nativeQualitySaves           *nativeQualitySaver

	searchFocus, libraryFocus, contentFocus ui.Handle
	libraryRegion, contentRegion            ui.Handle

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
	b.thumbnails = newThumbnails(func() {
		if !b.closed {
			b.win.Invalidate()
		}
	})
	b.win.OnClosed(func() {
		b.closed = true
		if w := b.settingsWindow; w != nil {
			w.Close()
		}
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
		b.win.Invalidate()
		return
	}
	if b.closed || !b.official {
		view.Destroy()
		return
	}
	b.web = view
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

func (b *browser) draw(c *ui.Context) {
	c.SetTheme(b.themeCache.theme(c.Theme()))
	b.focusRegionShortcut(c)
	t := c.Theme()
	ui.Column(c).Fill().Background(t.Background).Children(func() {
		b.toolbar(c)
		if b.saveCloseNotice != "" {
			ui.Row(c).FillWidth().Padding(8, 12).Children(func() {
				ui.Text(c, b.saveCloseNotice).Wrap().Role(ui.RoleStatus)
			})
		}
		if !b.closeHelpAcknowledged {
			b.drawCloseHelp(c)
		}
		ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			if b.showLibrary {
				b.sidebar(c)
				if b.libraryExpanded {
					return
				}
			}
			if b.loginHelp {
				b.drawLoginHelp(c, b.official && b.officialTarget == login)
			} else if !b.official {
				b.drawNative(c)
			} else if b.web != nil {
				ui.WebView(c, b.web).Grow(1).MinWidth(0)
			} else {
				ui.Column(c).Grow(1).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Text(c, b.status).Wrap()
					if b.officialTarget == login {
						b.drawLoginHelp(c, true)
					}
				})
			}
			if b.focusContent && (b.loginHelp || !b.official) {
				b.focusContent = false
				b.contentFocus.Focus(c)
			}
		})
		savingLibrary := b.librarySaves != nil && b.librarySaves.pending != 0
		if savingLibrary || b.undoRemoval != nil || b.ngReadWarning != "" || b.status != "" || b.storeWarning != "" || b.official && b.commentLanguageWarning {
			ui.Row(c).FillWidth().Wrap().Padding(5, 12).Gap(8).Background(t.Surface).Children(func() {
				b.drawLibrarySaveStatus(c)
				if b.undoRemoval != nil && ui.Button(c, "元に戻す").Disabled(b.undoPending != nil).Clicked() {
					b.undoLibraryRemoval()
				}
				if b.status != "" {
					ui.Text(c, b.status).TextColor(t.TextMuted).Wrap()
				}
				if b.official && b.commentLanguageWarning {
					ui.Text(c, commentLanguageWarning).TextColor(t.TextMuted).Wrap()
				}
				if b.ngReadWarning != "" {
					ui.Text(c, b.ngReadWarning).TextColor(t.TextMuted).Wrap()
				}
				if b.storeWarning != "" {
					ui.Text(c, b.storeWarning).TextColor(t.TextMuted).Wrap()
				}
			})
		}
	})
	for _, message := range b.statusAnnouncements {
		c.Announce(message)
	}
	clear(b.statusAnnouncements)
	b.statusAnnouncements = b.statusAnnouncements[:0]
}

func (b *browser) reportStatus(message string) {
	b.status = message
	if message != "" {
		b.statusAnnouncements = append(b.statusAnnouncements, message)
	}
	if b.win != nil {
		b.win.Invalidate()
	}
}

func (b *browser) toolbar(c *ui.Context) {
	var p *mygo.Page
	if b.official && b.web != nil {
		p = b.web.Page()
	}
	t := c.Theme()
	ui.Column(c).FillWidth().Gap(6).Padding(8, 10).Background(t.Surface).Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			back := b.loginHelp || b.official || b.index > 0
			forward := p != nil && p.CanGoForward() || !b.official && b.index+1 < len(b.navigation)
			if iconButton(c, ui.Button(c, ""), backIcon, "戻る", "戻る（Alt + ←）").Disabled(!back).Clicked() || back && c.Shortcut(ui.Alt, ui.KeyLeft) {
				b.libraryExpanded = false
				b.loginHelp = false
				if p != nil && p.CanGoBack() {
					p.GoBack()
				} else if b.official {
					b.leaveOfficial()
				} else {
					b.moveNative(-1)
				}
			}
			if iconButton(c, ui.Button(c, ""), forwardIcon, "進む", "進む（Alt + →）").Disabled(!forward).Clicked() || forward && c.Shortcut(ui.Alt, ui.KeyRight) {
				b.libraryExpanded = false
				b.loginHelp = false
				if p != nil {
					p.GoForward()
				} else {
					b.moveNative(1)
				}
			}
			if iconButton(c, ui.Button(c, ""), refreshIcon, "更新", "更新（F5）").Clicked() || c.Shortcut(0, ui.KeyF5) {
				if p != nil {
					b.beginOfficialLoading()
					p.Reload()
				} else if b.official {
					go mygo.RunOnMain(b.attachOfficial)
				} else {
					b.refreshNative()
				}
			}
			if iconButton(c, ui.Button(c, ""), homeIcon, "ホーム", "ホーム").Clicked() {
				b.navigate(home)
			}
			input := ui.TextInput(c, &b.searchInput.field).Bind(&b.searchFocus).Label("キーワード、タグ、動画IDまたはURL").Placeholder("キーワード・タグ・動画ID・URL").Grow(1).MinWidth(0)
			if b.focusSearch || c.Shortcut(ui.Ctrl, ui.KeyL) {
				b.focusSearch = false
				input.Focus()
			}
			searching := b.searchInput.active && !b.searchInput.byTag
			icon := searchIcon
			if searching {
				icon = activeSearchIcon
			}
			keyword := iconButton(c, ui.PrimaryButton(c, "").Checked(searching), icon, "検索", "キーワード検索")
			tag := ui.Button(c, "タグ検索").Checked(b.searchInput.active && b.searchInput.byTag)
			switch {
			case keyword.Clicked():
				b.search(false)
			case tag.Clicked():
				b.search(true)
			case input.Submitted():
				b.search(b.searchInput.byTag)
			}
		})
		ui.Row(c).FillWidth().Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
			if b.official && ui.Button(c, "独自UIに戻る").Clicked() {
				b.leaveOfficial()
			}
			if ui.Button(c, "登録・履歴").Checked(b.showLibrary).Clicked() {
				b.toggleLibrary()
				if !b.showLibrary {
					b.libraryExpanded = false
				}
			}
			if ui.Button(c, "結果へ移動").Disabled(b.official && !b.loginHelp).Tooltip("本文へ移動（F6 で領域間を移動、Shift+F6 で逆順）").Clicked() {
				b.focusResults(c)
			}
			if ui.Button(c, "マイリスト").Clicked() {
				b.navigate(mylists)
			}
			pin, canPin := makeEntry(b.current(), "")
			pinLabel := "☆ 登録"
			if canPin && slices.ContainsFunc(b.data.Pins, func(item entry) bool { return item.URL == pin.URL }) {
				pinLabel = "★ 登録済み"
			}
			if ui.Button(c, pinLabel).Tooltip("表示中のページを登録").Disabled(!canPin).Clicked() {
				b.pinCurrent()
			}
			if ui.Button(c, "go-nico-list用URLをコピー").Tooltip("go-nico-list用のURLをコピー").Disabled(goNicoListURL(b.current()) == "").Clicked() {
				b.copyCurrent()
			}
			target, label := ordinaryShareURL(b.current())
			if ui.Button(c, label).Disabled(target == "").Clicked() {
				copyURL(c, target, b.reportStatus)
			}
			if notice := mylistCopyCondition(b.current()); notice != "" {
				ui.Text(c, notice).Wrap().TextColor(t.TextMuted)
			}
			hint := "設定を開く"
			if b.settingsWindow != nil {
				hint = "設定を前面に表示"
			}
			if iconButton(c, ui.Button(c, "").Bind(&b.settingsButton), settingsIcon, "設定", hint).Clicked() && b.win != nil {
				go mygo.RunOnMain(b.openSettingsWindow)
			}
			if b.loginState == loginAuthenticated && ui.Button(c, "アカウント").Clicked() {
				b.navigate(accountSettings)
			}
			loginLabel := "ログイン"
			if b.loginRequired {
				loginLabel = "ニコニコにログイン"
			}
			if ui.Button(c, loginLabel).Clicked() {
				b.navigate(login)
			}
			status := b.loginState
			if b.loginBusy {
				status = loginChecking
			} else if b.loginCheckUncertain && !b.loginRequired {
				status = loginUnknown
			}
			ui.Text(c, status.label()).Role(ui.RoleStatus).TextColor(t.TextMuted)
			if ui.Button(c, "再確認").Label("ログイン状態を再確認").Disabled(b.loginBusy).Clicked() {
				b.checkLogin()
			}
		})
	})
}

func (b *browser) sidebar(c *ui.Context) {
	width, _ := c.Size()
	sidebarWidth := float32(218)
	if width < 900 {
		sidebarWidth = 174
	}
	pane := ui.Column(c).Bind(&b.libraryRegion).Background(c.Theme().Surface).Padding(10).Gap(8)
	if b.libraryExpanded {
		pane.Grow(1).MinWidth(0)
	} else {
		pane.Width(sidebarWidth)
	}
	pane.Children(func() {
		ui.Text(c, "登録・履歴").Bold().Focusable().Label("登録・履歴領域").Bind(&b.libraryFocus)
		ui.Row(c).Gap(5).Children(func() {
			if ui.Button(c, "登録済み").Disabled(!b.history).Clicked() {
				b.history = false
			}
			if ui.Button(c, "視聴履歴").Disabled(b.history).Clicked() {
				b.history = true
			}
		})
		label := "ライブラリを広く表示"
		if b.libraryExpanded {
			label = "通常表示に戻る"
		}
		if ui.Button(c, label).Clicked() {
			b.libraryExpanded = !b.libraryExpanded
		}
		ui.TextInput(c, &b.libraryQuery).Label("ライブラリ内を検索").Placeholder("タイトル・URLを検索").FillWidth().MinWidth(0)
		kind := b.libraryKind
		if kind == "" {
			kind = "すべての種類"
		}
		if ui.Select(c, &kind, libraryKinds).Label("保存した項目の種類").FillWidth().Changed() {
			b.libraryKind = kind
		}
		b.drawLibraryList(c, kind)
	})
}

func (b *browser) drawLoginHelp(c *ui.Context, retry bool) {
	ui.Column(c).Bind(&b.contentRegion).Grow(1).MinWidth(0).Padding(20).Gap(12).Children(func() {
		ui.Text(c, "公式ログインを開く前に").FontSize(24).Bold().Focusable().Bind(&b.contentFocus)
		ui.Text(c, "Windowsでは Microsoft Edge WebView2 Runtime が必要です。ニコニコの公式ログインを同じアプリ内で開きます。").Wrap()
		ui.Text(c, "ニコニコのアカウントでログインしてください。外部事業者の認証先とアプリ外の別窓への移動には対応していません。").Wrap()
		label := "公式ログインを開く"
		if retry {
			label = "ログイン画面を再試行"
		}
		if ui.PrimaryButton(c, label).Clicked() {
			b.loginHelp = false
			go mygo.RunOnMain(b.requestLoginWindow)
		}
		if ui.Button(c, "検索へ戻る").Clicked() {
			b.loginHelp = false
			b.navigate(home)
		}
		if ui.Button(c, "WebView2 Runtime の公式案内（外部ブラウザー）").Clicked() {
			if err := mygo.Shell.OpenExternal("https://developer.microsoft.com/microsoft-edge/webview2/"); err != nil {
				b.reportStatus("Runtimeの案内を開けませんでした。")
			}
		}
	})
}

func mylistCopyCondition(raw string) string {
	if _, kind := canonical(raw); kind == "マイリスト" && goNicoListURL(raw) != "" {
		return "非公開のリストは外部ツールでは取得できません。"
	}
	return ""
}
