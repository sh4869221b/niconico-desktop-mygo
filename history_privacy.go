package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sh4869221b/niconico-desktop-mygo/internal/settingsfile"
)

func loadHistoryRecording(path string) (bool, error) {
	var value struct {
		RecordHistory *bool `json:"recordHistory"`
	}
	err := settingsfile.ReadJSON(path, &value)
	if errors.Is(err, settingsfile.ErrMissing) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	if value.RecordHistory == nil {
		return true, errors.New("invalid history preference")
	}
	return !*value.RecordHistory, nil
}

type historyRecordingControl struct {
	checked, disabled, unreadable bool
}

func (b *browser) publishHistoryRecording() {
	if b.historyRecordingSignal != nil {
		b.historyRecordingSignal.Set(historyRecordingControl{!b.historyDisabled, b.historySettingsErr != nil || b.historySettingPending, b.historySettingsErr != nil})
	}
}

func (b *browser) refreshHistoryRecording() {
	if b.historySettingsPath != "" {
		b.historyDisabled, b.historySettingsErr = loadHistoryRecording(b.historySettingsPath)
		b.publishHistoryRecording()
	}
}

func (b *browser) canRecordHistory() bool {
	// Use the same shared value for the setting and for the write decision.
	// The library transaction holds the lock used to change the preference.
	b.refreshHistoryRecording()
	return b.historySettingsErr == nil && !b.historyDisabled
}

func canRecordAt(path string) bool {
	if path == "" {
		return true
	}
	disabled, err := loadHistoryRecording(path)
	return err == nil && !disabled
}

