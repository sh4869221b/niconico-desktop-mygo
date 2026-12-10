//go:build mygo_experiment_mpv

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/video"
)

func TestGuestEntryAndIdentity(t *testing.T) {
	check := func(args []string, handled, valid bool) {
		t.Helper()
		_, h, err := parseGuestPlan(args)
		if h != handled || (err == nil) != valid {
			t.Fatal("unexpected entry disposition")
		}
	}
	check(nil, false, true)
	check([]string{"--libmpv-fixture", "balanced"}, false, true)
	for _, a := range [][]string{{"--libmpv-guest-eos", "native"}, {"--libmpv-guest-eos", "mf"}, {"--libmpv-guest-eos-control", "native", "rewind"}} {
		check(a, true, true)
	}
	for _, a := range [][]string{{"--libmpv-guest-eos"}, {"--libmpv-guest-eos", "software"}, {"--libmpv-guest-eos", "native", "600"}, {"--libmpv-guest-eos=x", "mf"}, {"--libmpv-guest-eos-control", "native", "http://invalid.invalid/"}, {"--libmpv-guest-eos", "https://invalid.invalid/"}} {
		check(a, true, false)
	}
	for _, mode := range []string{"fixed", "denied", "changed"} {
		calls := 0
		s, err := guestSource(t.Context(), func(_ context.Context, id string, c *http.Cookie, q streamQuality) (nativeSource, error) {
			calls++
			if id != guestPublicID || c != nil || q != qualityHigh {
				t.Fatal("wrong authentication or choice")
			}
			original := nativeSource{playlist: "synthetic-capability"}
			original.watch.Video.ID = id
			switch mode {
			case "denied":
				return nativeSource{}, errors.New("private-placeholder")
			case "changed":
				original.watch.Video.ID = "different"
			}
			return original, nil
		})
		if calls != 1 || (err == nil) != (mode == "fixed") || s.watch.Video.ID != "" || err != nil && strings.Contains(err.Error(), "private-placeholder") {
			t.Fatal("guest source retry, leak or identity mismatch")
		}
	}
}

