package main

import (
	"encoding/json"
	"errors"

	"github.com/sh4869221b/niconico-desktop-mygo/internal/settingsfile"
)

func loadSidebarVisibility(path string) (bool, error) {
	var value struct {
		ShowLibrary *bool `json:"showLibrary"`
	}
	err := settingsfile.ReadJSON(path, &value)
	if errors.Is(err, settingsfile.ErrMissing) {
		return true, nil
	}
	if err != nil {
		return true, err
	}
	if value.ShowLibrary == nil {
		return true, errors.New("invalid sidebar setting")
	}
	return *value.ShowLibrary, nil
}

func (b *browser) toggleLibrary() {
	b.layoutRevision++
	b.showLibrary = !b.showLibrary
	if b.layoutLoadErr != nil {
		b.reportStatus("配置設定を読み込めなかったため上書きしません。この起動中だけ変更します。")
		return
	}
	data, _ := json.Marshal(struct {
		ShowLibrary bool `json:"showLibrary"`
	}{b.showLibrary})
	if b.layoutPath == "" || settingsfile.Write(b.layoutPath, data) != nil {
		b.reportStatus("登録欄の表示状態を保存できませんでした。")
	}
}
