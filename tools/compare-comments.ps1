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
        '^Benchmark(NativeCommentReplay(FullHD)?|NativeCommentLimit|DanmakuPreparedStart)$'
    } else {
        '^Benchmark(NativeCommentReplay|DanmakuPreparedStart)$'
    }
    $layouts = $null
    # Verify memory-bounded alternatives when the evicted subpixel
    # images exceed the existing cache. Empty bytes are never inferred.
    $file = (Resolve-Path 'dependencies/mygo/internal/text/label_phases.go').Path
    $src = Get-Content $file -Raw
$src=$src.Replace('import "github.com/egoist/mygo/internal/scene"','import("bytes";"encoding/binary";"flag";"github.com/egoist/mygo/internal/scene");var phasePolicy=flag.String("cachePolicy","live","")')
$src=$src.Replace('type phaseCache struct {','type phaseCache struct { burst bool; shifts map[glyphKey]verifiedShift;')
$src=$src.Replace('type savedPhase struct {','type savedPhase struct {source uint16;delta int8;')
$src=$src.Replace('savedPhase{e.GlyphImage, e.scale, len(c.pixels)}','savedPhase{image:e.GlyphImage,scale:e.scale,offset:len(c.pixels)}')
$src=$src.Replace('if h.color.entries != nil &&','if (h.color.entries != nil || h.color.shifts!=nil) &&')
$src=$src.Replace('const maxBytes = 4 << 20',@'
const maxBytes = 4 << 20
    if color && outlined && n<=4096 && total>maxBytes {
        if *phasePolicy=="live" {c.saveShifts(s,a);return}
        if !c.burst || s.frame-c.frame>8 {
            *c=phaseCache{frame:s.frame,burst:true}
            return
        }
        c.frame=s.frame
        if c.entries==nil {
            size:=maxBytes
            switch *phasePolicy{
            case "small","one":size=1<<20
            case "two":size=2<<20
            }
            c.entries=make(map[glyphKey]savedPhase,512)
            c.pixels=make([]byte,0,size)
        }
        return
    }
    c.burst=false
    c.shifts=nil
'@)
$src=$src.Substring(0,$src.IndexOf('old, ok := c.entries[k]'))+@'
var g GlyphImage
    var pixels []byte
    if old, ok:=c.entries[k];ok&&old.scale==scale {
        g=old.image
        pixels = c.pixels[old.offset:][:int(g.W)*int(g.H)*a.BPP]
    }
    if !g.OK {return GlyphImage{},false}
'@ + [Environment]::NewLine + $src.Substring($src.IndexOf('x, y, fit := s.alloc(color'))
$src=$src.Replace('c.pixels[old.offset:], int(g.W)*a.BPP)','pixels, int(g.W)*a.BPP)')
$src=$src.Replace('pixels = c.pixels[old.offset:][:int(g.W)*int(g.H)*a.BPP]',@'
if old.source==0 {
        pixels = c.pixels[old.offset:][:int(g.W)*int(g.H)*a.BPP]
    }else{
       n:=int(g.W)*4*int(g.H)
       if cap(h.stroke)<n{h.stroke=make([]byte,n)}
       pixels=h.stroke[:n]
       pitch:=int(old.source)*4
       for j:=range int(g.H){
           shiftedRow(pixels[j*int(g.W)*4:][:int(g.W)*4],c.pixels[old.offset+j*pitch:][:pitch],int(old.delta))
       }
    }
'@)
$src=$src.Replace('if !g.OK {','if !g.OK && color && c.shifts!=nil{g,pixels=h.restoreShift(s,k,scale)}; if !g.OK {')
$src=$src.Replace('return s.engine().glyph(key.font, key.id, scale, dx, key.shade, key.subpixel && key.stroke == 0)',@'
b:=s.engine().glyph(key.font, key.id, scale, dx, key.shade, key.subpixel && key.stroke == 0)
    if h.color.burst {h.color.record(key,scale,b)}
    return b
'@)
    $src+=@'

// A phase that was verified to be an exact channel shift of a glyph
// kept in the atlas. Do not depend on a particular rasterizer, gamma,
// font, grid fit or RGB ordering.
type verifiedShift struct {
    image GlyphImage
    from *atlasEntry
    phase uint8
    delta int8
}

func (c *phaseCache) saveShifts(s *System,a *scene.Atlas) {
    clear(c.entries)
    c.pixels=nil
    c.frame=s.frame
    if c.shifts==nil {c.shifts=make(map[glyphKey]verifiedShift)}
    clear(c.shifts)
    for k,e:=range s.glyphs {
        if !e.OK||!e.Subpixel||e.used==s.frame||s.frame-e.used>4||k.subX>=6||e.W>256||e.H>256 {continue}
        srcKey:=k
        for _,d:=range []int{-2,2,-4,4}{
            srcKey.subX=uint8(int(k.subX)+d)
            if srcKey.subX>=6 {continue}
            q:=s.glyphs[srcKey]
            if q==nil || !q.OK || !q.Subpixel || q.scale!=e.scale || q.used!=s.frame || q.H!=e.H || q.Top!=e.Top {continue}
            delta:=3*int(e.Left-q.Left)+d/2
            if delta < -2 || delta > 2 || delta==0{continue}
            if shiftedAtlas(a,nil,q.GlyphImage,e.GlyphImage,delta){
                c.shifts[k]=verifiedShift{e.GlyphImage,q,srcKey.subX,int8(delta)}
                break
            }
        }
    }
}

func (h *labelCache) restoreShift(s *System,k glyphKey,scale float32) (GlyphImage,[]byte){
    old,ok:=h.color.shifts[k]
    if ok&&old.from.scale==scale {
        k.subX=old.phase
        if s.glyphs[k]==old.from{
            g:=old.image
            n:=int(g.W)*int(g.H)*4
            if cap(h.stroke)<n {h.stroke=make([]byte,n)}
            pix:=h.stroke[:n]
            shiftedAtlas(s.ColorAtlas,pix,old.from.GlyphImage,g,int(old.delta))
            return g,pix
        }
    }
    return GlyphImage{},nil
}

// With no output, compare to every byte already in the atlas.
func shiftedAtlas(a *scene.Atlas,dst []byte,src,g GlyphImage,delta int)bool{
    var buf [256*4]byte
    n:=int(g.W)*4
    row:=buf[:n]
    for y:=0;y<int(g.H);y++{
        from:=((int(src.Y)+y)*a.W+int(src.X))*4
        if dst!=nil {row=dst[y*n:][:n]}
        shiftedRow(row,a.Pix[from:][:int(src.W)*4],delta)
        if dst==nil {
            off:=((int(g.Y)+y)*a.W+int(g.X))*4
            if !bytes.Equal(row,a.Pix[off:][:n]) {return false}
        }
    }
    return true
}

func shiftedRow(dst,src []byte,delta int) {
    const ones uint64=1<<32|1
    const mask=ones*255
    if delta<0 {
        rgb:=binary.LittleEndian.Uint32(src)<<uint(-delta*8)&0xffffff
        sum:=(rgb&255)+(rgb>>8&255)+(rgb>>16)+1
        binary.LittleEndian.PutUint32(dst,rgb|sum/3<<24)
        dst=dst[4:]
        delta+=3
    }
    shift:=uint(delta*8)
    keep:=ones*(0xffffff>>shift)
    moved:=ones*((1<<shift)-1)
    for len(dst)>=8 && len(src)>=12 {
        a,b:=binary.LittleEndian.Uint64(src),binary.LittleEndian.Uint64(src[4:])
        rgb:=(a>>shift & keep) | (b&moved)<<(24-shift)
        sum:=(rgb&mask)+(rgb>>8&mask)+(rgb>>16&mask)+ones
        mean:=sum*683>>11&mask
        binary.LittleEndian.PutUint64(dst,rgb|mean<<24)
        src,dst=src[8:],dst[8:]
    }
    for len(dst)>0{
        var pair uint64
        if len(src)>0 {
            pair=uint64(binary.LittleEndian.Uint32(src)&0xffffff)
            src=src[4:]
            if len(src)>0 {pair|=uint64(binary.LittleEndian.Uint32(src))<<24}
        }
        rgb:=uint32(pair>>shift)&0xffffff
        sum:=(rgb&255)+(rgb>>8&255)+(rgb>>16)+1
        binary.LittleEndian.PutUint32(dst,rgb|sum/3<<24)
        dst=dst[4:]
    }
}

// On a miss, retain the original exact bitmap in a bounded immutable block.
func (c *phaseCache) record(k glyphKey, scale float32, b bitmap){
    if !c.burst || c.entries==nil || !k.subpixel || k.stroke!=0 || !b.subpixel || b.color || b.w<=0 || b.h<=0 || b.w>256 || b.h>256 || len(b.pix)!=4*b.w*b.h || len(c.entries)>=4096 {return}
    if *phasePolicy=="small" && len(b.pix)>8192{return}
    if _,ok:=c.entries[k];ok{return}
    n:=len(b.pix)
    g:=GlyphImage{OK:true,Subpixel:true,Thin:k.font.thin,W:uint16(b.w),H:uint16(b.h),Left:float32(b.left),Top:float32(b.top)}
    if *phasePolicy=="compact"&&k.subX<6 {
        var tmp [1024]byte
        for _,d:=range []int{-2,2,-4,4}{
            prev:=k
            prev.subX=uint8(int(k.subX)+d)
            if prev.subX>=6 {continue}
            ref,ok:=c.entries[prev]
            if !ok||ref.source!=0||ref.scale!=scale||ref.image.H!=g.H||ref.image.Top!=g.Top {continue}
            delta:=3*int(g.Left-ref.image.Left)+d/2
            if delta < -2 || delta > 2 || delta==0 {continue}
            row:=tmp[:b.w*4]
            stride:=int(ref.image.W)*4
            same:=true
            for i:=range b.h {
                shiftedRow(row,c.pixels[ref.offset+i*stride:][:stride],delta)
                if !bytes.Equal(row,b.pix[i*b.w*4:][:b.w*4]) {same=false;break}
            }
            if same {
                c.entries[k]=savedPhase{image:g,scale:scale,offset:ref.offset,source:ref.image.W,delta:int8(delta)}
                return
            }
        }
    }
    if len(c.pixels)+n>cap(c.pixels) {return}
    c.entries[k]=savedPhase{image:g,scale:scale,offset:len(c.pixels)}
    c.pixels=append(c.pixels,b.pix...)
}

'@
    $src | Set-Content "$tmp/variants.go"
    $ov = @{}
    $ov[$file] = "$tmp/variants.go"
    @'
package text

import (
	"bytes"
	"github.com/egoist/mygo/internal/scene"
	"math/rand/v2"
	"testing"
)

func TestShiftedCoverage(t *testing.T) {
	if *phasePolicy == "previous" {
		return
	}
	rr := rand.New(rand.NewPCG(42, 210))
	s := newSystem()
	s.EnableGlyphHints()
	s.frame = 26
	a := scene.NewAtlas(4, 2048, 2048)
	s.ColorAtlas = a
	h := s.labels.(*labelCache)
	const w = 43
	const height = 47
	f := &Font{Size: 39}
	key := glyphKey{font: f, subpixel: true, scale: 256, id: 9}
	original := make([]byte, 4*w*height)
	for i := 0; i < len(original); i += 4 {
		var v uint32
		for j := range 3 {
			original[i+j] = byte(rr.Uint32())
			v += uint32(original[i+j])
		}
		original[i+3] = byte((v + 1) / 3)
	}
	expected := make([]byte, len(original))
	for y := range height {
		shiftedRow(expected[y*4*w:][:w*4], original[y*4*w:][:w*4], -1)
	}
	put := func(k glyphKey, data []byte, age uint64) {
		x, y, ok := a.Alloc(w, height)
		if !ok {
			t.Fatal("fixture too large")
		}
		a.Put(x, y, w, height, data, w*4)
		s.glyphs[k] = &atlasEntry{GlyphImage: GlyphImage{OK: true, Subpixel: true, W: w, H: height, X: uint16(x), Y: uint16(y)}, scale: 1, used: s.frame - age}
	}
	sk := glyphKey{font: f, subpixel: true, scale: 256, id: 9, stroke: 32}
	s.glyphs[sk] = &atlasEntry{GlyphImage: GlyphImage{OK: true}, scale: 1, used: s.frame}
	put(key, original, 0)
	target := key
	target.subX = 2
	put(target, expected, 1)
	for i := range 540 {
		extra := target
		extra.id += uint32(i) + 1
		put(extra, original, 1)
	}
	if *phasePolicy == "live" {
		s.full[1] = true
		s.MakeRoom()
		if _, ok := h.color.shifts[target]; !ok {
			t.Fatal("no verified bitmap")
		}
	} else {
		h.save(s, a, true)
		s.frame++
		s.glyphs[sk].used = s.frame
		s.glyphs[key].used = s.frame
		h.save(s, a, true)
		if h.color.entries == nil {
			t.Fatal("cache not started")
		}
		h.color.record(key, 1, bitmap{pix: original, w: w, h: height, subpixel: true})
		h.color.record(target, 1, bitmap{pix: bytes.Clone(expected), w: w, h: height, subpixel: true})
		if *phasePolicy == "compact" && h.color.entries[target].source != w {
			t.Fatal("not linked")
		}
		for i := range 700 {
			extra := target
			extra.id += uint32(i) + 1500
			h.color.record(extra, 1, bitmap{pix: original, w: w, h: height, subpixel: true})
		}
		if len(h.color.pixels) > 4<<20 || cap(h.color.pixels) > 4<<20 {
			t.Fatal("over budget")
		}
	}
	if _, ok := h.restore(s, target, 1.001); ok {
		t.Fatal("wrong scale")
	}
	g, ok := h.restore(s, target, 1)
	if !ok || !g.OK || !g.Subpixel || g.W != w || g.H != height || g.Left != 0 {
		t.Fatal("missing bitmap", g, *phasePolicy)
	}
	for i := range height {
		pos := ((int(g.Y)+i)*a.W + int(g.X)) * 4
		if !bytes.Equal(a.Pix[pos:][:w*4], expected[i*w*4:][:w*4]) {
			t.Fatal("changed coverage")
		}
	}
	if *phasePolicy == "live" {
		delete(s.glyphs, key)
		if _, ok := h.restore(s, target, 1); ok {
			t.Fatal("missing source")
		}
	}
	h.expire(s.frame + 9)
	if _, ok := h.restore(s, target, 1); ok {
		t.Fatal("retained early glyphs")
	}
}

'@ | Set-Content "$tmp/check_test.go"
    $ov[(Join-Path (Split-Path $file) 'verified_cache_test.go')]="$tmp/check_test.go"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/variants.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/variants.json" -tags mygo_danmaku_render -c -o "$tmp/variants.exe" .
    if ($LASTEXITCODE) { throw 'Cannot build cache studies' }
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/variants.json" -c -o "$tmp/text-variants.exe" github.com/egoist/mygo/internal/text
    if ($LASTEXITCODE) { throw 'Cannot build cache coverage' }
    $order = @('previous','live','one','two','four','compact','small')
    foreach ($arm in $order) {
        & "$tmp/text-variants.exe" '-test.run' '^Test(Shifted|Stroke|Restore|Evicted|GlyphHints|Label)' "-cachePolicy=$arm"
        if ($LASTEXITCODE) { throw "Failed cache coverage $arm" }
    }
    foreach ($pair in 1..7) {
        foreach ($arm in $order) {
            Write-Output "Variant $pair, $arm"
            $flags = @('-test.run','^$','-test.bench','^BenchmarkNativeCommentReplay(FullHD)?$/Opening/CJK$','-test.benchtime=1x','-test.benchmem')
            if ($arm -eq 'previous') {
                & "$tmp/head.exe" @flags
            } else {
                & "$tmp/variants.exe" @flags "-cachePolicy=$arm"
            }
            if ($LASTEXITCODE) { throw "Failed 1080p replay $arm" }
        }
        $order = @($order[3..6]) + @($order[0..2])
    }

    foreach ($round in 1..$Rounds) {
        $order = if ($round % 2) { 'base','head' } else { 'head','base' }
        foreach ($arm in $order) {
            Write-Output "Round $round, $arm"
            $lines = & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' $playback '-test.benchtime=1x' '-test.benchmem'
            $lines
            if ($LASTEXITCODE) { throw "Failed replay $arm" }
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
    if ($FullHD) { Write-Output 'All 15,000 restored layouts match for repeated and distinct text.' }
    if ($RenderD3D11) {
        $draw = '^TestDanmakuD3D11$/^(Normal|Opening|Dense)$'
        $scenes = 3
        if ($FullHD) {
            $draw = '^TestDanmakuD3D11$'
            $scenes = 4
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
