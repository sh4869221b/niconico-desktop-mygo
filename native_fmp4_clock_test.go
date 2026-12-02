package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func mp4U32(values ...uint32) []byte {
	data := make([]byte, 0, len(values)*4)
	for _, value := range values {
		data = binary.BigEndian.AppendUint32(data, value)
	}
	return data
}

func mp4Box(kind string, data ...[]byte) []byte {
	payload := bytes.Join(data, nil)
	header := append(mp4U32(uint32(len(payload)+8)), kind...)
	return append(header, payload...)
}

func clockRun(base, count uint32) []byte {
	return mp4Box("moof", mp4Box("traf",
		mp4Box("tfhd", mp4U32(0x020000, 1)),
		mp4Box("tfdt", mp4U32(0, base)),
		mp4Box("trun", mp4U32(0, count))))
}

func parseClock(data []byte, chunk int, init fmp4Init) *fmp4Clock {
	reader := newFMP4Clock(int64(len(data)), init)
	for pos := 0; pos < len(data); pos += chunk {
		reader.read(data[pos:min(pos+chunk, len(data))])
	}
	reader.finish()
	return reader
}

func TestFMP4ClockBoundsAndSignedComposition(t *testing.T) {
	// Test 64-bit size, 64-bit tfdt, signed trun v1 CTO, and ignored mdat.
	mdat := append(append(mp4U32(1), "mdat"...), mp4U32(0, 24)...)
	mdat = append(mdat, []byte("notboxes")...)
	fragment := mp4Box("moof", mp4Box("traf", mp4Box("tfhd", mp4U32(0x020000, 1)),
		mp4Box("tfdt", mp4U32(0x01000000, 1, 0)),
		mp4Box("trun", mp4U32(0x01000900, 2, 100, ^uint32(49), 100, 10))))
	data := append(mdat, fragment...)
	for _, chunk := range []int{1, 3, 7, 19, len(data)} {
		clock := parseClock(data, chunk, fmp4Init{})
		b := int64(1 << 32)
		if clock.failure != "" || !clock.span.timed || clock.span.samples != 2 ||
			clock.span.firstBase != b || clock.span.firstPTS != b-50 ||
			clock.span.endDTS != b+200 || clock.span.endPTS != b+210 {
			t.Fatalf("chunk %d: %s %+v", chunk, clock.failure, clock.span)
		}
	}

	badInputs := []struct {
		data    []byte
		failure string
	}{
		{fragment[:len(fragment)-1], "bad-box-size"},
		{clockRun(0, math.MaxUint32), "sample-cap"},
		{clockRun(0, 0), "unknown-fragment-clock"},
		{bytes.Repeat(mp4Box("free"), fmp4MaxBoxes+1), "box-cap"},
		{mp4U32(0, 0x6d646174), "bad-box-size"},
		{mp4U32(1, 0x6d646174, math.MaxUint32, math.MaxUint32), "bad-box-size"},
		{mp4Box("moov", mp4Box("trak", mp4Box("tkhd", mp4U32(0, 0, 0, 1)))), "invalid-clock-box-size"},
	}
	for _, test := range badInputs {
		if got := parseClock(test.data, 3, fmp4Init{}); got.failure != test.failure {
			t.Errorf("want %q, got %q", test.failure, got.failure)
		}
	}
	partial := newFMP4Clock(int64(len(fragment)), fmp4Init{})
	partial.read(fragment[:len(fragment)-1])
	partial.finish()
	if partial.failure != "partial-box-stream" {
		t.Fatalf("partial stream accepted: %+v", partial.span)
	}

	// Missing defaults leave a base time without fabricated duration or PTS.
	undated := parseClock(clockRun(12, 2), 1, fmp4Init{})
	if undated.failure != "" || undated.span.timed || undated.span.firstBase != 12 || undated.span.samples != 0 {
		t.Fatalf("missing default misclassified: %+v", undated.span)
	}
}

