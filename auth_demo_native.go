//go:build mygo_external_auth_demo && (!windows || mygo_nowebview)

package main

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	demoEmail       = "demo@example.invalid"
	demoPassword    = "mygo-demo-only"
	demoDialogTitle = "MyGo 模擬認証"
)

type demoSignIn struct {
	email, password *ui.Signal[string]
	notice          *ui.Signal[string]
	finish          func(bool)
}

func newDemoSignIn(finish func(bool)) *demoSignIn {
	return &demoSignIn{ui.NewSignal(""), ui.NewSignal(""), ui.NewSignal(""), finish}
}

func (d *demoSignIn) draw() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Gap(10), s.Background(s.Palette.Background)).Children(func() {
		ui.Text("模擬認証").Style(s.FontSize(24), s.FontWeight(s.Bold))
		ui.Text("本物のメールアドレスやパスワードは入力しないでください。").Style(s.FontWeight(s.Bold))
		ui.Text("試験用アドレス " + demoEmail)
		ui.Text("試験用パスワード " + demoPassword)
		ui.TextInput(d.email).Placeholder("試験用アドレス").Label("メールアドレス").AutoFocus()
		ui.TextInput(d.password).Password(true).OnSubmit(d.submit).Label("パスワード")
		ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
			ui.PrimaryButton("模擬ログイン").OnClick(d.submit)
			ui.Button("試験用の値を入力").OnClick(func() {
				ui.Batch(func() {
					d.email.Set(demoEmail)
					d.password.Set(demoPassword)
					d.notice.Set("")
				})
			})
			ui.Button("キャンセル").OnClick(func() {
				d.clear()
				d.finish(false)
			})
		})
		ui.Show(func() bool { return d.notice.Get() != "" }, func() {
			ui.Text(d.notice).Role(ui.RoleStatus)
		})
	})
}

func (d *demoSignIn) clear() {
	ui.Batch(func() {
		d.email.Set("")
		d.password.Set("")
	})
}

func (d *demoSignIn) submit() {
	matches := d.email.Peek() == demoEmail && d.password.Peek() == demoPassword
	d.clear()
	if !matches {
		d.notice.Set("試験用の値と一致しません。入力内容を消去しました。")
		return
	}
	d.finish(true)
}

// The dialog shares only a boolean outcome with its parent. It has no
// provider, browser, session or filesystem access.
func (d *authDemo) openNativeSignIn(parent *mygo.Window) {
	publish := d.beginNativeSignIn()
	var dialog *mygo.Window
	form := newDemoSignIn(func(success bool) {
		if success {
			publish(true)
		}
		dialog.Close()
	})
	dialog = mygo.NewWindow(mygo.WindowOptions{
		Title: demoDialogTitle, Width: 540, Height: 450,
		Parent: parent, Modal: true, Content: ui.View(form.draw),
	})
	dialog.OnClosed(func() {
		form.clear()
		publish(false)
	})
}

func (d *authDemo) beginNativeSignIn() func(bool) {
	completed := false
	d.nativeStatus.Set("模擬ログインウィンドウを開いています。")
	return func(success bool) {
		if completed {
			return
		}
		completed = true
		if success {
			d.nativeStatus.Set("模擬ログイン成功（試験用）")
		} else {
			d.nativeStatus.Set("模擬ログインをキャンセルしました。")
		}
	}
}
