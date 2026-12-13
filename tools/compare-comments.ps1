# Run from this checkout with the reference commit available in Git.
# All comment responses and video frames are synthetic. No login, network
# playback or installed app is required. On Windows, -RenderD3D11 also
# draws the full sequences in a hidden window, using WARP if necessary.
# -FullHD repeats the player scenarios at 1920x1080, tests 15,000
# simultaneous comments and replays a 12-second stream of CJK text.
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
    if ($images.base.Count -ne 60 -or ($images.base -join '|') -cne ($images.head -join '|')) {
        $images.base
        $images.head
        throw 'Different danmaku sequence'
    }
    Write-Output 'All 60 frame hashes and active counts match.'

    $playback = if ($FullHD) {
        '^Benchmark(NativeCommentReplay(FullHD)?|NativeCommentLimit|DanmakuPreparedStart|DanmakuSubtitles)$'
    } else {
        '^Benchmark(NativeCommentReplay|DanmakuPreparedStart|DanmakuSubtitles)$'
    }
    $layouts = $null
    $expected = $null
    $checks = if ($FullHD) { 20 } else { 11 }
    # Vary just the comparison of four coverage samples at one distance.
    $srcPath=(Resolve-Path 'dependencies/mygo/internal/text/stroke.go').Path
    $testPath=(Resolve-Path 'dependencies/mygo/internal/text/stroke_test.go').Path
    $source=(Get-Content $srcPath -Raw).Replace("`r`n","`n")
    $start=$source.IndexOf('func strokeLevel(')
    $end=$source.IndexOf('const strokeWordRows',$start)
    $hot=@'
func BenchmarkHotStrokes(b *testing.B) {
	s := New()
	defer s.CloseEngine()
	for _, height := range []int{360, 540, 720, 1080, 1440, 2160} {
		style := Style{Family: "Arial", Size: float32(height) * 26 / 360, Weight: 700, Lang: "ja", LineHeight: 1.15}
		l := s.Layout(Params{Text: "弾幕テスト漢字あ日様野良猫！abc#0123456", Style: style})
		var images []bitmap
		for _, g := range l.Lines[0].Glyphs {
			bm := s.engine().glyph(g.Font, g.ID, 1, 0, 0, false)
			if bm.w > 0 && bm.h > 0 {
				bm.pix = bytes.Clone(bm.pix)
				images = append(images, bm)
			}
		}
		if len(images) == 0 {
			b.Skip("no system glyphs available")
		}
		radius := float32(strokeKey(2*float32(height)/280)) / 32
		b.Run(fmt.Sprint(height), func(b *testing.B) {
			i := 0
			var k strokeKernel
			var pool labelCache
			for b.Loop() {
				m := images[i%len(images)]
				pad := strokePad(radius)
				w, h := m.w+pad*2, m.h+pad*2
				var small [64 * 64]byte
				buf := small[:]
				if size := (w + 2*pad) * (h + 2*pad); size > len(buf) {
					buf = pool.strokeSpace(size + w*h)
				}
				k.outline(m, radius, buf)
				i++
			}
		})
	}
}
'@
    ((Get-Content $testPath -Raw)+"`n"+$hot) | Set-Content "$tmp/levels_test.go"
    $modes=@{ original = $source.Substring($start,$end-$start) }
    $modes['final32']=@'
func strokeLevel(ring []strokeOffset, cov []byte, i int, center byte) byte {
	var level uint32
	for _, p := range ring {
		if level >= uint32(p.limit) {
			break
		}
		a, b := int(p.a), int(p.b)
		if center == 0 {
			c := max(cov[i+a], cov[i-a], cov[i+b], cov[i-b])
			level = max(level, uint32(p.curve[0][c]))
		} else {
			c := min(cov[i+a], cov[i-a], cov[i+b], cov[i-b])
			level = max(level, uint32(p.curve[1][c]))
		}
	}
	return byte(level)
}
'@
    $modes['sorted']=@'