func TestFMP4ClockAgainstFFprobe(t *testing.T) {
	if os.Getenv("MYGO_TEST_FMP4") != "1" {
		t.Skip("set MYGO_TEST_FMP4=1 to run the bounded FFmpeg/FFprobe fixture")
	}
	for _, track := range []string{"video", "audio"} {
		t.Run(track, func(t *testing.T) {
			dir := t.TempDir()
			input := []string{"-i", "testsrc2=s=160x90:r=15", "-c:v", "libx264", "-g", "30", "-sc_threshold", "0"}
			if track == "audio" {
				input = []string{"-i", "sine=frequency=440:sample_rate=48000", "-c:a", "aac"}
			}
			cmd := exec.CommandContext(t.Context(), "ffmpeg", append(append([]string{"-nostdin", "-v", "error", "-f", "lavfi"}, input...),
				"-t", "8", "-f", "hls", "-hls_segment_type", "fmp4", "-hls_time", "2", "-hls_list_size", "0",
				"-hls_segment_filename", "fragment%d.m4s", "playlist.m3u8")...)
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("generate synthetic %s: %v %s", track, err, out)
			}
			load := func(name string) []byte {
				t.Helper()
				data, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			initBytes := load("init.mp4")
			init := parseClock(initBytes, 11, fmp4Init{})
			if init.failure != "" || init.init.media != track || init.init.scale == 0 {
				t.Fatalf("wrong init clock %s %+v", init.failure, init.init)
			}
			fragments := [4][]byte{}
			for i := range fragments {
				fragments[i] = load(fmt.Sprintf("fragment%d.m4s", i))
			}
			for _, rewind := range []bool{false, true} {
				sequence := []int{0, 1, 2, 3}
				if rewind {
					sequence = []int{0, 1, 0, 1}
				}
				p := &hlsCoveragePlaylist{extent: hlsPlaylistExtent{Track: track, Sequence: 1},
					refs: make([]hlsSegmentRef, 4), clock: &hlsFMP4{init: init.init, segments: make([]fmp4Ordinal, 4)}}
				p.refs[2].discontinuity = rewind
				stream := []io.Reader{bytes.NewReader(initBytes)}
				for ordinal, i := range sequence {
					fragment := parseClock(fragments[i], 337, init.init)
					if fragment.failure != "" || !fragment.span.timed {
						t.Fatalf("bad fragment %d: %s %+v", i, fragment.failure, fragment.span)
					}
					p.clock.segments[ordinal].span = fragment.span
					stream = append(stream, bytes.NewReader(fragments[i]))
				}
				probe := exec.CommandContext(t.Context(), "ffprobe", "-v", "error", "-ignore_editlist", "1",
					"-f", "mov", "-i", "pipe:0", "-show_packets", "-show_entries", "packet=pts,dts,duration:stream=time_base", "-of", "json")
				probe.Stdin = io.MultiReader(stream...)
				output, err := probe.Output()
				if err != nil {
					t.Fatalf("FFprobe failed: %v", err)
				}
				var result struct {
					Packets []struct{ PTS, DTS, Duration int64 }
					Streams []struct {
						TimeBase string `json:"time_base"`
					}
				}
				if err := json.Unmarshal(output, &result); err != nil || len(result.Packets) == 0 || len(result.Streams) != 1 {
					t.Fatalf("FFprobe did not return one track's packets: %v", err)
				}
				firstPTS, lastPTS, lastDTS, backwards := int64(math.MaxInt64), int64(0), int64(0), 0
				for i, packet := range result.Packets {
					firstPTS = min(firstPTS, packet.PTS)
					lastPTS, lastDTS = max(lastPTS, packet.PTS+packet.Duration), max(lastDTS, packet.DTS+packet.Duration)
					if i > 0 && packet.DTS < result.Packets[i-1].DTS {
						backwards++
					}
				}
				actual := p.fmp4Summary(false)
				if actual.ClockOrdinals != 4 || actual.TimedOrdinals != 4 || actual.AdjacentBackwards != backwards ||
					actual.Timescale != init.init.scale || result.Streams[0].TimeBase != fmt.Sprintf("1/%d", actual.Timescale) ||
					*actual.MinPTSTicks != firstPTS || *actual.MaxPTSEndTicks != lastPTS || *actual.MaxDTSEndTicks != lastDTS ||
					rewind && (backwards != 1 || actual.DeclaredRewinds != 1 || actual.BackwardsOrdinals[0] != 3) ||
					!rewind && backwards != 0 {
					t.Fatalf("rewind %t: parsed %+v, ffprobe pts %d..%d dts-end %d rewinds %d", rewind, actual, firstPTS, lastPTS, lastDTS, backwards)
				}
				t.Logf("%s rewind=%t scale=%d pts=%d..%d dts-end=%d rewind-count=%d", track, rewind, actual.Timescale, firstPTS, lastPTS, lastDTS, backwards)
			}
		})
	}
}
