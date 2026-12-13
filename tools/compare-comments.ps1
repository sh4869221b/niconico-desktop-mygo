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
    # Compare requests against the last version before retaining input blocks.
    $preBlocks = '5cc324e78372cd9636a55160cf48a1bd7c6d0a29'
    New-Item -ItemType Directory "$tmp/previous" -Force | Out-Null
    git archive -o "$tmp/previous.tar" $preBlocks
    if ($LASTEXITCODE) { throw 'Cannot export the previous reader' }
    tar -xf "$tmp/previous.tar" -C "$tmp/previous"
    if ($LASTEXITCODE) { throw 'Cannot unpack the previous reader' }
    Copy-Item native_danmaku_pipeline_bench_test.go "$tmp/previous/"
    Push-Location "$tmp/previous"
    try {
        go test -mod=readonly -buildvcs=false -tags mygo_danmaku_render -c -o "$tmp/previous.exe" .
        if ($LASTEXITCODE) { throw 'Cannot build the previous reader' }
    } finally {
        Pop-Location
    }
    foreach ($pair in 1..9) {
        $order = if ($pair % 2) { 'previous','head' } else { 'head','previous' }
        foreach ($arm in $order) {
            Write-Output "Transport $pair, $arm"
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^Benchmark(CommentRequest|AnonymousCommentRequest|CommentResponse)$' '-test.benchtime=300ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed input check for $arm" }
        }
    }
    # Extra diagnostic builds from the same revision and fixtures.
    $raw=@{}
    foreach ($file in 'label_phases.go','label_subpixel.go') {
        $path = (Resolve-Path "dependencies/mygo/internal/text/$file").Path
        $raw[$path] = "$tmp/previous/dependencies/mygo/internal/text/$file"
    }
    @{Replace=$raw} | ConvertTo-Json | Set-Content "$tmp/raw.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/raw.json" -tags mygo_danmaku_render -c -o "$tmp/raw.exe" .
    if ($LASTEXITCODE) { throw 'Cannot build uncompressed control' }
    $ov=@{}
    $path=(Resolve-Path 'dependencies/mygo/internal/text/label_phases.go').Path
    $src=(Get-Content $path -Raw).Replace("`r`n","`n")
    $src=$src.Replace(('package text').Replace("`r`n","`n"), @'
package text; import "flag"
'@)
    $src=$src.Replace(('type phaseCache struct {').Replace("`r`n","`n"), @'
var study=flag.String("phaseStudy","","")
type phaseCache struct {started uint64; tries, hits int;
'@)
    $src=$src.Replace(('old, ok := c.entries[k]').Replace("`r`n","`n"), @'
old, ok := c.entries[k];if *study=="trace" { c.tries++;if ok && old.scale==scale {c.hits++} }
'@)
    $src=$src.Replace(('if !outlined || n == 0').Replace("`r`n","`n"), @'
if *study=="trace" {println("slots",s.frame,a.BPP,len(a.Pix),n,total,c.tries,c.hits,len(c.entries),len(c.pixels),c.burst);c.tries,c.hits=0,0}
 if !outlined || n == 0
'@)
    $src=$src.Replace(('if !color || !c.burst || s.frame-c.frame > 8 {').Replace("`r`n","`n"), @'
if (!color && *study!="mask") || !c.burst || s.frame-c.frame > 8 {
'@)
    $src=$src.Replace(('burst: color').Replace("`r`n","`n"), @'
burst: color||*study=="mask"
'@)
    $src=$src.Replace(('if c.entries == nil {
			c.entries').Replace("`r`n","`n"), @'
if color {
   var age uint64
   switch *study{ case "eight":age=8;case "twenty":age=20; case "sixty":age=60 }
   if age>0 && s.frame-c.started>=age {clear(c.entries);c.pixels=c.pixels[:0];c.started=s.frame}
 }
 if c.entries == nil {
 c.entries
'@)
    $src | Set-Content "$tmp/depth-label_phases.go"
    $ov[$path]="$tmp/depth-label_phases.go"
    $path=(Resolve-Path 'dependencies/mygo/internal/text/raster.go').Path
    $src=(Get-Content $path -Raw).Replace("`r`n","`n")
    $src=$src.Replace(('s.MaskAtlas.Put(x, y, mask.w, mask.h, mask.pix, mask.w)').Replace("`r`n","`n"), @'
if p, ok:=s.labels.(*labelCache);ok&&*study=="mask"&&p.mask.burst&&p.mask.entries!=nil {
 c:=&p.mask
 size:=mask.w*mask.h
 if len(c.entries)<4096 && len(c.pixels)+size<=cap(c.pixels) {
   if _,ok:=c.entries[key];!ok {
    c.entries[key]=savedPhase{scale:scale,offset:uint32(len(c.pixels)),image:GlyphImage{OK:true,W:uint16(mask.w),H:uint16(mask.h),Left:float32(mask.left),Top:float32(mask.top)}}
    c.pixels=append(c.pixels,mask.pix[:size]...)
   }
 }
}
s.MaskAtlas.Put(x,y,mask.w,mask.h,mask.pix,mask.w)
'@)
    $src | Set-Content "$tmp/depth-raster.go"
    $ov[$path]="$tmp/depth-raster.go"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/depth.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/depth.json" -tags mygo_danmaku_render -c -o "$tmp/depth.exe" .
    if ($LASTEXITCODE) { throw 'Cannot build occupancy test' }
    foreach ($kind in 'Replay','ReplayFullHD') {
        $case='^BenchmarkNativeComment'+$kind+'$/Dense$/CJK$'
        Write-Output "Trace $kind"
        & "$tmp/depth.exe" '-test.run' '^$' '-test.bench' $case '-test.benchtime=1x' '-phaseStudy=trace'
        if ($LASTEXITCODE) { throw "Failed atlas trace $kind" }
        Write-Output "Profile $kind"
        & "$tmp/head.exe" '-test.run' '^$' '-test.bench' $case '-test.benchtime=2x' "-test.cpuprofile=$tmp/cpu.pprof" "-test.memprofile=$tmp/alloc.pprof"
        if ($LASTEXITCODE) { throw "Failed profile $kind" }
        go tool pprof -top -cum -nodecount=65 "$tmp/head.exe" "$tmp/cpu.pprof"
        if ($LASTEXITCODE) { throw 'No CPU profile' }
        go tool pprof -top -alloc_space -nodecount=22 "$tmp/head.exe" "$tmp/alloc.pprof"
        if ($LASTEXITCODE) { throw 'No allocation profile' }
    }
    $order=@('raw','head','eight','twenty','sixty','mask')
    $reference=$null
    foreach ($pair in 1..7) {
        foreach ($arm in $order) {
            Write-Output "Depth $pair, $arm"
            $flags=@('-test.run','^$','-test.bench','^BenchmarkNativeCommentReplay(FullHD)?$/(Dense|Opening)$/CJK$','-test.benchtime=1x','-test.benchmem')
            if ($arm -in 'raw','head') { $lines = & "$tmp/$arm.exe" @flags }
            else { $lines = & "$tmp/depth.exe" @flags "-phaseStudy=$arm" }
            $lines
            if ($LASTEXITCODE) { throw "Failed occupancy test $arm" }
            $tallies = @($lines | Where-Object { $_ -match 'frame-counts=' } | ForEach-Object { $_ -replace '^.*frame-counts=', '' })
            if ($null -eq $reference) { $reference = $tallies -join '|' }
            if ($tallies.Count -ne 4 -or ($tallies -join '|') -cne $reference) {
                throw "Different counts in $arm, pair $pair"
            }
        }
        $order=@($order[1..5])+@($order[0])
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