func topStroke(a, b int) int { gap := a - b; return a - (gap & (gap >> 8)) }
func lowStroke(a, b int) int { gap := a - b; return b + (gap & (gap >> 8)) }

func strokeLevel(ring []strokeOffset, cov []byte, i int, center byte) byte {
	var level int
	for _, p := range ring {
		if level >= int(p.limit) {
			break
		}
		a, b := int(p.a), int(p.b)
		x, y, z, q := int(cov[i+a]), int(cov[i+b]), int(cov[i-a]), int(cov[i-b])

		if center == 0 {
			c := topStroke(topStroke(x, y), topStroke(z, q))
			level = max(level, int(p.curve[0][byte(c)]))
		} else {
			c := lowStroke(lowStroke(x, y), lowStroke(z, q))
			level = max(level, int(p.curve[1][byte(c)]))
		}
	}
	return byte(level)
}
'@
    $modes['swizzle']=@'
func topStroke(a, b int) int { gap := a - b; return a - (gap & (gap >> 8)) }

func strokeLevel(ring []strokeOffset, cov []byte, i int, center byte) byte {
	var level int
	for _, p := range ring {
		if level >= int(p.limit) {
			break
		}
		a, b := int(p.a), int(p.b)
		x, y, z, q := int(cov[i+a]), int(cov[i-a]), int(cov[i+b]), int(cov[i-b])

		u := int(center)
		c := topStroke(topStroke(x^u, y^u), topStroke(z^u, q^u))
		level = max(level, int(p.curve[center&1][byte(c)^center]))
	}
	return byte(level)
}
'@

    $order=@('original','final32','sorted','swizzle')
    foreach ($arm in $order) {
        $ov=@{}
        $ov[$testPath]="$tmp/levels_test.go"
        ($source.Substring(0,$start)+$modes[$arm]+"`n"+$source.Substring($end)) | Set-Content "$tmp/level-$arm.go"
        $ov[$srcPath]="$tmp/level-$arm.go"
        @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/level-$arm.json"
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/level-$arm.json" -c -o "$tmp/level-$arm.exe" github.com/egoist/mygo/internal/text
        if ($LASTEXITCODE) { throw "Cannot build coverage check $arm" }
        & "$tmp/level-$arm.exe" '-test.run' '^TestStroke'
        if ($LASTEXITCODE) { throw "Changed coverage in $arm" }
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/level-$arm.json" -tags mygo_danmaku_render -c -o "$tmp/app-$arm.exe" .
        if ($LASTEXITCODE) { throw "Cannot build app $arm" }
    }
    $ref=$null
    foreach ($pair in 1..7) {
        foreach ($arm in $order) {
            Write-Output "Level $pair, $arm"
            & "$tmp/level-$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkHotStrokes$' '-test.benchtime=240ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Cannot measure $arm" }
            $lines = & "$tmp/app-$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplayFullHD$/(Dense|Opening)$/CJK$' '-test.benchtime=1x' '-test.benchmem'
            $lines
            if ($LASTEXITCODE) { throw "Cannot time playback $arm" }
            $counts = @($lines | Where-Object { $_ -match 'frame-counts=' } | ForEach-Object { $_ -replace '^.*frame-counts=', '' })
            if ($null -eq $ref) { $ref = $counts -join '|' }
            if ($counts.Count -ne 2 -or ($counts -join '|') -cne $ref) { throw "Coverage comparison changed in $arm" }
        }
        $order=@($order[1..($order.Count-1)])+@($order[0])
    }
    # Compare the lifetime of overflow samples after the first set
    # of comments has left the screen, with no change to the byte cap.
    $path=(Resolve-Path 'dependencies/mygo/internal/text/label_phases.go').Path
    $src=(Get-Content $path -Raw).Replace("`r`n","`n")
    $src=$src.Replace(('package text').Replace("`r`n","`n"), @'
package text; import "flag"
'@)
    $src=$src.Replace(('type phaseCache struct {').Replace("`r`n","`n"), @'
var strategy=flag.String("lifetime","","")
type phaseCache struct { sampledAt uint64;lookups,hits int;cold bool;
'@)
    $src=$src.Replace(('if total > phaseBytes || frequentOutlines {').Replace("`r`n","`n"), @'
if *strategy=="recent" && !color {
 frequentOutlines=false
 if total>phaseBytes{*c=phaseCache{};return}
}
if *strategy=="early" && !color && len(a.Pix)>=phaseBytes && total>phaseBytes/4 {
 frequentOutlines=true
}
if total > phaseBytes || frequentOutlines {
'@)
    $src=$src.Replace(('old, ok := c.entries[k]').Replace("`r`n","`n"), @'
old, ok := c.entries[k]
 if c.burst&&c.entries!=nil{c.lookups++;if ok&&old.scale==scale{c.hits++}}
'@)
    $src=$src.Replace(('c.pixels = make([]byte, 0, phaseBytes)').Replace("`r`n","`n"), @'
c.pixels = make([]byte, 0, phaseBytes)
 c.sampledAt=s.frame
 }else{c.cycle(s.frame,color)
'@)
    $extra=@'

func(c *phaseCache)cycle(frame uint64,color bool){
 if *strategy=="trace" {println("history",frame,color,c.lookups,c.hits,len(c.entries),len(c.pixels),c.sampledAt);c.lookups,c.hits=0,0;return}
 use:=len(c.entries)>=3072||len(c.pixels)>=phaseBytes*3/4
 ratio,minAge:=50,uint64(96)
 switch *strategy {
 case "same","early","recent":return
 case "fast": minAge=64;ratio=33
 case "late": minAge=128
 case "earlier":minAge=96;ratio=67
 case "mask": if color{return}
 case "color": if !color{return}
 }
 cold:=use&&c.lookups>=64&&c.hits*100<c.lookups*ratio
 due:=cold&&c.cold&&frame-c.sampledAt>=minAge
 if *strategy=="fixed" {due=frame-c.sampledAt>=120}
 if due{
 clear(c.entries);c.pixels=c.pixels[:0];c.sampledAt=frame;cold=false
 }
 c.cold=cold
 c.lookups,c.hits=0,0
}

'@
    ($src+"`n"+$extra) | Set-Content "$tmp/lifetime.go"
    $ov=@{}
    $ov[$path]="$tmp/lifetime.go"
    # Compare only verified, byte-identical outlines at other fractional positions.
    $path=(Resolve-Path 'dependencies/mygo/internal/text/label_stroke.go').Path
    $src=(Get-Content $path -Raw).Replace("`r`n","`n")
    $src=$src.Replace(('package text').Replace("`r`n","`n"), @'
package text; import "bytes"
'@)
    $src=$src.Replace(('c.entries[k] = savedPhase{image: g, scale: scale, offset: uint32(len(c.pixels)), packedStroke: true}').Replace("`r`n","`n"), @'
if (*strategy=="same"||*strategy=="pair") && k.subpixel && k.subX<6 && k.subX%3!=0 {
 alt:=k
 if k.subX%3==1 {alt.subX++}else{alt.subX--}
 if other,ok:=c.entries[alt];ok&&other.packedStroke&&other.scale==scale&&other.image.W==g.W&&other.image.H==g.H {
  data:=c.pixels[len(c.pixels):][:n]
  old:=c.pixels[other.offset:]
  if len(old)>=n&&bytes.Equal(data,old[:n]){
   c.entries[k]=savedPhase{image:g,scale:scale,packedStroke:true,offset:other.offset}
   return
  }
 }
}
c.entries[k] = savedPhase{image: g, scale: scale, offset: uint32(len(c.pixels)), packedStroke: true}
'@)
    $src | Set-Content "$tmp/twin.go"
    $ov[$path]="$tmp/twin.go"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/lifetime.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/lifetime.json" -tags mygo_danmaku_render -c -o "$tmp/lifetime.exe" .
    if ($LASTEXITCODE) { throw 'Cannot build the lifetime trial' }
    & "$tmp/lifetime.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentSustained$' '-test.benchtime=1x' '-lifetime=trace'
    if ($LASTEXITCODE) { throw 'Cannot collect sample use' }
    $order=@('head','recent','early')
    $ref=$null
    foreach ($pair in 1..7) {
        foreach ($arm in $order) {
            Write-Output "Guard $pair, $arm"
            $flags=@('-test.run','^$','-test.bench','^BenchmarkNativeCommentReplay(FullHD)?$/(Dense|Opening)$/CJK$','-test.benchtime=1x','-test.benchmem')
            if ($arm -eq 'head') { $lines = & "$tmp/head.exe" @flags }
            else { $lines = & "$tmp/lifetime.exe" @flags "-lifetime=$arm" }
            $lines
            if ($LASTEXITCODE) { throw "Cannot time outline pressure $arm" }
            $counts = @($lines | Where-Object { $_ -match 'frame-counts=' } | ForEach-Object { $_ -replace '^.*frame-counts=', '' })
            if ($null -eq $ref) { $ref = $counts -join '|' }
            if ($counts.Count -ne 4 -or ($counts -join '|') -cne $ref) { throw "Different comment counts in $arm" }
        }
        $order=@($order[1..2])+@($order[0])
    }
    $order=@('head','regular','fast','late','earlier','fixed','mask','same','pair')
    $ref=$null
    foreach ($pair in 1..7) {
        foreach ($arm in $order) {
            Write-Output "Lifetime $pair, $arm"
            $flags=@('-test.run','^$','-test.bench','^Benchmark(NativeCommentReplay(FullHD)?|NativeCommentSustained)$/(720p|1080p|Opening)$/(Dense|CJK)$','-test.benchtime=1x','-test.benchmem')
            if ($arm -eq 'head') { $lines = & "$tmp/head.exe" @flags }
            else { $lines = & "$tmp/lifetime.exe" @flags "-lifetime=$arm" }
            $lines
            if ($LASTEXITCODE) { throw "Cannot time lifetime policy $arm" }
            $counts = @($lines | Where-Object { $_ -match 'frame-counts=' } | ForEach-Object { $_ -replace '^.*frame-counts=', '' })
            if ($null -eq $ref) { $ref = $counts -join '|' }
            if ($counts.Count -ne 4 -or ($counts -join '|') -cne $ref) { throw "Lifetime playback changed in $arm" }
        }
        $order=@($order[2..8])+@($order[0..1])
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
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^Benchmark(CommentRequest|AnonymousCommentRequest|CommentResponse|NativeCommentRebuild)$' '-test.benchtime=300ms' '-test.benchmem'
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
    if ($FullHD) {
        Write-Output 'All 15,000 restored layouts match for repeated and distinct text.'
        $expected = $null
        foreach ($pair in 1..([Math]::Min($Rounds, 3))) {
            $order = if ($pair % 2) { 'base','head' } else { 'head','base' }
            foreach ($arm in $order) {
                Write-Output "Sustained $pair, $arm"
                $lines = & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentSustained$' '-test.benchtime=1x' '-test.benchmem'
                $lines
                if ($LASTEXITCODE) { throw "Failed sustained replay $arm" }
                $counts = @($lines | Where-Object { $_ -match 'frame-counts=' } | ForEach-Object { $_ -replace '^.*frame-counts=', '' })
                if ($null -eq $expected) { $expected = $counts -join '|' }
                if ($counts.Count -ne 2 -or ($counts -join '|') -cne $expected) {
                    throw "Different sustained playback in $arm, pair $pair"
                }
            }
        }
        Write-Output 'Per-frame counts match through 12 seconds of dense CJK playback.'
    }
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
            $scenes = 6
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
