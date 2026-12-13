//go:build mygo_danmaku_render

package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

var mixedProbe = flag.String("mixedprobe", "", "")
var mixedStart = flag.Bool("mixedstart", false, "")
var mixedLock = flag.Bool("mixedlock", false, "")
var mixedTag = flag.Int("mixedtag", 0, "")

// The comparison script runs the same seeds with the same fonts on both
// revisions. Pass raw strings through nativeComments, including its list
// normalization, before deriving overlay text or applying the NG list.
func mixedCommentPlayer(t *testing.T, rng *rand.Rand) *nativePlayer {
	t.Helper()
	phrases := []string{
		"歌詞のなかに", "上段\n中央\n二行　", "foo\u00a0bar", "タブ\t123", "a\u0300 いつでも",
		"🌐🦆✨", "🐓\u200d🎓", "العربية هنا", "עברית a 1", "\u200bテスト", "なんだよ    ",
		"한글とカナ", "  日 月 火 水  ", "Ａ．Ｆ．Ｊ．", "👨‍👩‍👧‍👦", "🎵\n✈️\n（仮）",
		"横\n\n　\n最後", "身長1.7m　", strings.Repeat("ながっ い", 17),
	}
	switch *mixedProbe {
	case "text":
		phrases[5] = "関東地方"
		phrases[6] = "音色"
		phrases[14] = "歌声"
		phrases[15] = "音楽\n歌詞\n（仮）"
	case "emoji":
		for i := range phrases {
			if i != 5 && i != 6 && i != 14 && i != 15 {
				phrases[i] = "abc"
			}
		}
	case "neutral":
		for i := range phrases {
			phrases[i] = "abc"
		}
	case "latin":
		for i := range phrases {
			phrases[i] = fmt.Sprintf("ABCDEF ABC%d", i)
		}
	case "digits":
		for i := range phrases {
			phrases[i] = "999"
		}
	case "han":
		for i := range phrases {
			phrases[i] = "東西"
		}
	case "one":
		for i := range phrases {
			phrases[i] = phrases[*mixedTag]
		}
	}
	pick := func(list []string) string { return list[rng.IntN(len(list))] }
	input := make([]timedComment, 1130)
	for i := range input {
		body := pick(phrases)
		if i%3 != 0 {
			body += fmt.Sprintf(" %d", rng.IntN(3000))
		}
		at := rng.IntN(24000)
		if i < 80 {
			at = 0
		} else if i%8 == 0 {
			at = 9000
		}
		input[i] = timedComment{
			Body: body, VposMs: int64(at), UserID: json.RawMessage(fmt.Sprintf("\"%d\"", i%17+1)),
			Commands: []string{
				pick([]string{"small", "big", "medium"}),
				pick([]string{"shita", "ue", "naka", "naka", "naka", "naka"}),
				pick([]string{"red", "niconicowhite", "black", "blue", "#235435", "yellow", "purple", "cyan"}),
			},
		}
	}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	doc := `{"meta":{"status":200},"data":{"threads":[{"comments":` + string(data) + `}]}}`
	rows, err := nativeComments(t.Context(), replayCommentRequest(t, doc))
	if err != nil || len(rows) != len(input) {
		t.Fatalf("read %d of %d comments: %v", len(rows), len(input), err)
	}
	n := &nativePlayer{showComments: true, allComments: rows, allCues: makeDanmakuCues(rows)}
	for i := range rows {
		rows[i].Commands = nil
	}
	n.applyCommentNG(nil)
	return n
}

