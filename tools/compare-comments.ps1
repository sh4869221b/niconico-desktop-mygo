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
    Copy-Item native_danmaku_mixed_test.go "$tmp/base/"
    Copy-Item dependencies/mygo/ui/mixed_testscene.go "$tmp/base/dependencies/mygo/ui/"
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

    if ($FullHD) {
        if ($RenderD3D11) {
            # Re-run the same fixture with independent DirectWrite factories
            # and explicit grid-fitting conditions, in both builds.
            foreach ($arm in 'base','head') {
                if ($arm -eq 'base') { Push-Location "$tmp/base" }
                try {
                    $dw=(Resolve-Path "dependencies/mygo/internal/text/dwrite_windows.go").Path
                    $text=(Get-Content $dw -Raw).Replace("`r`n","`n")
                    $text=$text.Replace('package text','package text; import "flag"')
                    $text=$text.Replace((@'
func newEngine() engine {
	e, err := newDWrite(factoryTypeShared)
'@).Replace("`r`n","`n"), @'
var probeRaster = flag.String("fontraster","","")
func newEngine() engine {
   typ:=uintptr(factoryTypeShared)
   if strings.Contains(*probeRaster,"private"){typ=factoryTypeIsolated}
   e,err:=newDWrite(typ)
'@)
                    $text=$text.Replace('mode, gridFit := e.mode(f, scale)', @'
mode, gridFit := e.mode(f, scale)
 if strings.Contains(*probeRaster,"symmetric"){mode=renderingModeNaturalSymmetric}
 if strings.Contains(*probeRaster,"natural"){mode=renderingModeNatural}
 if strings.Contains(*probeRaster,"off"){gridFit=1}
 if strings.Contains(*probeRaster,"on"){gridFit=2}
'@)
                    if (!$text.Contains('var probeRaster') -or !$text.Contains('gridFit=1')) { throw 'Missing DirectWrite test hooks' }
                    $text | Set-Content "$tmp/dwrite-$arm.go"
                    $overlay=@{}
                    $overlay[$dw]="$tmp/dwrite-$arm.go"
                    @{Replace=$overlay} | ConvertTo-Json | Set-Content "$tmp/rmode-$arm.json"
                    go test -mod=readonly -buildvcs=false "-overlay=$tmp/rmode-$arm.json" -tags mygo_danmaku_render -c -o "$tmp/font-$arm.exe" .
                    if ($LASTEXITCODE) { throw "Cannot build DirectWrite controls $arm" }
                } finally { if ($arm -eq 'base') { Pop-Location } }
            }
            function Test-FontControl($test,$raster,$frames) {
                $ref=$null
                $ok=$true
                foreach ($kind in 'base','repeat','head') {
                    $arm=if($kind -eq 'repeat'){'base'}else{$kind}
                    $lines=& "$tmp/font-$arm.exe" '-test.run' '^TestDanmakuMixedTimeline$' '-test.v' "-mixedmode=$test" "-fontraster=$raster" "-mixedframes=$frames"
                    if ($LASTEXITCODE) { $lines | Select-Object -Last 10; throw "Cannot run control $arm" }
                    $samples=@($lines|Where-Object{$_ -match 'mixed='}|ForEach-Object{$_ -replace '^.*mixed=', 'mixed='})
                    if ($samples.Count -ne 5*$frames) {throw "Missing font controls $arm"}
                    if ($null -eq $ref) { $ref=$samples; continue }
                    $n=0; $boxes=0; $glyphs=0; $pixels=0
                    for ($j=0;$j -lt $ref.Count;$j++) {
                        if ($samples[$j] -cne $ref[$j]) {
                            $n++
                            $ok=$false
                            if (($ref[$j] -replace ' glyphs=.*$','') -cne ($samples[$j] -replace ' glyphs=.*$','')) {$boxes++}
                            if (($ref[$j] -replace ' texels=.*$','') -cne ($samples[$j] -replace ' texels=.*$','')) {$glyphs++}
                            if (($ref[$j] -replace '^.* pixels=','') -cne ($samples[$j] -replace '^.* pixels=','')) {$pixels++}
                        }
                    }
                    Write-Host "Font test=$test mode=$raster $kind frames=$($ref.Count) different=$n layout=$boxes geometry=$glyphs pixels=$pixels"
                }
                return $ok
            }
            foreach ($test in 'all','no-arabic','no-rtl','no-emoji','latin','han','area','scale') {
                $pass=Test-FontControl $test 'default' 14
            }
            foreach ($raster in 'private','off','on','symmetric-off','natural-off','private-off') {
                $pass=Test-FontControl 'all' $raster 14
                if ($pass) { $strict=Test-FontControl 'all' $raster 84 }
            }
        }
        $mixed = @{}
        $arms = @('base','head','repeat')
        if ($RenderD3D11) { $arms += 'ordered-base','ordered-head','repeat-ordered' }
        foreach ($arm in $arms) {
            $exe = switch ($arm) { 'repeat' { 'base' } 'repeat-ordered' { 'ordered-base' } default { $arm } }
            Write-Output "Multilingual software frames, $arm"
            $lines = & "$tmp/$exe.exe" '-test.run' '^TestDanmakuMixedTimeline$' '-test.v'
            if ($LASTEXITCODE) { $lines; throw "Failed mixed timeline $arm" }
            $mixed[$arm] = @($lines | Where-Object { $_ -match 'mixed=' } | ForEach-Object { $_ -replace '^.*mixed=', 'mixed=' })
            if ($mixed[$arm].Count -ne 420) { throw "Expected 420 frames for $arm" }
        }
        $mismatch = $false
        foreach ($arm in $arms[1..($arms.Count-1)]) {
            $left = if ($arm -in @('ordered-head','repeat-ordered')) { 'ordered-base' } else { 'base' }
            $bad = 0
            for ($frame=0; $frame -lt 420; $frame++) {
                $a = $mixed[$left][$frame]
                $b = $mixed[$arm][$frame]
                if ($a -cne $b) {
                    $bad++
                    if ($bad -le 10) { Write-Output "$left $a"; Write-Output "$arm $b" }
                }
            }
            Write-Output "Mixed difference between $left and $arm in $bad of 420 frames"
            if ($bad -gt 0) { $mismatch = $true }
        }
        if ($mismatch) { throw 'Different layouts, styles or software pixels across mixed timelines' }
        Write-Output 'All 420 mixed layout and software pixel hashes match.'
    }

    $playback = if ($FullHD) {
        '^Benchmark(NativeCommentReplay(FullHD)?|NativeCommentLimit|DanmakuPreparedStart|DanmakuSubtitles)$'
    } else {
        '^Benchmark(NativeCommentReplay|DanmakuPreparedStart|DanmakuSubtitles)$'
    }
    $layouts = $null
    $expected = $null
    $checks = if ($FullHD) { 20 } else { 11 }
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
