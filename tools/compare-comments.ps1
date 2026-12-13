# Run from this checkout with the reference commit available in Git.
# All comment responses and video frames are synthetic. No login, network
# playback or installed app is required. On Windows, -RenderD3D11 also
# draws the full sequences in a hidden window, using WARP if necessary.
# -FullHD repeats the player scenarios at 1920x1080 and tests 15,000 simultaneous comments.
param(
    [ValidateRange(1, 99)][int]$Rounds = 5,
    [switch]$RenderD3D11,
    [switch]$FullHD
)

$ErrorActionPreference = 'Stop'
$base = '613a92ff28423c769edd134ce9aa4a414b216835'
$tmp = Join-Path ([IO.Path]::GetTempPath()) ("niconico-comments-" + [guid]::NewGuid())
$oldProcs, $oldCGO = $env:GOMAXPROCS, $env:CGO_ENABLED
Push-Location (Join-Path $PSScriptRoot '..')
try {
    New-Item -ItemType Directory "$tmp/base" -Force | Out-Null
    git archive -o "$tmp/base.tar" $base
    if ($LASTEXITCODE) { throw "Cannot export $base. Fetch its history before comparing." }
    tar -xf "$tmp/base.tar" -C "$tmp/base"
    if ($LASTEXITCODE) { throw 'Cannot unpack reference commit' }

    # Both sides use the same harness, clock and GPU builder fixture.
    Copy-Item native_danmaku_pipeline_bench_test.go "$tmp/base/"
    Copy-Item native_danmaku_clock_test.go "$tmp/base/"
    Copy-Item native_danmaku_clock_windows_test.go "$tmp/base/"
    Copy-Item dependencies/mygo/internal/gpu/glyph_test.go "$tmp/base/dependencies/mygo/internal/gpu/"
    Copy-Item native_danmaku_d3d11_windows_test.go "$tmp/base/"
    Copy-Item dependencies/mygo/ui/d3d11_testframes_windows.go "$tmp/base/dependencies/mygo/ui/"
    $env:GOMAXPROCS = '2'
    $env:CGO_ENABLED = '0'
    go version
    $images = @{}
    foreach ($arm in 'base','head') {
        if ($arm -eq 'base') { Push-Location "$tmp/base" }
        try {
            go test -mod=readonly -buildvcs=false -tags mygo_danmaku_render -c -o "$tmp/$arm.exe" .
            if ($LASTEXITCODE) { throw "Cannot build $arm" }
            go test -mod=readonly -buildvcs=false -c -o "$tmp/gpu-$arm.exe" github.com/egoist/mygo/internal/gpu
            if ($LASTEXITCODE) { throw "Cannot build GPU test $arm" }
            if ($RenderD3D11) {
                # Equal-sized rectangles inherit random map iteration order.
                # For a second, untimed draw, give BOTH versions the same tie
                # breaker. No edits to either checkout or the measured binaries.
                $path = (Resolve-Path 'dependencies/mygo/internal/scene/atlas.go').Path
                $src = Get-Content $path -Raw
                $byWidth = 'cmp.Compare(rects[j].Dx(), rects[i].Dx())'
                $byPosition = 'cmp.Compare(rects[i].Min.Y, rects[j].Min.Y), cmp.Compare(rects[i].Min.X, rects[j].Min.X)'
                if (!$src.Contains($byWidth)) { throw "Cannot stabilize atlas ties for $arm" }
                $src.Replace($byWidth, "$byWidth, $byPosition") | Set-Content "$tmp/atlas-$arm.go"
                $overlay = @{}
                $overlay[$path] = "$tmp/atlas-$arm.go"
                @{Replace=$overlay} | ConvertTo-Json | Set-Content "$tmp/order-$arm.json"
                go test -mod=readonly -buildvcs=false "-overlay=$tmp/order-$arm.json" -tags mygo_danmaku_render -c -o "$tmp/ordered-$arm.exe" .
                if ($LASTEXITCODE) { throw "Cannot build ordered $arm" }
            }
        } finally {
            if ($arm -eq 'base') { Pop-Location }
        }
        $lines = & "$tmp/$arm.exe" '-test.run' '^TestDanmaku(FrameSequence|PlayerTimeline)$' '-test.v'
        if ($LASTEXITCODE) { $lines; throw "Failed rendering $arm" }
        $images[$arm] = @($lines | Where-Object { $_ -match 'image=' } | ForEach-Object { $_ -replace '^.*scale=', 'scale=' })
    }
    if ($images.base.Count -ne 50 -or ($images.base -join '|') -cne ($images.head -join '|')) {
        $images.base
        $images.head
        throw 'Different danmaku sequence'
    }
    Write-Output 'All 50 frame hashes and active counts match.'

    $playback = if ($FullHD) {
        '^Benchmark(NativeCommentReplay(FullHD)?|NativeCommentLimit|DanmakuPreparedStart|DanmakuSubtitles)$'
    } else {
        '^Benchmark(NativeCommentReplay|DanmakuPreparedStart|DanmakuSubtitles)$'
    }
    $layouts = $null
    $expected = $null
    $checks = if ($FullHD) { 20 } else { 11 }
    # Check changes to glyph emission independently, without changing the charged clock.
    $path = (Resolve-Path 'dependencies/mygo/ui/text_label.go').Path
    $orig = (Get-Content $path -Raw).Replace("`r`n","`n")
    $order = @('previous','scratch','write','append','head')
    foreach ($arm in $order) {
        if ($arm -eq 'head') { continue }
        $src=$orig
        if ($arm -in 'previous','write') {
$before = @'
type LabelPainter struct {
	p       *Painter
	dir     Direction
	last    int
	scratch [64]text.LabelGlyph // reused within this callback only
}

// Painter starts a group at the current clip. Use it only in this callback.
func (labels TextLabels) Painter(p *Painter) LabelPainter {
	return LabelPainter{p: p, dir: labels.dir}
}

// ReserveGlyphs leaves room for a batch of labels. The estimate counts
// the outline and fill separately. Additional glyphs grow as usual.
func (labels *LabelPainter) ReserveGlyphs(n int) {
'@
$after = @'
type LabelPainter struct {
	p    *Painter
	dir  Direction
	last int
}

// Painter starts a group at the current clip. Use it only in this callback.
func (labels TextLabels) Painter(p *Painter) LabelPainter {
	return LabelPainter{p: p, dir: labels.dir}
}

// ReserveGlyphs leaves room for a batch of labels. The estimate counts
// the outline and fill separately. Additional glyphs grow as usual.
func (labels LabelPainter) ReserveGlyphs(n int) {
'@
        $before = $before.Replace("`r`n","`n")
        if (!$src.Contains($before)) { throw "Missing source for $arm" }
        $src = $src.Replace($before,$after.Replace("`r`n","`n"))
$before = @'
const capacity = len(labels.scratch)
	if l == nil || len(l.Lines) > capacity || stroke.width <= 0 || stroke.color.A == 0 ||
		fill.wide.ok() || stroke.color.wide.ok() || p.transform.Set ||
		p.inline != nil && (p.inline.first != nil || p.inline.world.Set) {
		return false
	}
	shade := text.ShadeOf(fill.R, fill.G, fill.B)
	scratch := &labels.scratch
'@
$after = @'
const capacity = 64
	if l == nil || len(l.Lines) > capacity || stroke.width <= 0 || stroke.color.A == 0 ||
		fill.wide.ok() || stroke.color.wide.ok() || p.transform.Set ||
		p.inline != nil && (p.inline.first != nil || p.inline.world.Set) {
		return false
	}
	shade := text.ShadeOf(fill.R, fill.G, fill.B)
	var scratch [capacity]text.LabelGlyph
'@
        $before = $before.Replace("`r`n","`n")
        if (!$src.Contains($before)) { throw "Missing source for $arm" }
        $src = $src.Replace($before,$after.Replace("`r`n","`n"))
        }
        if ($arm -in 'previous','scratch') {
$before = @'
border := stroke.color.Alpha(p.opacity).scene()
	color := fill.Alpha(p.opacity).scene()
	// Write to the existing scene storage. Some glyphs have only an
	// outline at the clip edge, or neither pass for a space.
	dst := slices.Grow(p.s.Glyphs, 2*len(glyphs))
	n := len(dst)
	dst = dst[:n+2*len(glyphs)]
	for i := range glyphs {
		g := &glyphs[i]
		if g.Stroke.OK {
			setLabelGlyph(&dst[n], g, &g.Stroke, border)
			n++
		}
	}
	if !join {
		for i := range glyphs {
			g := &glyphs[i]
			if g.Fill.OK {
				setLabelGlyph(&dst[n], g, &g.Fill, color)
				n++
			}
		}
	}
	p.s.Glyphs = dst[:n]
	if join {
		run := &p.rt.glyphRun
		run.ids, run.pens, run.glyphs = run.ids[:0], run.pens[:0], run.glyphs[:0]
		run.scale = p.scale
		// Overlapping fills can join only within a line. The glyph indices
		// used by the joiner are also relative to that line.
		first := 0
		for i := range l.Lines {
			line := &l.Lines[i]
			for j := first; j < int(ends[i]); j++ {
				g := &glyphs[j]
				if !g.Fill.OK {
					continue
				}
				var sg scene.Glyph
				setLabelGlyph(&sg, g, &g.Fill, color)
				run.add(p, line.Glyphs[g.Index], g.Fill, g.Pen, sg, shade, g.Baseline)
			}
			run.flush(p)
			first = int(ends[i])
		}
	}
	if end := int32(len(p.s.Glyphs)); end > begin {
		// Only extend our own last op, never across a new clip or
		// another paint command.
		if n := len(p.s.Ops); n > 0 && labels.last == n && p.s.Ops[n-1].End == begin {
			p.s.Ops[n-1].End = end
		} else {
			p.add(scene.Op{Kind: scene.OpGlyphs, Start: begin, End: end})
			labels.last = len(p.s.Ops)
		}
	}
	return true
}

// Write every field, including the unused transform and wide color.
// A different paint operation may have occupied this slot last frame.
func setLabelGlyph(dst *scene.Glyph, g *text.LabelGlyph, gi *text.GlyphImage, c scene.Color) {
	dst.Transform = scene.Affine{}
	dst.Wide = 0
	dst.X = float32(math.Floor(float64(g.Pen))) + gi.Left
	dst.Y = g.Baseline + gi.Top
	dst.W = float32(gi.W)
	dst.H = float32(gi.H)
	dst.U, dst.V, dst.UW, dst.VH = gi.X, gi.Y, gi.W, gi.H
	dst.Color, dst.Colored, dst.Subpixel, dst.Thin = c, gi.Colored, gi.Subpixel, gi.Thin
}
'@
$after = @'
border := stroke.color.Alpha(p.opacity).scene()
	for i := range glyphs {
		g := &glyphs[i]
		if g.Stroke.OK {
			p.s.Glyphs = append(p.s.Glyphs, labelGlyph(g, &g.Stroke, border))
		}
	}
	color := fill.Alpha(p.opacity).scene()
	if !join {
		for i := range glyphs {
			g := &glyphs[i]
			if g.Fill.OK {
				p.s.Glyphs = append(p.s.Glyphs, labelGlyph(g, &g.Fill, color))
			}
		}
	} else {
		run := &p.rt.glyphRun
		run.ids, run.pens, run.glyphs = run.ids[:0], run.pens[:0], run.glyphs[:0]
		run.scale = p.scale
		// Overlapping fills can join only within a line. The glyph indices
		// used by the joiner are also relative to that line.
		first := 0
		for i := range l.Lines {
			line := &l.Lines[i]
			for j := first; j < int(ends[i]); j++ {
				g := &glyphs[j]
				if !g.Fill.OK {
					continue
				}
				sg := labelGlyph(g, &g.Fill, color)
				run.add(p, line.Glyphs[g.Index], g.Fill, g.Pen, sg, shade, g.Baseline)
			}
			run.flush(p)
			first = int(ends[i])
		}
	}
	if end := int32(len(p.s.Glyphs)); end > begin {
		// Only extend our own last op, never across a new clip or
		// another paint command.
		if n := len(p.s.Ops); n > 0 && labels.last == n && p.s.Ops[n-1].End == begin {
			p.s.Ops[n-1].End = end
		} else {
			p.add(scene.Op{Kind: scene.OpGlyphs, Start: begin, End: end})
			labels.last = len(p.s.Ops)
		}
	}
	return true
}

func labelGlyph(g *text.LabelGlyph, gi *text.GlyphImage, c scene.Color) scene.Glyph {
	return scene.Glyph{
		X: float32(math.Floor(float64(g.Pen))) + gi.Left, Y: g.Baseline + gi.Top, W: float32(gi.W), H: float32(gi.H),
		U: gi.X, V: gi.Y, UW: gi.W, VH: gi.H,
		Color: c, Colored: gi.Colored, Subpixel: gi.Subpixel, Thin: gi.Thin,
	}
}
'@
        $before = $before.Replace("`r`n","`n")
        if (!$src.Contains($before)) { throw "Missing source for $arm" }
        $src = $src.Replace($before,$after.Replace("`r`n","`n"))
        }
        if ($arm -eq 'append') {
$before = @'
// Write to the existing scene storage. Some glyphs have only an
	// outline at the clip edge, or neither pass for a space.
	dst := slices.Grow(p.s.Glyphs, 2*len(glyphs))
	n := len(dst)
	dst = dst[:n+2*len(glyphs)]
	for i := range glyphs {
		g := &glyphs[i]
		if g.Stroke.OK {
			setLabelGlyph(&dst[n], g, &g.Stroke, border)
			n++
		}
	}
	if !join {
		for i := range glyphs {
			g := &glyphs[i]
			if g.Fill.OK {
				setLabelGlyph(&dst[n], g, &g.Fill, color)
				n++
			}
		}
	}
	p.s.Glyphs = dst[:n]
'@
$after = @'
// Write to the existing scene storage. Some glyphs have only an
	// outline at the clip edge, or neither pass for a space.
	dst := p.s.Glyphs
	for i := range glyphs {
		g := &glyphs[i]
		if g.Stroke.OK {
			dst = append(dst, scene.Glyph{})
			setLabelGlyph(&dst[len(dst)-1], g, &g.Stroke, border)
		}
	}
	if !join {
		for i := range glyphs {
			g := &glyphs[i]
			if g.Fill.OK {
				dst = append(dst, scene.Glyph{})
				setLabelGlyph(&dst[len(dst)-1], g, &g.Fill, color)
			}
		}
	}
	p.s.Glyphs = dst
'@
        $before = $before.Replace("`r`n","`n")
        if (!$src.Contains($before)) { throw "Missing source for $arm" }
        $src = $src.Replace($before,$after.Replace("`r`n","`n"))
        }
        $src | Set-Content "$tmp/$arm.go"
        $map=@{}
        $map[$path]="$tmp/$arm.go"
        @{ Replace=$map } | ConvertTo-Json | Set-Content "$tmp/$arm.json"
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/$arm.json" -tags mygo_danmaku_render -c -o "$tmp/$arm.exe" .
        if ($LASTEXITCODE) { throw "Cannot build $arm" }
    }
    $ref=$null
    foreach ($pair in 1..9) {
        foreach ($arm in $order) {
            Write-Output "GlyphWrites $pair, $arm"
            $lines = & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay$/(Normal|Opening|Dense)$/Unique$' '-test.benchtime=1x' '-test.benchmem'
            $lines
            if ($LASTEXITCODE) { throw "Cannot replay $arm" }
            $counts = @($lines | Where-Object { $_ -match 'frame-counts=' } | ForEach-Object { $_ -replace '^.*frame-counts=', '' })
            if ($null -eq $ref) { $ref = $counts -join '|' }
            if ($counts.Count -ne 3 -or ($counts -join '|') -cne $ref) {
                throw "Different playback counts in $arm, pair $pair"
            }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkDanmakuFrame$/(Moving|Unique|Paused|Long|Seek)$' '-test.benchtime=200ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Cannot draw $arm" }
        }
        $order = @($order[2..4]) + @($order[0..1])
    }
    # Compare cache choices with the same glyph and layout inputs.
    $ov=@{}
    $file = (Resolve-Path 'dependencies/mygo/internal/text/label_phases.go').Path
    $src = (Get-Content $file -Raw).Replace("`r`n","`n")
$a=@'
import "github.com/egoist/mygo/internal/scene"
'@
$b=@'
import("flag";"github.com/egoist/mygo/internal/scene");var pressure=flag.String("pressure","standard","")
'@
$src=$src.Replace($a.Replace("`r`n","`n"),$b.Replace("`r`n","`n"))
$a=@'
if total > phaseBytes {
'@
$b=@'
if total > phaseBytes {
		if *pressure=="previous" {*c=phaseCache{};return}
		if *pressure=="first" && !c.burst && color {*c=phaseCache{frame:s.frame,burst:true}}
'@
$src=$src.Replace($a.Replace("`r`n","`n"),$b.Replace("`r`n","`n"))
$a=@'
c.pixels = make([]byte, 0, phaseBytes)
'@
$b=@'
size:=phaseBytes
			switch *pressure {case "one":size=1<<20;case "two":size=2<<20;case "three":size=3<<20}
			c.pixels = make([]byte, 0, size)
'@
$src=$src.Replace($a.Replace("`r`n","`n"),$b.Replace("`r`n","`n"))
$a=@'
row, stride := int(g.W)*4, int(old.sourceW)*4
'@
$b=@'
row, stride := int(g.W)*4, int(old.sourceW)*4
		shift:=shiftCoverage
		if *pressure=="packed" {stride=3*int(old.sourceW)+10; shift=unpackShiftedRow}
'@
$src=$src.Replace($a.Replace("`r`n","`n"),$b.Replace("`r`n","`n"))
$a=@'
shiftCoverage(dst[i*row:]
'@
$b=@'
shift(dst[i*row:]
'@
$src=$src.Replace($a.Replace("`r`n","`n"),$b.Replace("`r`n","`n"))
    $src | Set-Content "$tmp/label_phases.go"
    $ov[$file]="$tmp/label_phases.go"
    $file = (Resolve-Path 'dependencies/mygo/internal/text/label_subpixel.go').Path
    $src = (Get-Content $file -Raw).Replace("`r`n","`n")
$a=@'
if _, ok := c.entries[k]; ok {
'@
$b=@'
if *pressure=="small"&&len(b.pix)>16384{return}
	if *pressure=="large"&&len(b.pix)<8192{return}
	if _, ok := c.entries[k]; ok {
'@
$src=$src.Replace($a.Replace("`r`n","`n"),$b.Replace("`r`n","`n"))
$a=@'
} else if len(c.pixels)+len(b.pix) <= cap(c.pixels) {
'@
$b=@'
} else if *pressure=="packed" {c.pack(k,entry,b)
	} else if len(c.pixels)+len(b.pix) <= cap(c.pixels) {
'@
$src=$src.Replace($a.Replace("`r`n","`n"),$b.Replace("`r`n","`n"))
$a=@'
if !ok || ref.sourceW != 0 ||
'@
$b=@'
if !ok || ref.shift != 0 ||
'@
$src=$src.Replace($a.Replace("`r`n","`n"),$b.Replace("`r`n","`n"))
$a=@'
src, stride := c.pixels[ref.offset:], int(ref.image.W)*4
'@
$b=@'
src, stride := c.pixels[ref.offset:], int(ref.image.W)*4
		rebuild:=shiftCoverage
		if *pressure=="packed" {
			if e.image.W>ref.image.W+1 { continue }
			stride=3*int(ref.image.W)+10
			rebuild=unpackShiftedRow
		}
'@
$src=$src.Replace($a.Replace("`r`n","`n"),$b.Replace("`r`n","`n"))
$a=@'
shiftCoverage(row, src[y*stride:]
'@
$b=@'
rebuild(row, src[y*stride:]
'@
$src=$src.Replace($a.Replace("`r`n","`n"),$b.Replace("`r`n","`n"))
$a=@'
shift := uint(delta * 8)
	const ones uint64 = 1<<32 | 1
	keep := ones * (0xffffff >> shift)
	moved := ones * ((1 << shift) - 1)
	for len(dst) >= 8 && len(src) >= 12 {
		a, b := binary.LittleEndian.Uint64(src), binary.LittleEndian.Uint64(src[4:])
		rgb := a>>shift&keep | (b&moved)<<(24-shift)
		binary.LittleEndian.PutUint64(dst, coverageAlpha(rgb))
		src, dst = src[8:], dst[8:]
	}

'@
$b=@'
if delta==1{const shift=8
	const ones uint64 = 1<<32 | 1
	keep := ones * (0xffffff >> shift)
	moved := ones * ((1 << shift) - 1)
	for len(dst) >= 8 && len(src) >= 12 {
		a, b := binary.LittleEndian.Uint64(src), binary.LittleEndian.Uint64(src[4:])
		rgb := a>>shift&keep | (b&moved)<<(24-shift)
		binary.LittleEndian.PutUint64(dst, coverageAlpha(rgb))
		src, dst = src[8:], dst[8:]
	}
	}else{const shift=16
	const ones uint64 = 1<<32 | 1
	keep := ones * (0xffffff >> shift)
	moved := ones * ((1 << shift) - 1)
	for len(dst) >= 8 && len(src) >= 12 {
		a, b := binary.LittleEndian.Uint64(src), binary.LittleEndian.Uint64(src[4:])
		rgb := a>>shift&keep | (b&moved)<<(24-shift)
		binary.LittleEndian.PutUint64(dst, coverageAlpha(rgb))
		src, dst = src[8:], dst[8:]
	}
	}
	shift:=uint(delta*8)

'@
$src=$src.Replace($a.Replace("`r`n","`n"),$b.Replace("`r`n","`n"))
$src+=@'


// Store an original in RGB form when its alpha is exactly their mean.
// Padding at both ends permits phase shifts of a channel or two without
// reading from the preceding or following line.
func packShiftedRow(dst, src []byte) bool {
	clear(dst[:2])
	clear(dst[len(dst)-8:])
	dst=dst[2:]
	for len(src)>=8 {
		pair:=binary.LittleEndian.Uint64(src)
		rgb:=pair&0x00ffffff00ffffff
		if pair!=coverageAlpha(rgb){return false}
		binary.LittleEndian.PutUint64(dst,rgb&0xffffff | rgb>>8&0xffffff000000)
		src,dst=src[8:],dst[6:]
	}
	if len(src)>0 {
		one:=binary.LittleEndian.Uint32(src)
		if one!=uint32(coverageAlpha(uint64(one&0xffffff))){return false}
		binary.LittleEndian.PutUint32(dst,one&0xffffff)
	}
	return true
}

func unpackShiftedRow(dst,src []byte,shift int){
	src=src[2+shift:]
	for len(dst)>=8{
		pair:=binary.LittleEndian.Uint64(src)
		rgb:=pair&0xffffff | (pair>>24&0xffffff)<<32
		binary.LittleEndian.PutUint64(dst,coverageAlpha(rgb))
		src,dst=src[6:],dst[8:]
	}
	if len(dst)>0{
		one:=binary.LittleEndian.Uint32(src)&0xffffff
		binary.LittleEndian.PutUint32(dst,uint32(coverageAlpha(uint64(one))))
	}
}

func (c *phaseCache) pack(k glyphKey,entry savedPhase,b bitmap) {
	stride:=3*b.w+10
	size:=stride*b.h
	if len(c.pixels)+size>cap(c.pixels){return}
	entry.offset=uint32(len(c.pixels))
	space:=c.pixels[:len(c.pixels)+size]
	dst:=space[entry.offset:]
	for y:=range b.h {
		if !packShiftedRow(dst[y*stride:][:stride],b.pix[4*y*b.w:][:4*b.w]) {return}
	}
	entry.sourceW=uint16(b.w)
	c.pixels=space
	c.entries[k]=entry
}

'@
    $src | Set-Content "$tmp/label_subpixel.go"
    $ov[$file]="$tmp/label_subpixel.go"
    @'
package text

import (
	"bytes"
	"github.com/egoist/mygo/internal/scene"
	"math/rand/v2"
	"testing"
)

func TestPressurePacking(t *testing.T) {
	r := rand.New(rand.NewPCG(23, 124))
	for w := 1; w <= 256; w++ {
		image := make([]byte, w*4)
		for i := range image {
			image[i] = byte(r.Uint32())
		}
		orig := shiftedReference(image, w, 0)
		p := bytes.Repeat([]byte{0xff}, w*3+10)
		if !packShiftedRow(p, orig) {
			t.Fatal("pack", w)
		}
		for width := max(1, w-2); width <= w+1; width++ {
			for delta := -2; delta <= 2; delta++ {
				dst := make([]byte, width*4)
				unpackShiftedRow(dst, p, delta)
				if !bytes.Equal(dst, shiftedReference(image, width, delta)) {
					t.Fatal("reconstruction", w, width, delta)
				}
				if delta != 0 {
					shiftCoverage(dst, image, delta)
					if !bytes.Equal(dst, shiftedReference(image, width, delta)) {
						t.Fatal("fast", w, width, delta)
					}
				}
			}
		}
		orig[len(orig)-1] ^= 1
		if packShiftedRow(p, orig) {
			t.Fatal("failed alpha", w)
		}
	}
}

func BenchmarkShiftWidth(b *testing.B) {
	const w, h = 59, 57
	r := rand.New(rand.NewPCG(42, 457))
	src := make([]byte, 4*w*h)
	for i := range src {
		src[i] = byte(r.Uint32())
	}
	src = shiftedReference(src, w*h, 0)
	dst := make([]byte, len(src))
	packed := make([]byte, (w*3+10)*h)
	b.Run("Pack", func(b *testing.B) {
		for b.Loop() {
			for y := range h {
				if !packShiftedRow(packed[y*(w*3+10):][:w*3+10], src[y*w*4:][:w*4]) {
					b.Fatal("bad source")
				}
			}
		}
	})
	b.Run("Unpack", func(b *testing.B) {
		for b.Loop() {
			for y := range h {
				unpackShiftedRow(dst[y*w*4:][:w*4], packed[y*(w*3+10):][:w*3+10], -1)
			}
		}
	})
	b.Run("Shift", func(b *testing.B) {
		for b.Loop() {
			for y := range h {
				shiftCoverage(dst[y*w*4:][:w*4], src[y*w*4:][:w*4], -1)
			}
		}
	})
}

func TestSmallPressureCache(t *testing.T) {
	s := newSystem()
	s.EnableGlyphHints()
	s.ColorAtlas = scene.NewAtlas(4, 512, 512)
	h := s.labels.(*labelCache)
	c := &h.color
	c.burst = true
	c.entries = make(map[glyphKey]savedPhase)
	c.pixels = make([]byte, 0, 1<<20)
	r := rand.New(rand.NewPCG(123, 735))
	f := &Font{Size: 48, thin: true}
	for z := range 4 {
		w := 43 + z*2
		image := make([]byte, w*4)
		for j := range image {
			image[j] = byte(r.Uint32())
		}
		row := shiftedReference(image, w, 0)
		b := bitmap{subpixel: true, w: w, h: 51, pix: bytes.Repeat(row, 51), top: 7}
		k := glyphKey{font: f, id: uint32(12 + z), scale: 256, subpixel: true, subX: uint8(2 * (z % 3))}
		c.record(k, 1, b)
		delta := -1
		if k.subX == 4 {
			delta = 1
		}
		k.subX = uint8(int(k.subX) - 2*delta)
		b.w++
		row = shiftedReference(image, b.w, delta)
		b.pix = bytes.Repeat(row, 51)
		c.record(k, 1, b)
		if c.entries[k].shift != int8(delta) {
			t.Fatalf("no match %s", *pressure)
		}
		g, ok := h.restore(s, k, 1)
		if !ok || !g.OK {
			t.Fatal("missing")
		}
		for y := range b.h {
			at := ((int(g.Y)+y)*s.ColorAtlas.W + int(g.X)) * 4
			if !bytes.Equal(s.ColorAtlas.Pix[at:][:b.w*4], row) {
				t.Fatal("different")
			}
		}
	}
}

'@ | Set-Content "$tmp/width-test.go"
    $ov[(Join-Path (Split-Path $file) 'phase_width_test.go')] = "$tmp/width-test.go"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/pressure.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/pressure.json" -tags mygo_danmaku_render -c -o "$tmp/pressure.exe" .
    if ($LASTEXITCODE) { throw 'Cannot build pressure variants' }
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/pressure.json" -c -o "$tmp/pressure-text.exe" github.com/egoist/mygo/internal/text
    if ($LASTEXITCODE) { throw 'Cannot build pressure test' }
    $order = @('previous','packed','head')
    foreach ($arm in $order) {
        & "$tmp/pressure-text.exe" '-test.run' '^Test(ShiftCoverage|SmallPressureCache|PressurePacking)' "-pressure=$arm"
        if ($LASTEXITCODE) { throw "Failed shifted bitmap coverage $arm" }
        Write-Output "Retention, $arm"
        $flags = @('-test.run', '^TestDanmakuPlaybackHeap$/OpeningFullHD$', '-test.v')
        if ($arm -eq 'head') { & "$tmp/head.exe" @flags }
        else { & "$tmp/pressure.exe" @flags "-pressure=$arm" }
        if ($LASTEXITCODE) { throw "Failed retained heap comparison $arm" }
    }
    $reference = $null
    $denseCounts = $null
    foreach ($pair in 1..9) {
        foreach ($arm in $order) {
            Write-Output "Pressure $pair, $arm"
            $flags = @('-test.run','^$','-test.bench','^BenchmarkNativeCommentReplay(FullHD)?$/Opening/CJK$','-test.benchtime=1x','-test.benchmem')
            if ($arm -eq 'head') { $lines = & "$tmp/head.exe" @flags }
            else { $lines = & "$tmp/pressure.exe" @flags "-pressure=$arm" }
            $lines
            if ($LASTEXITCODE) { throw "Failed playback under atlas pressure $arm" }
            $tallies = @($lines | Where-Object { $_ -match 'frame-counts=' } | ForEach-Object { $_ -replace '^.*frame-counts=', '' })
            if ($null -eq $reference) { $reference = $tallies -join '|' }
            if ($tallies.Count -ne 2 -or ($tallies -join '|') -cne $reference) {
                throw "Different playback counts in $arm, pair $pair"
            }
            $dense = @('-test.run','^$','-test.bench','^BenchmarkNativeCommentReplay$/Dense/CJK$','-test.benchtime=1x','-test.benchmem')
            if ($arm -eq 'head') { $lines = & "$tmp/head.exe" @dense }
            else { $lines = & "$tmp/pressure.exe" @dense "-pressure=$arm" }
            $lines
            if ($LASTEXITCODE) { throw "Failed dense replay under atlas pressure $arm" }
            $tallies = @($lines | Where-Object { $_ -match 'frame-counts=' } | ForEach-Object { $_ -replace '^.*frame-counts=', '' })
            if ($null -eq $denseCounts) { $denseCounts = $tallies -join '|' }
            if ($tallies.Count -ne 1 -or ($tallies -join '|') -cne $denseCounts) {
                throw "Different dense counts in $arm, pair $pair"
            }
        }
        $order = @($order[1], $order[2], $order[0])
    }
    foreach ($round in 1..$Rounds) {
        $order = if ($round % 2) { 'base','head' } else { 'head','base' }
        foreach ($arm in $order) {
            Write-Output "Round $round, $arm"
            $lines = & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' $playback '-test.benchtime=1x' '-test.benchmem'
            $lines
            if ($LASTEXITCODE) { throw "Failed replay $arm" }
            $counts = @($lines | Where-Object { $_ -match 'frame-counts=|subtitle-layout=' } |
                ForEach-Object { $_ -replace '^.*(frame-counts=|subtitle-layout=)', '$1' })
            if ($null -eq $expected) { $expected = $counts -join '|' }
            if ($counts.Count -ne $checks -or ($counts -join '|') -cne $expected) {
                throw "Different per-frame counts or subtitle glyphs in $arm, round $round"
            }
            if ($FullHD) {
                $burst = @($lines | Where-Object { $_ -match 'burst-layout=' } | ForEach-Object { $_ -replace '^.*burst-layout=', '' })
                if ($null -eq $layouts) { $layouts = $burst -join '|' }
                if ($burst.Count -ne 2 -or ($burst -join '|') -cne $layouts) {
                    throw "Different layouts for 15,000 comments after restoring NG in $arm"
                }
            }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^Benchmark(CommentRequest|AnonymousCommentRequest|NativeCommentRebuild)$' '-test.benchtime=300ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed rebuild $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^Benchmark(CommentLoad|CommentPreparation|CommentMetadata)$' '-test.benchtime=250ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed comment preparation $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^Benchmark(DanmakuLanes|DanmakuSeekLanes|DanmakuLyrics)$' '-test.benchtime=180ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed lane comparison $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkDanmakuFrame/(Moving|Unique|Long|Paused|Seek|ColdSeek)$' '-test.benchtime=250ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed overlay $arm" }
            & "$tmp/gpu-$arm.exe" '-test.run' '^TestGlyphRun' '-test.bench' '^BenchmarkClippedGlyph(Runs|Start)$' '-test.benchtime=300ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed glyph instance check $arm" }
        }
    }
    Write-Output 'Per-frame active and glyph counts and fixed subtitle layouts match.'
    if ($FullHD) { Write-Output 'All 15,000 restored layouts match for repeated and distinct text.' }
    if ($RenderD3D11) {
        if ($FullHD) {
            # Keep forced collections out of the time measurements.
            foreach ($pair in 1..([Math]::Min($Rounds, 3))) {
                $order = if ($pair % 2) { 'base','head' } else { 'head','base' }
                foreach ($arm in $order) {
                    Write-Output "Heap comparison $pair, $arm"
                    & "$tmp/$arm.exe" '-test.run' '^TestDanmakuPlaybackHeap$' '-test.v'
                    if ($LASTEXITCODE) { throw "Failed offscreen heap sample $arm" }
                }
            }
        }
        $draw = '^TestDanmakuD3D11$/^(Normal|Opening|Dense)$'
        $scenes = 3
        if ($FullHD) {
            $draw = '^TestDanmakuD3D11$'
            $scenes = 5
        }
        # Alternate up to three unmodified runs on the same device.
        # Each draw also synchronizes a full offscreen readback. Exclude
        # the three fixed-order runs from the timing comparison.
        $sequence = @('base','head')
        if ($Rounds -ge 2) { $sequence += 'head-2','base-2' }
        if ($Rounds -ge 3) { $sequence += 'base-3','head-3' }
        $sequence += 'ordered-base','repeat','ordered-head'
        $frames = @{}
        foreach ($arm in $sequence) {
            Write-Output "Direct3D comparison, $arm"
            $exe = if ($arm -eq 'repeat') { 'ordered-base' } else { $arm -replace '-[23]$', '' }
            $lines = & "$tmp/$exe.exe" '-test.run' $draw '-test.v'
            $lines
            if ($LASTEXITCODE) { throw "Failed D3D11 rendering $arm" }
            $frames[$arm] = @($lines | Where-Object { $_ -match 'digest=' } | ForEach-Object { $_ -replace '^.*D3D11 ', '' })
        }
        $sources = ($frames.base -replace ' digest=.*$', '') -join '|'
        foreach ($arm in $frames.Keys) {
            if ($frames[$arm].Count -ne (6 * $scenes) -or $sources -cne (($frames[$arm] -replace ' digest=.*$', '') -join '|')) {
                throw "Different glyph positions, styles, texels or counts in $arm"
            }
        }
        if (($frames['ordered-base'] -join '|') -cne ($frames.repeat -join '|')) {
            throw 'The reference D3D11 readbacks were not repeatable'
        }
        if (($frames['ordered-base'] -join '|') -cne ($frames['ordered-head'] -join '|')) {
            throw 'Different D3D11 readbacks with the same atlas tie order'
        }
        Write-Output "All $(301 * $scenes) D3D11 frames match in glyphs and texels in both modes and in every BGRA byte with stable atlas ties."
    }
} finally {
    Pop-Location
    $env:GOMAXPROCS, $env:CGO_ENABLED = $oldProcs, $oldCGO
    if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force }
}