func TestDanmakuMixedTimeline(t *testing.T) {
	var views []*ui.Tester
	defer func() { runtime.KeepAlive(views) }()
	for seed := 1; seed <= 5; seed++ {
		if *mixedStart && seed != 1 {
			break
		}
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			if *mixedLock {
				runtime.LockOSThread()
				defer runtime.UnlockOSThread()
			}
			rng := rand.New(rand.NewPCG(uint64(seed), 513021))
			n := mixedCommentPlayer(t, rng)
			r := ui.Rect{X: 13, Y: 7, W: 460, H: 261}
			var ms int64
			view := ui.NewTesterWith(func(c *ui.Context) { n.danmaku.draw(c, r, n.comments, ms) }, 670, 385, ui.TesterOptions{Now: time.Unix(1, 0)})
			views = append(views, view)
			for f := range 84 {
				if *mixedStart && f > 0 {
					break
				}
				if f%13 == 0 {
					view.SetScale([]float32{1, 1.25, 1.5, 1.75, 2}[rng.IntN(5)])
					r = ui.Rect{X: 13, Y: 7, W: float32(220 + rng.IntN(412)), H: float32(126 + rng.IntN(240))}
				}
				if f%7 == 0 {
					n.danmaku.setFontSize([]danmakuFontSize{12, 17, 26, 39, 52}[rng.IntN(5)])
				}
				switch f % 8 {
				case 2:
					n.applyCommentNG(map[commentAuthor]bool{{ID: "1"}: true, {ID: "3"}: true, {ID: "5"}: true})
				case 4:
					n.applyCommentNG(nil)
				}
				switch {
				case f == 0:
					ms = 0
				case f%29 == 0:
					ms = 9000
				case f%11 == 0:
					ms = int64(rng.IntN(24000))
				case f%5 == 0: // paused
				case f%3 == 0:
					ms += 33
				default:
					ms += int64(rng.IntN(220) + 5)
				}
				view.Frame()
				layout := sha256.New()
				for _, q := range n.danmaku.active {
					x := (r.W - q.width) / 2
					if q.style.position == scrollComment {
						x = q.x(ms, r.W)
					}
					fmt.Fprintf(layout, "%q %d %d %x %x %x %x %x %+v\n", q.body, q.start, q.end,
						math.Float32bits(q.width), math.Float32bits(q.height), math.Float32bits(x),
						math.Float32bits(q.y), math.Float32bits(q.fontSize), q.style)
				}
				frame := view.LastTestScene()
				geom, texels := sha256.New(), sha256.New()
				color, mono, sub := sha256.New(), sha256.New(), sha256.New()
				glyphs := slices.Clone(frame.Glyphs)
				for i := range glyphs {
					g := &glyphs[i]
					a := frame.MaskAtlas
					if g.Colored || g.Subpixel {
						a = frame.ColorAtlas
					}
					var raw []byte
					dest := mono
					if g.Colored {
						dest = color
					} else if g.Subpixel {
						dest = sub
					}
					for y := 0; y < int(g.VH); y++ {
						pos := ((int(g.V)+y)*a.W + int(g.U)) * a.BPP
						row := a.Pix[pos:][:int(g.UW)*a.BPP]
						texels.Write(row)
						dest.Write(row)
						if *mixedStart {
							raw = append(raw, row...)
						}
					}
					if *mixedStart {
						var sum, nonzero int
						for _, v := range raw {
							sum += int(v)
							if v != 0 {
								nonzero++
							}
						}
						t.Logf("char=%d x=%g y=%g w=%d h=%d colored=%t subpixel=%t sum=%d nonzero=%d body=%x", i, g.X, g.Y, g.UW, g.VH, g.Colored, g.Subpixel, sum, nonzero, sha256.Sum256(raw))
					}
					g.U, g.V = 0, 0
				}
				if err := binary.Write(geom, binary.LittleEndian, glyphs); err != nil {
					t.Fatal(err)
				}
				t.Logf("mixed=%d frame=%d at=%d active=%d layout=%x glyphs=%d geom=%x mask=%dx%d color=%dx%d texels=%x rgb=%x mono=%x sub=%x pixels=%x", seed, f, ms, len(n.danmaku.active), layout.Sum(nil), len(glyphs), geom.Sum(nil), frame.MaskAtlas.W, frame.MaskAtlas.H, frame.ColorAtlas.W, frame.ColorAtlas.H, texels.Sum(nil), color.Sum(nil), mono.Sum(nil), sub.Sum(nil), sha256.Sum256(view.Image().Pix))
			}
		})
	}
}
