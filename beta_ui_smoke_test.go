package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestRetainedBrowseSmoke(t *testing.T) {
	app := &browser{index: 0, closed: true, closeHelpAcknowledged: true, navigation: []screenRoute{routeFor(home)}}
	view := ui.NewTester(app.draw, 1260, 850)
	if !view.HasText("ニコニコ動画") {
		t.Fatal("native home did not mount")
	}
	if err := view.Click("例：初音ミクを検索欄に入れる"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("検索"); err != nil {
		t.Fatal(err)
	}
	if app.navigation[app.index].key != "初音ミク" {
		t.Fatalf("search did not submit the edited query: %+v", app.navigation[app.index])
	}
	app.presentNativeResult(catalogPage{title: "初音ミク", items: []card{{title: "合成テストの動画", link: home + "watch/sm9"}}}, nil)
	view.Frame()
	if err := view.Click("合成テストの動画"); err != nil {
		t.Fatal(err)
	}
	if app.navigation[app.index].key != "sm9" {
		t.Fatal("search result did not open native detail")
	}
}
