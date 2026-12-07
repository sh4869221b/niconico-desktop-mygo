//go:build mygo_external_auth_demo && (!windows || mygo_nowebview)

package main

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func receiveDemoEvent[T any](t *testing.T, events <-chan T) T {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the demo")
		var zero T
		return zero
	}
}

func TestBrowserReturnThroughNativeButtons(t *testing.T) {
	const start = "既定のブラウザーで試験を開始"
	const cancel = "試験をキャンセル"
	opened := make(chan string, 1)
	post := make(chan func(), 4)
	demo := newAuthDemo(func(raw string) error { opened <- raw; return nil }, func(fn func()) { post <- fn }, 30*time.Second)
	t.Cleanup(demo.cancel)
	view := ui.NewTester(demo.draw, 640, 360)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	drive := func(text string) {
		t.Helper()
		receiveDemoEvent(t, post)()
		view.Frame()
		if !view.HasText(text) {
			t.Fatal(view.Texts())
		}
	}
	click(start)
	first := receiveDemoEvent(t, opened)
	if button, ok := view.AccessNamed(start); !ok || !button.Disabled {
		t.Fatal("a second request can be started while waiting")
	}
	click(cancel)
	drive("試験をキャンセルしました。")
	click(start)
	second := receiveDemoEvent(t, opened)
	if first == second {
		t.Fatal("retry reused the provider page")
	}
	demoBrowserReturn(t, second, "deny")
	drive("拒否：ブラウザーで試験が拒否されました。")
	click(start)
	demoBrowserReturn(t, receiveDemoEvent(t, opened), "approve")
	drive("成功：ブラウザーからダミー結果を受信しました。")
}

func demoBrowserReturn(t *testing.T, raw, decision string) {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{}, Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	page, err := client.Get(raw)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(page.Body)
	page.Body.Close()
	if err != nil || page.StatusCode != http.StatusOK || !strings.Contains(string(body), "成功を返す") {
		t.Fatalf("unexpected demo provider: %s, %v", page.Status, err)
	}
	u, _ := url.Parse(raw)
	req, err := http.NewRequest(http.MethodPost, raw, strings.NewReader("decision="+decision))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "http://"+u.Host)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err = io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK ||
		!strings.Contains(string(body), "MyGo の試験ウィンドウに戻ってください") {
		t.Fatalf("unexpected browser return: %s, %v", response.Status, err)
	}
}

func TestBrowserReturnTimeoutAndLaunchErrorThroughNativeButton(t *testing.T) {
	for _, test := range []struct {
		name   string
		err    error
		wait   time.Duration
		status string
	}{
		{"timeout", nil, 200 * time.Millisecond, "タイムアウト：試験をやり直せます。"},
		{"launch", errors.New("fixture failed"), 30 * time.Second, "既定のブラウザーを開けませんでした。"},
	} {
		t.Run(test.name, func(t *testing.T) {
			post := make(chan func(), 4)
			demo := newAuthDemo(func(string) error { return test.err }, func(fn func()) { post <- fn }, test.wait)
			t.Cleanup(demo.cancel)
			view := ui.NewTester(demo.draw, 640, 360)
			if err := view.Click("既定のブラウザーで試験を開始"); err != nil {
				t.Fatal(err)
			}
			for !view.HasText(test.status) {
				receiveDemoEvent(t, post)()
				view.Frame()
			}
			if button, ok := view.AccessNamed("既定のブラウザーで試験を開始"); !ok || button.Disabled {
				t.Fatal("retry still disabled")
			}
		})
	}
}
