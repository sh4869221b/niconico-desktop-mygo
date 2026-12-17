package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestVisibleDeadlinePausesAndDisposes(t *testing.T) {
	mounted := ui.NewSignal(false)
	pending := ui.NewSignal(true)
	expired := 0
	view := ui.NewTester(func() {
		ui.Show(mounted, func() {
			watchVisibleDeadline(ui.Current(), 20*time.Second, pending.Get, func() { expired++ })
		})
	}, 100, 100)
	view.SetWindowHidden(true)
	mounted.Set(true)
	view.Frame()
	view.Advance(time.Minute)
	if expired != 0 {
		t.Fatal("startup expired while initially minimized")
	}
	view.SetWindowHidden(false)
	view.Advance(6 * time.Second)
	view.SetWindowHidden(true)
	view.Advance(time.Minute)
	view.SetWindowHidden(false)
	view.Advance(4 * time.Second)
	view.SetWindowHidden(true)
	view.Advance(time.Minute)
	view.SetWindowHidden(false)
	view.Advance(9 * time.Second)
	if expired != 0 {
		t.Fatal("deadline counted hidden time")
	}
	view.Advance(time.Second)
	if expired != 1 {
		t.Fatalf("expected one visible timeout, got %d", expired)
	}
	mounted.Set(false)
	view.Frame()
	mounted.Set(true)
	view.Frame()
	view.Advance(19 * time.Second)
	pending.Set(false)
	view.Frame()
	view.Advance(time.Minute)
	if expired != 1 {
		t.Fatal("deadline fired after preparation ended")
	}
}

func TestVisibleDeadlineReplacedWhileHidden(t *testing.T) {
	attempt := ui.NewSignal(1)
	var expired []int
	view := ui.NewTester(func() {
		ui.DynamicOn(attempt.Get, func(current int) {
			watchVisibleDeadline(ui.Current(), 20*time.Second, func() bool { return true }, func() {
				expired = append(expired, current)
			})
		})
	}, 100, 100)
	view.Advance(19 * time.Second)
	view.SetWindowHidden(true)
	attempt.Set(2)
	view.Frame()
	view.Advance(time.Minute)
	if len(expired) != 0 {
		t.Fatalf("hidden attempt timed out: %v", expired)
	}
	view.SetWindowHidden(false)
	view.Advance(19 * time.Second)
	if len(expired) != 0 {
		t.Fatalf("replacement inherited the old deadline: %v", expired)
	}
	view.Advance(2 * time.Second)
	if len(expired) != 1 || expired[0] != 2 {
		t.Fatalf("expired attempts = %v, want [2]", expired)
	}
}
