//go:build mygo_external_auth_demo && (!windows || mygo_nowebview)

package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestNativeDemoUsesMaskedInputAndPublishesOnlyResult(t *testing.T) {
	demo := newAuthDemo(func(string) error {
		t.Fatal("native form attempted to open a browser")
		return nil
	}, func(func()) {}, 30*time.Second)
	var dialog *ui.Tester
	var form *demoSignIn
	demo.openNative = func() {
		form = newDemoSignIn(demo.beginNativeSignIn())
	}
	main := ui.NewTester(demo.draw, 660, 440)
	click := func(view *ui.Tester, name string) {
		t.Helper()
		if err := view.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	click(main, "模擬ログインウィンドウを開く")
	dialog = ui.NewTester(form.draw, 540, 450)
	click(dialog, "メールアドレス")
	dialog.Type("example@example.invalid")
	click(dialog, "パスワード")
	dialog.Type("fixture-bad-password")
	if field, ok := dialog.AccessNamed("パスワード"); !ok || !field.Password || field.Value == "fixture-bad-password" {
		t.Fatalf("password was not masked: %+v", field)
	}
	dialog.Key(0, ui.KeyEnter)
	if !dialog.HasText("試験用の値と一致しません。") || form.email.Peek() != "" || form.password.Peek() != "" {
		t.Fatal("wrong credentials were left in the view or accepted")
	}
	if main.HasText("模擬ログイン成功") {
		t.Fatal("failure reached the parent as success")
	}
	click(dialog, "試験用の値を入力")
	click(dialog, "模擬ログイン")
	main.Frame()
	if !main.HasText("模擬ログイン成功（試験用）") || form.email.Peek() != "" || form.password.Peek() != "" {
		t.Fatal("success or clearing was not reflected")
	}
	click(main, "模擬ログインウィンドウを開く")
	dialog = ui.NewTester(form.draw, 540, 450)
	click(dialog, "試験用の値を入力")
	click(dialog, "キャンセル")
	main.Frame()
	if !main.HasText("模擬ログインをキャンセルしました。") || form.email.Peek() != "" || form.password.Peek() != "" {
		t.Fatal("cancel did not clear the local form and update the parent")
	}
}
