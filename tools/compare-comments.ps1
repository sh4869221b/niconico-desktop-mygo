# Run from this checkout with the reference commit available in Git.
# All comment responses and video frames are synthetic. No login, network
# playback or installed app is required. On Windows, -RenderD3D11 also
# draws the full sequences in a hidden window, using WARP if necessary.
# -FullHD repeats the player scenarios at 1920x1080, tests 15,000
# simultaneous comments and replays a 12-second stream of CJK text.
param(
    [ValidateRange(1, 99)][int]$Rounds = 5,
    [switch]$RenderD3D11,
    [switch]$FullHD,
    [switch]$FramesOnly,
    [ValidatePattern('\A[0-9a-fA-F]{40}\z')]
    [string]$Baseline = '613a92ff28423c769edd134ce9aa4a414b216835'
)

$ErrorActionPreference = 'Stop'
$tmp = Join-Path ([IO.Path]::GetTempPath()) ("niconico-comments-" + [guid]::NewGuid())
$oldProcs, $oldCGO = $env:GOMAXPROCS, $env:CGO_ENABLED
Push-Location (Join-Path $PSScriptRoot '..')
try {
    $base = git rev-parse --verify --end-of-options "${Baseline}^{commit}"
    if ($LASTEXITCODE) { throw "Cannot find baseline commit $Baseline. Fetch its history before comparing." }
    $head = git rev-parse --verify HEAD
    if ($LASTEXITCODE) { throw 'Cannot resolve the candidate commit' }
    Write-Output "Baseline: $base"
    Write-Output "Candidate: $head"
    $flags = if ($RenderD3D11) { ' -RenderD3D11' } else { '' }
    if ($FullHD) { $flags += ' -FullHD' }
    if ($FramesOnly) { $flags += ' -FramesOnly' }
    Write-Output "To reproduce, check out $head and run ./tools/compare-comments.ps1 -Baseline $base -Rounds $Rounds$flags"

    # Export both refs. Untimed diagnostic builds may need to overlay
    # dependency files, which Go forbids directly in the module cache.
    foreach ($arm in 'base','head') {
        $ref = if ($arm -eq 'base') { $base } else { $head }
        New-Item -ItemType Directory "$tmp/$arm" -Force | Out-Null
        git archive -o "$tmp/$arm.tar" $ref
        if ($LASTEXITCODE) { throw "Cannot export $ref. Fetch its history before comparing." }
        tar -xf "$tmp/$arm.tar" -C "$tmp/$arm"
        if ($LASTEXITCODE) { throw "Cannot unpack $ref" }
    }

    $sharedEngine = 'github.com/sh4869221b/niconico-mygo-shared/mygo'
    $legacyEngine = 'github.com/egoist/mygo'
    if (Test-Path "$tmp/base/dependencies/mygo/go.mod") {
        # Pre-migration refs use private cue fields. Use the corresponding
        # harness from the last bundled engine, even on pre-#210 baselines
        # which did not yet have the rendering fixtures.
        $bundled = 'e1c7fcf0a47072d45cbb71ab6aa7cb7101f62dac'
        $fixtures = @(
            'native_danmaku_pipeline_bench_test.go', 'native_danmaku_clock_test.go',
            'native_danmaku_clock_windows_test.go', 'native_danmaku_d3d11_windows_test.go',
            'native_danmaku_mixed_test.go', 'dependencies/mygo/internal/gpu/glyph_test.go',
            'dependencies/mygo/ui/mixed_testscene.go', 'dependencies/mygo/ui/d3d11_testframes_windows.go'
        )
        git archive -o "$tmp/fixtures.tar" $bundled -- @fixtures
        if ($LASTEXITCODE) { throw 'Cannot export bundled benchmark fixtures' }
        tar -xf "$tmp/fixtures.tar" -C "$tmp/base"
        if ($LASTEXITCODE) { throw 'Cannot unpack bundled fixtures' }
        (Get-Content "$tmp/head/native_danmaku_video_test.go" -Raw).Replace($sharedEngine, $legacyEngine).Replace('.danmaku.Last', '.danmaku.last').Replace('.danmaku.Active', '.danmaku.active') |
            Set-Content "$tmp/base/native_danmaku_video_test.go"
    }
    $env:GOMAXPROCS = '2'
    $env:CGO_ENABLED = '0'
    go version
    $windowsMixed = $FullHD -and $env:OS -eq 'Windows_NT'
    foreach ($arm in 'base','head') {
        Push-Location "$tmp/$arm"
        try {
            go test -mod=readonly -buildvcs=false -tags mygo_danmaku_render -c -o "$tmp/$arm.exe" .
            if ($LASTEXITCODE) { throw "Cannot build $arm" }
            if ($FramesOnly) { continue }
            $legacy = Test-Path 'dependencies/mygo/go.mod'
            # From shared v0.2.0 the private placement benchmarks live
            # alongside the index they measure, outside the app test binary.
            if (!$legacy -and (Select-String -Quiet -Path 'native_danmaku.go' -Pattern 'danmaku\.Overlay')) {
                go test -mod=readonly -buildvcs=false -c -o "$tmp/placement-$arm.exe" github.com/sh4869221b/niconico-mygo-shared/danmaku
                if ($LASTEXITCODE) { throw "Cannot build placement benchmarks for $arm" }
            }
            $engine = if ($legacy) { $legacyEngine } else { $sharedEngine }
            go test -mod=readonly -buildvcs=false -c -o "$tmp/gpu-$arm.exe" "$engine/internal/gpu"
            if ($LASTEXITCODE) { throw "Cannot build GPU test $arm" }
            $root = 'dependencies/mygo'
            $mode = '-mod=readonly'
            if (!$legacy -and ($windowsMixed -or $RenderD3D11)) {
                # Only the two controlled comparisons use this disposable
                # vendor tree. Timed builds above always resolve go.mod.
                go mod vendor
                if ($LASTEXITCODE) { throw "Cannot stage diagnostics for $arm" }
                $root = "vendor/$engine"
                $mode = '-mod=vendor'
            }
            if ($windowsMixed) {
                # Some DirectWrite masks vary across processes on the same
                # host. Apply one fixed grid-fitting mode in BOTH additional,
                # untimed test builds. The timed code keeps the system mode.
                $dw = (Resolve-Path "$root/internal/text/dwrite_windows.go").Path
                $src = Get-Content $dw -Raw
                $selection = 'mode, gridFit := e.mode(f, scale)'
                if (!$src.Contains($selection)) { throw "Cannot fix grid fitting for $arm" }
                $src = $src.Replace($selection, "$selection; gridFit = 1 // DWRITE_GRID_FIT_MODE_DISABLED")
                $src | Set-Content "$tmp/dwrite-$arm.go"
                $overlay = @{}
                $overlay[$dw] = "$tmp/dwrite-$arm.go"
                @{Replace=$overlay} | ConvertTo-Json | Set-Content "$tmp/font-$arm.json"
                go test $mode -buildvcs=false "-overlay=$tmp/font-$arm.json" -tags mygo_danmaku_render -c -o "$tmp/font-$arm.exe" .
                if ($LASTEXITCODE) { throw "Cannot build fixed DirectWrite test $arm" }
            }
            if ($RenderD3D11) {
                # Equal-sized rectangles inherit random map iteration order.
                # For a second, untimed draw, give BOTH versions the same tie
                # breaker. No edits to either checkout or the measured binaries.
                $path = (Resolve-Path "$root/internal/scene/atlas.go").Path
                $src = Get-Content $path -Raw
                $byWidth = 'cmp.Compare(rects[j].Dx(), rects[i].Dx())'
                $byPosition = 'cmp.Compare(rects[i].Min.Y, rects[j].Min.Y), cmp.Compare(rects[i].Min.X, rects[j].Min.X)'
                if (!$src.Contains($byWidth)) { throw "Cannot stabilize atlas ties for $arm" }
                $src.Replace($byWidth, "$byWidth, $byPosition") | Set-Content "$tmp/atlas-$arm.go"
                $overlay = @{}
                $overlay[$path] = "$tmp/atlas-$arm.go"
                @{Replace=$overlay} | ConvertTo-Json | Set-Content "$tmp/order-$arm.json"
                go test $mode -buildvcs=false "-overlay=$tmp/order-$arm.json" -tags mygo_danmaku_render -c -o "$tmp/ordered-$arm.exe" .
                if ($LASTEXITCODE) { throw "Cannot build ordered $arm" }
            }
        } finally {
            Pop-Location
        }
    }

    # On fresh Windows runners even the same binary can render different
    # pixels on its first invocation. Warm up once, then require two exact
    # reference runs and an exact candidate match with native settings.
    $passes = 'base','head'
    if ($env:OS -eq 'Windows_NT') { $passes = 'warmup','base','repeat','head' }
    $images = @{}
    foreach ($pass in $passes) {
        $exe = if ($pass -eq 'head') { 'head' } else { 'base' }
        $lines = & "$tmp/$exe.exe" '-test.run' '^TestDanmaku(FrameSequence|PlayerTimeline|MovingVideo)$' '-test.v'
        if ($LASTEXITCODE) { $lines; throw "Failed rendering $pass" }
        $frames = @($lines | Where-Object { $_ -match 'image=' } | ForEach-Object { $_ -replace '^.*(scale=|moving=)', '$1' })
        if ($frames.Count -ne 93 -or ($frames -cnotmatch ' image=[0-9a-f]{64}$')) {
            throw "Incomplete danmaku sequence in $pass"
        }
        $images[$pass] = $frames
    }
    if ($images.ContainsKey('warmup')) {
        $changed = 0
        for ($i = 0; $i -lt 93; $i++) {
            $cold, $warm = $images.warmup[$i], $images.base[$i]
            if (($cold -split ' image=')[0] -cne ($warm -split ' image=')[0]) {
                throw "Different danmaku timing, dimensions or active count during warmup at frame $i"
            }
            if ($cold -cne $warm) { $changed++ }
        }
        Write-Output "Native reference pixel differences between warmup and base: $changed/93"
        if (($images.base -join '|') -cne ($images.repeat -join '|')) {
            throw 'The reference danmaku sequence is not reproducible after warmup'
        }
        Write-Output 'Native reference repeat matched all 93 frames.'
    }
    if (($images.base -join '|') -cne ($images.head -join '|')) {
        $images.base
        $images.head
        throw 'Different danmaku sequence'
    }
    Write-Output 'All 93 frame hashes and active counts match (including 33 moving video frames at 1x and 2x).'
    if ($FramesOnly) {
        $images.head
        return
    }

    if ($FullHD) {
        $mixed = @{}
        $arms = @('base','head')
        if ($windowsMixed) { $arms += 'repeat','font-base','font-repeat','font-head' }
        foreach ($arm in $arms) {
            $exe = $arm -replace 'repeat$', 'base'
            $lines = & "$tmp/$exe.exe" '-test.run' '^TestDanmakuMixedTimeline$' '-test.v'
            if ($LASTEXITCODE) { $lines; throw "Failed mixed timeline $arm" }
            $mixed[$arm] = @($lines | Where-Object { $_ -match 'mixed=' } | ForEach-Object { $_ -replace '^.*mixed=', 'mixed=' })
            if ($mixed[$arm].Count -ne 420) { throw "Incomplete mixed timeline $arm" }
        }
        if ($windowsMixed) {
            # Also check the unmodified glyph order, geometry, texture sizes
            # and color glyphs. Count native raster differences separately.
            foreach ($arm in 'repeat','head') {
                $changed, $sourceDiff, $pixelDiff = 0, 0, 0
                for ($i = 0; $i -lt 420; $i++) {
                    $a = $mixed.base[$i]
                    $b = $mixed[$arm][$i]
                    if (($a -replace ' texels=.*$', '') -cne ($b -replace ' texels=.*$', '')) {
                        $a; $b
                        throw "Different multilingual layout or glyphs in $arm at $i"
                    }
                    if (($a -replace ' pixels=.*$', '') -cne ($b -replace ' pixels=.*$', '')) { $sourceDiff++ }
                    if (($a -replace '^.* pixels=', '') -cne ($b -replace '^.* pixels=', '')) { $pixelDiff++ }
                    if ($a -cne $b) { $changed++ }
                }
                Write-Output "Mixed frames with native mask or pixel differences, $arm $changed/420 source=$sourceDiff pixels=$pixelDiff"
            }
            if (($mixed['font-base'] -join '|') -cne ($mixed['font-repeat'] -join '|')) {
                Compare-Object $mixed['font-base'] $mixed['font-repeat'] | Select-Object -First 4
                throw 'The reference multilingual rendering is not reproducible under fixed grid fitting'
            }
        }
        $left, $right = if ($windowsMixed) { 'font-base','font-head' } else { 'base','head' }
        if (($mixed[$left] -join '|') -cne ($mixed[$right] -join '|')) {
            Compare-Object $mixed[$left] $mixed[$right] | Select-Object -First 4
            throw 'Different multilingual layouts, source texels or software pixels under fixed conditions'
        }
        Write-Output 'All 420 multilingual layouts, source texels and software pixels match under fixed conditions.'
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
                if ($burst.Count -ne 4 -or ($burst -join '|') -cne $layouts) {
                    throw "Different layouts for 15,000 comments after restoring NG in $arm"
                }
            }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^Benchmark(CommentRequest|AnonymousCommentRequest|CommentResponse|NativeCommentRebuild)$' '-test.benchtime=300ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed rebuild $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^Benchmark(CommentLoad|CommentPreparation|CommentMetadata)$' '-test.benchtime=250ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed comment preparation $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^Benchmark(DanmakuLanes|DanmakuSeekLanes|DanmakuLyrics)$' '-test.benchtime=180ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed lane comparison $arm" }
            if (Test-Path "$tmp/placement-$arm.exe") {
                & "$tmp/placement-$arm.exe" '-test.run' '^$' '-test.bench' '^Benchmark(DanmakuLanes|DanmakuSeekLanes)$' '-test.benchtime=180ms' '-test.benchmem'
                if ($LASTEXITCODE) { throw "Failed shared placement comparison $arm" }
            }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkDanmakuFrame/(Moving|Unique|Long|Paused|Seek|ColdSeek)$' '-test.benchtime=250ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed overlay $arm" }
            & "$tmp/gpu-$arm.exe" '-test.run' '^TestGlyphRun' '-test.bench' '^BenchmarkClippedGlyph(Runs|Start)$' '-test.benchtime=300ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed glyph instance check $arm" }
        }
    }
    Write-Output 'Per-frame active and glyph counts and fixed subtitle layouts match.'
    if ($FullHD) {
        Write-Output 'All 15,000 restored layouts match for repeated, distinct, padded and RTL text.'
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
    # On Windows on ARM the last x64 test EXE can still be locked just
    # after exit. Retry only cleanup, never the comparison or its checks.
    for ($retry = 0; (Test-Path -LiteralPath $tmp); $retry++) {
        try {
            Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction Stop
            break
        } catch [UnauthorizedAccessException], [IO.IOException] {
            if ($retry -ge 5) { throw }
            Write-Verbose "Retrying removal of the temporary comparison directory."
            Start-Sleep -Milliseconds (100 -shl $retry)
        }
    }
}
