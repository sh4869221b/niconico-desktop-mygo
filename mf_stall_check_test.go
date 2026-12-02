//go:build mygo_mf_stall_observer

package main

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/mfstall"
)

func checkMFStallInjection(report mfstall.Report) error {
	if report.Injected != 1 {
		return fmt.Errorf("expected one fixture hold, got %d", report.Injected)
	}
	if report.WriterOmitted != 0 || report.EventOmitted != 0 ||
		report.Stages["dxgi-present"].OutOfOrder != 0 {
		return errors.New("injected hold attribution is incomplete")
	}
	for _, row := range report.Writers {
		if !row.Injected || !row.Paired ||
			row.AtNS[mfstall.TransferReturn] < report.Stages["first-presented"].FirstNS ||
			row.AtNS[mfstall.ReleaseEnter]-row.AtNS[mfstall.TransferReturn] < int64(200*time.Millisecond) {
			continue
		}
		var view, overlay, present bool
		for _, event := range report.Events {
			last := row.AtNS[mfstall.ReleaseReturn]
			// The one-window fixture admits only intervals that enclose
			// the post-transfer hold, not neighboring or unrelated gaps.
			switch event.Stage {
			case "native-view":
				view = view || event.StartNS <= row.StartNS && event.EndNS >= last
			case "overlay-scene":
				overlay = overlay || event.PreviousCompletionNS != 0 &&
					event.PreviousCompletionNS <= row.AtNS[mfstall.TransferReturn] && event.EndNS >= last
			case "dxgi-present":
				present = present || event.Result == 0 && event.PreviousCompletionNS != 0 &&
					event.PreviousCompletionNS <= row.AtNS[mfstall.TransferReturn] && event.EndNS >= last
			}
		}
		if view && overlay && present {
			return nil
		}
	}
	return errors.New("no complete join across the injected writer hold, native view, overlay callback and Present S_OK")
}

func TestMFStallCheckRequiresOneWindowCompleteJoin(t *testing.T) {
	ms := int64(time.Millisecond)
	report := mfstall.Report{
		Injected: 1,
		Stages:   map[string]mfstall.Counters{"first-presented": {FirstNS: ms}},
		Writers: []mfstall.WriterEvent{{Paired: true, Injected: true, StartNS: 10 * ms,
			AtNS: [5]int64{11 * ms, 12 * ms, 14 * ms, 214 * ms, 216 * ms}}},
		Events: []mfstall.Event{
			{Stage: "native-view", StartNS: 9 * ms, EndNS: 217 * ms},
			{Stage: "overlay-scene", PreviousCompletionNS: 8 * ms, EndNS: 220 * ms},
			{Stage: "dxgi-present", PreviousCompletionNS: 5 * ms, EndNS: 223 * ms},
		},
	}
	if err := checkMFStallInjection(report); err != nil {
		t.Fatal(err)
	}
	report.Events[2].Result = 0x087a0001
	if err := checkMFStallInjection(report); err == nil {
		t.Fatal("admitted occluded Present")
	}
	report.Events[2].Result = 0
	report.Events[1].PreviousCompletionNS = 22 * ms
	if err := checkMFStallInjection(report); err == nil {
		t.Fatal("admitted gap missing the start of the hold")
	}
	report.Events[1].PreviousCompletionNS = 8 * ms
	report.EventOmitted = 1
	if err := checkMFStallInjection(report); err == nil {
		t.Fatal("admitted overflow")
	}
}
