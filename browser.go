package main

import (
	"context"
	"time"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/delivery"
	"github.com/sh4869221b/niconico-mygo-shared/mygo"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/transfer"
	"github.com/sh4869221b/niconico-mygo-shared/mygo/ui"
)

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
			if canPin && b.data.hasPin(pin.URL) {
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