func TestGuestRelayCoverageAndPrivacy(t *testing.T) {
	const label = "not-for-the-receipt"
	assets := eosOrigin{"/" + label + ".m3u8": []byte("#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:1\n#EXTINF:2,\n" + label + ".cmfv\n#EXT-X-ENDLIST\n"), "/" + label + ".cmfv": []byte("synthetic")}
	obs := &hlsTerminalEvidence{origin: time.Now()}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	local, relay, err := startHLSWithHandler(ctx, nativeSource{playlist: "https://" + deliveryHost + "/" + label + ".m3u8"}, func(p *hlsRelay) http.Handler { p.client = &http.Client{Transport: assets}; return obs.wrap(p) })
	if err != nil {
		t.Fatal("relay setup")
	}
	defer relay.server.Close()
	res, err := http.Get(local)
	if err != nil {
		t.Fatal("playlist failed")
	}
	text, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	var segment string
	for line := range strings.SplitSeq(string(text), "\n") {
		if strings.HasPrefix(line, "http://") {
			segment = line
		}
	}
	fetch := func(header string) {
		t.Helper()
		req, _ := http.NewRequest("GET", segment, nil)
		if header != "" {
			req.Header.Set("Range", header)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal("segment failed")
		}
		_, err = io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	fetch("bytes=1-4")
	if v := obs.snapshot(); len(v.Coverage) != 1 || v.Coverage[0].CompleteDistinct != 0 || len(v.Coverage[0].MissingIntervals) != 1 {
		t.Fatal("partial copy passed as complete")
	}
	fetch("")
	fetch("bytes=0-")
	v := obs.snapshot()
	if len(v.Declarations) != 1 || v.Declarations[0].Track != "video" || v.Coverage[0].CompleteDistinct != 1 || v.Coverage[0].RepeatedComplete != 1 || v.RangeRequests != 2 || v.PartialResponses != 2 || v.InFlight != 0 {
		t.Fatal("coverage counts", v.Coverage)
	}
	u, _ := url.Parse(segment)
	raw, _ := json.Marshal(v)
	for _, needle := range []string{"127.0.0.1", label, u.Path, strings.Split(u.Path, "/")[1], string(assets["/"+label+".cmfv"])} {
		if strings.Contains(string(raw), needle) {
			t.Fatal("relay identity or body leaked")
		}
	}
}

func TestGuestEvidenceClassifiesIndependently(t *testing.T) {
	p := guestPlan{Mode: "native"}
	rc := guestReceipt{Stop: "terminal", CursorAtDecisionMS: new(int64(636079)), AppFirstPictureWallMS: new(int64(400)), DecodedWidth: 640, DecodedHeight: 480, BackendDurationMS: 1439200, EOFKnown: true, EOF: true, Cleanup: true, WASAPI: true, AudioClockAdvanced: true, OverlayBuilds: 1}
	rc.Path.NativeConfirmed = true
	rc.Clocks.ReaderReplies = 1
	rc.Clocks.Now.Output.FreshOffers = 10
	rc.Clocks.Now.Output.FreshHandoffs = 8
	for _, track := range []string{"audio", "video"} {
		rc.Relay.Declarations = append(rc.Relay.Declarations, hlsPlaylistExtent{Track: track, DurationOK: true, EndList: true, DurationMS: 1439200, Segments: 240, Sequence: 1})
		rc.Relay.Coverage = append(rc.Relay.Coverage, hlsPlaylistCoverage{Listed: 240, CompleteDistinct: 240})
	}
	if rc.classify(p) != 3 || rc.Finding != "observed-early-terminal" || rc.Clocks.EndReason != nil || !rc.FullTransfers {
		t.Fatal("documented open-engine EOF lost")
	}
	for _, mut := range []func(*guestReceipt){
		func(r *guestReceipt) { r.Path.NativeConfirmed = false }, func(r *guestReceipt) { r.SeekIssued = true }, func(r *guestReceipt) { r.EOFKnown = false }, func(r *guestReceipt) { r.ClosedAtDecision = true }, func(r *guestReceipt) { r.Clocks.AnyUncleanEnd = true }, func(r *guestReceipt) { r.BackendError = true }, func(r *guestReceipt) { r.Clocks.QueueLost = true }, func(r *guestReceipt) { r.DecodedWidth = 320 }, func(r *guestReceipt) { r.BackendDurationMS = 636079 },
	} {
		r := rc
		mut(&r)
		if r.classify(p) != 1 || r.Finding != "unknown" {
			t.Fatal("misleading positive")
		}
	}
	r := rc
	r.Relay.PartialOrFailed = 1
	if r.classify(p) != 3 || r.FullTransfers {
		t.Fatal("relay failure concealed the independent backend observation")
	}
	r = rc
	r.Stop = "crossed-660"
	r.CursorAtDecisionMS = new(int64(660050))
	r.EOF = false
	if r.classify(p) != 0 || r.Finding != "cursor-crossed-660" {
		t.Fatal("cutoff reported as EOF")
	}
	var ev video.GuestEvidence
	ev.EndEvents = 1
	r = rc
	r.Clocks = ev
	if r.classify(p) != 1 {
		t.Fatal("absent event payload accepted")
	}
}

func TestGuestFFprobeCompleteObservedRelay(t *testing.T) {
	fixture, pin := eosTestArchive(t)
	files, err := eosAssets(fixture, pin, "control")
	if err != nil {
		t.Fatal(err)
	}
	obs := &hlsTerminalEvidence{origin: time.Now()}
	local, relay, err := startHLSWithHandler(t.Context(), nativeSource{playlist: "https://" + deliveryHost + "/master.m3u8"}, func(p *hlsRelay) http.Handler {
		p.client = &http.Client{Transport: eosOrigin(files)}
		return obs.wrap(p)
	})
	if err != nil {
		t.Fatal("setup")
	}
	defer relay.server.Close()
	packets := eosProbe(t, local)
	if len(packets.tracks) != 2 {
		t.Fatal("missing input packet streams")
	}
	v := obs.snapshot()
	if len(v.Coverage) != 2 {
		t.Fatal("no two media declarations", v)
	}
	for _, c := range v.Coverage {
		if c.CompleteDistinct != 6 || c.Changed {
			t.Fatal("incomplete ordinal coverage", v)
		}
	}
	t.Logf("synthetic transfer summary %+v", v)
}
