//go:build mygo_external_auth_demo && (!windows || mygo_nowebview)

package main

import (
	"fmt"
	"os"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/authdemo"
)

const authDemoTitle = "Niconico Desktop MyGo - Authentication Demo"

func main() {
	mygo.App.SetName(authDemoTitle)
	if err := runAuthDemo(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runAuthDemo() error {
	scratch, err := os.MkdirTemp("", "mygo-auth-demo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	for _, path := range []mygo.PathName{mygo.PathUserData, mygo.PathCache, mygo.PathLogs} {
		mygo.App.SetPath(path, scratch)
	}
	mygo.App.WhenReady(func() {
		demo := newAuthDemo(mygo.Shell.OpenExternal, mygo.RunOnMain, 30*time.Second)
		var window *mygo.Window
		demo.openNative = func() { demo.openNativeSignIn(window) }
		window = mygo.NewWindow(mygo.WindowOptions{
			Title: authDemoTitle, Width: 660, Height: 440, Content: ui.View(demo.draw),
		})
		_ = window.SetIcon(appIconPNG)
		window.OnClosed(func() {
			if attempt := demo.current; attempt != nil {
				demo.current = nil
				attempt.Cancel()
			}
		})
		mygo.App.OnWindowAllClosed(mygo.App.Quit)
	})
	return mygo.App.Run()
}

type authDemo struct {
	openNative   func()
	nativeStatus *ui.Signal[string]
	open         func(string) error
	dispatch     func(func())
	timeout      time.Duration
	current      *authdemo.Attempt
	waiting      *ui.Signal[bool]
	status       *ui.Signal[string]
}

func newAuthDemo(open func(string) error, dispatch func(func()), timeout time.Duration) *authDemo {
	return &authDemo{
		open: open, dispatch: dispatch, timeout: timeout,
		nativeStatus: ui.NewSignal("模擬ログインを開始できます。"),
		waiting:      ui.NewSignal(false), status: ui.NewSignal("試験を開始できます。"),
	}
}

func (d *authDemo) draw() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Gap(14), s.Background(s.Palette.Background)).Children(func() {
		ui.Text("ログイン試験").Style(s.FontSize(24), s.FontWeight(s.Bold))
		ui.Text("本物の情報は入力しないでください。試験結果はこのアプリ内にだけ表示します。")
		ui.PrimaryButton("模擬ログインウィンドウを開く").OnClick(func() {
			if d.openNative != nil {
				d.openNative()
			}
		})
		ui.Text(d.nativeStatus).Role(ui.RoleStatus)
		ui.Text("既定ブラウザーへの切り替え試験").Style(s.FontWeight(s.Bold))
		ui.Text("既定のブラウザーからダミー結果を受け取り、この画面に表示します。")
		ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
			ui.Button("既定のブラウザーで試験を開始").Disabled(d.waiting).OnClick(d.start)
			ui.Button("試験をキャンセル").Disabled(func() bool { return !d.waiting.Get() }).OnClick(d.cancel)
		})
		ui.Text(d.status).Role(ui.RoleStatus)
	})
}

func (d *authDemo) start() {
	if d.current != nil {
		return
	}
	attempt, err := authdemo.Start(d.timeout)
	if err != nil {
		d.status.Set("試験用の受信口を開けませんでした。")
		return
	}
	d.current = attempt
	d.waiting.Set(true)
	d.status.Set(fmt.Sprintf("ブラウザーで操作してください。%d秒以内に結果を受け取ります。", int(d.timeout.Seconds())))
	go func() {
		if d.open(attempt.URL) != nil {
			d.dispatch(func() {
				if d.current == attempt && d.stopAttempt() {
					d.status.Set("既定のブラウザーを開けませんでした。")
				}
			})
		}
	}()
	go func() {
		result := <-attempt.Done
		d.dispatch(func() {
			if d.current != attempt {
				return
			}
			d.current = nil
			d.waiting.Set(false)
			switch result {
			case authdemo.Success:
				d.status.Set("成功：ブラウザーからダミー結果を受信しました。")
			case authdemo.Denied:
				d.status.Set("拒否：ブラウザーで試験が拒否されました。")
			case authdemo.TimedOut:
				d.status.Set("タイムアウト：試験をやり直せます。")
			default:
				d.status.Set("試験を完了できませんでした。")
			}
		})
	}()
}

func (d *authDemo) stopAttempt() bool {
	if d.current == nil || !d.current.Cancel() {
		return false
	}
	d.current = nil
	d.waiting.Set(false)
	return true
}

func (d *authDemo) cancel() {
	if d.stopAttempt() {
		d.status.Set("試験をキャンセルしました。")
	}
}