func (b *browser) setHistoryRecording(record bool) {
	defer b.publishHistoryRecording()
	data, _ := json.Marshal(struct {
		RecordHistory bool `json:"recordHistory"`
	}{record})
	libraryPath, preferencePath := b.libraryPath, b.historySettingsPath
	save := func() error {
		return settingsfile.WithLock(libraryPath, func() error {
			if _, err := loadHistoryRecording(preferencePath); err != nil {
				return err
			}
			return settingsfile.Write(preferencePath, data)
		})
	}
	done := func(_, _ bool) {
		b.historySettingPending = false
		b.historyDisabled = !record
		b.publishHistoryRecording()
		b.historyNotice = "記録設定を保存しました。保存済みの履歴は消去していません。"
	}
	if b.librarySaves != nil {
		if b.submitLibrarySave(librarySaveRequest{settings: save, complete: done}) {
			b.historySettingPending = true
			b.historyNotice = "記録設定の保存を待っています…"
		}
		return
	}
	if err := save(); err != nil {
		b.refreshHistoryRecording()
		b.historyNotice = "履歴設定を保存できませんでした。"
		return
	}
	done(false, true)
}
func historyInPeriod(items []entry, period string, now time.Time) []entry {
	days := map[string]time.Duration{"過去24時間": 24 * time.Hour, "過去7日間": 7 * 24 * time.Hour, "過去30日間": 30 * 24 * time.Hour}
	out := []entry{}
	span, known := days[period]
	for _, e := range items {
		if period == "すべて" || known && !e.LastViewedAt.IsZero() && !e.LastViewedAt.Before(now.Add(-span)) && !e.LastViewedAt.After(now) {
			out = append(out, e)
		}
	}
	return out
}
func (b *browser) eraseSelectedHistory() {
	if b.storeWarning != "" {
		b.historyNotice = b.storeWarning
		return
	}
	selected := make(map[string]time.Time, len(b.historyErasePending))
	for _, item := range b.historyErasePending {
		selected[item.URL] = item.LastViewedAt
	}
	player := b.player
	var visit *time.Time
	if player != nil {
		visit = player.queuedHistoryVisit
	}
	var removed []string
	if b.mutateLibrary(func(data *library) bool {
		removed = removed[:0]
		data.History = slices.DeleteFunc(data.History, func(e entry) bool {
			viewedAt, ok := selected[e.URL]
			if !ok || !e.LastViewedAt.Equal(viewedAt) {
				return false
			}
			removed = append(removed, e.URL)
			return true
		})
		return len(removed) != 0
	}, func(changed, saved bool) {
		if changed {
			if player != nil && player == b.player && player.queuedHistoryVisit == visit {
				if player.historySuppressed == nil {
					player.historySuppressed = make(map[string]bool)
				}
				for _, raw := range removed {
					player.historySuppressed[raw] = true
				}
			}
			if b.undoRemoval != nil && b.undoRemoval.history {
				b.undoRemoval = nil
			}
		}
		if saved {
			b.historyNotice = fmt.Sprintf("視聴履歴を %d 件消去しました。登録済み項目は保持しています。", len(removed))
		} else {
			b.historyNotice = b.status
		}
	}) {
		b.historyErasePending = nil
		if b.librarySaves != nil {
			b.historyNotice = "履歴の消去を待っています…"
		}
	}
}
func (b *browser) drawHistorySettings() {
	c := ui.Current()
	if b.historySettingsPath != "" {
		now := c.Now()
		next := b.historySettingsChecked.Add(time.Second)
		if !now.Before(next) {
			if b.librarySaves == nil || b.librarySaves.pending == 0 {
				b.refreshHistoryRecording()
			}
			b.historySettingsChecked = now
			next = now.Add(time.Second)
		}
		// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
		var poll func()
		var cancel func()
		poll = func() {
			if b.librarySaves == nil || b.librarySaves.pending == 0 {
				b.refreshHistoryRecording()
			}
			b.historySettingsChecked = c.Now()
			cancel = c.After(time.Second, poll)
		}
		cancel = c.After(next.Sub(now), poll)
		ui.OnCleanup(func() { cancel() })
	}
	if b.footerRevision == nil {
		b.footerRevision = ui.NewSignal(uint64(0))
	}
	ui.Text("視聴履歴").Style(s.FontWeight(s.Bold))
	if b.historyRecordingSignal == nil {
		b.historyRecordingSignal = ui.NewSignal(historyRecordingControl{})
	}
	b.publishHistoryRecording()
	recordSignal := ui.NewSignal(!b.historyDisabled)
	ui.Watch(b.historyRecordingSignal.Get, func(state, _ historyRecordingControl) {
		recordSignal.Set(state.checked)
	})
	ui.Checkbox(recordSignal, "今後の履歴を記録").Disabled(func() bool {
		return b.historyRecordingSignal.Get().disabled
	}).OnChange(func() {
		b.setHistoryRecording(recordSignal.Peek())
		recordSignal.Set(!b.historyDisabled)
	})
	ui.Show(func() bool { return b.historyRecordingSignal.Get().unreadable }, func() {
		ui.Text("履歴設定を読み込めません。今後の記録を停止し、元ファイルを保護しています。")
	})
	period := b.historyPeriod
	if period == "" {
		period = "過去24時間"
	}
	periodSignal := ui.NewSignal(period)
	selectionRevision := ui.NewSignal(uint64(0))
	selectionChanged := func() { selectionRevision.Set(selectionRevision.Peek() + 1) }
	ui.Select(periodSignal, []string{"過去24時間", "過去7日間", "過去30日間", "すべて"}).Label("履歴を消去する期間").Style(s.Width(180)).OnChange(func() {
		b.historyPeriod = periodSignal.Peek()
		b.historyErasePending = nil
		selectionChanged()
	})
	if b.libraryListRevision == nil {
		b.libraryListRevision = ui.NewSignal(uint64(0))
	}
	ui.Dynamic(func() {
		currentPeriod := periodSignal.Get()
		b.libraryListRevision.Get()
		b.footerRevision.Get()
		selected := historyInPeriod(b.data.History, currentPeriod, time.Now())
		ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
			ui.Textf("消去対象: %d 件", len(selected))
			ui.Button("選んだ期間の履歴を消去").Disabled(len(selected) == 0 || b.storeWarning != "").OnClick(func() {
				b.historyErasePending = historyInPeriod(b.data.History, periodSignal.Peek(), time.Now())
				selectionChanged()
			})
		})
	})
	ui.Text("記録の停止と保存済み履歴の消去は別操作です。日時不明の既存履歴は「すべて」でのみ消去します。")
	ui.Dynamic(func() {
		selectionRevision.Get()
		if len(b.historyErasePending) > 0 {
			ui.Row().Style(s.Wrap(true), s.Gap(8)).Children(func() {
				ui.Button(fmt.Sprintf("消去を確定（%d件）", len(b.historyErasePending))).OnClick(func() {
					b.eraseSelectedHistory()
					selectionChanged()
				})
				ui.Button("消去をキャンセル").OnClick(func() {
					b.historyErasePending = nil
					selectionChanged()
				})
			})
		}
	})
	ui.Dynamic(func() {
		b.footerRevision.Get()
		selectionRevision.Get()
		b.historyRecordingSignal.Get()
		if b.historyNotice != "" {
			ui.Text(b.historyNotice).Role(ui.RoleStatus)
		}
	})
}
