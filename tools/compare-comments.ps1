# Run from this checkout with the reference commit available in Git.
# All comment responses and video frames are synthetic. No login, network
# playback or installed app is required. On Windows, -RenderD3D11 also
# draws the full sequences in a hidden window, using WARP if necessary.
param(
    [ValidateRange(1, 99)][int]$Rounds = 5,
    [switch]$RenderD3D11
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

    foreach ($round in 1..$Rounds) {
        $order = if ($round % 2) { 'base','head' } else { 'head','base' }
        foreach ($arm in $order) {
            Write-Output "Round $round, $arm"
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^Benchmark(NativeCommentReplay|DanmakuPreparedStart)$' '-test.benchtime=1x' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed replay $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^Benchmark(CommentRequest|AnonymousCommentRequest|NativeCommentRebuild)$' '-test.benchtime=300ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed rebuild $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^Benchmark(CommentLoad|CommentPreparation)$' '-test.benchtime=250ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed comment preparation $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkDanmakuFrame/(Moving|Unique|Long|Paused|Seek|ColdSeek)$' '-test.benchtime=250ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed overlay $arm" }
            & "$tmp/gpu-$arm.exe" '-test.run' '^TestGlyphRun' '-test.bench' '^BenchmarkClippedGlyphRuns$' '-test.benchtime=300ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed glyph instance check $arm" }
        }
    }
    if ($RenderD3D11) {
        # Temporary diagnostic builds only. Break ties by the prior atlas
        # coordinates to make map iteration irrelevant on both sides.
        $env:MYGO_TEST_FRAMES = $tmp
        foreach ($arm in 'base','head') {
            if ($arm -eq 'base') { Push-Location "$tmp/base" }
            try {
                $overlay = @{}
                $atlasFile = (Resolve-Path 'dependencies/mygo/internal/scene/atlas.go').Path
                $atlas = Get-Content $atlasFile -Raw
                $atlas = $atlas.Replace('cmp.Compare(rects[j].Dx(), rects[i].Dx()))', 'cmp.Compare(rects[j].Dx(), rects[i].Dx()), cmp.Compare(rects[i].Min.Y, rects[j].Min.Y), cmp.Compare(rects[i].Min.X, rects[j].Min.X))')
                if (!$atlas.Contains('cmp.Compare(rects[i].Min.Y')) { throw 'Missing atlas sort' }
                Set-Content "$tmp/atlas-$arm.go" $atlas
                $overlay[$atlasFile] = "$tmp/atlas-$arm.go"
                if ($arm -eq 'head') {
                    $rasterFile = (Resolve-Path 'dependencies/mygo/internal/text/raster.go').Path
                    $src = Get-Content $rasterFile -Raw
                    $src = $src.Replace('"image"', '"image"; "os"')
                    $src = $src.Replace('if s.glyphHints != nil && !grow &&', 'stage:=os.Getenv("MYGO_TEST_ATLAS"); if stage!="none" && (stage!="mask" || !color) && s.glyphHints != nil && !grow &&')
                    $src = $src.Replace('(a.GrowRows() || !color && a.Grow())','(stage=="square" && color && a.Grow() || a.GrowRows() || !color && a.Grow())')
                    if (!$src.Contains('stage!="none"') -or !$src.Contains('stage=="square"')) { throw 'Missing raster settings' }
                    Set-Content "$tmp/raster.go" $src
                    $overlay[$rasterFile] = "$tmp/raster.go"
                }
                @{Replace=$overlay} | ConvertTo-Json -Depth 3 | Set-Content "$tmp/patch-$arm.json"
                go test -mod=readonly -buildvcs=false "-overlay=$tmp/patch-$arm.json" -tags mygo_danmaku_render -c -o "$tmp/d-$arm.exe" .
                if ($LASTEXITCODE) { throw "Cannot build diagnostic $arm" }
            } finally {
                if ($arm -eq 'base') { Pop-Location }
            }
        }
        foreach ($stage in 'deterministic','repeat','none','mask','square','both') {
            $arm = if ($stage -in 'deterministic','repeat') { 'base' } else { 'head' }
            Write-Output "Diagnostic stage $stage"
            $env:MYGO_TEST_ATLAS = $stage
            & "$tmp/d-$arm.exe" '-test.run' '^TestDanmakuD3D11$/^Opening$' '-test.v'
            if ($LASTEXITCODE) { throw "Failed rendering $stage" }
            & "$tmp/d-$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay$/^Opening$/^CJK$' '-test.benchtime=1x' '-test.benchmem' '-test.count=3'
            if ($LASTEXITCODE) { throw "Failed benchmarking $stage" }
        }
        $env:MYGO_TEST_FRAMES, $env:MYGO_TEST_ATLAS = $null,$null
        $frames = @{}
        foreach ($arm in 'base','head') {
            Write-Output "Direct3D comparison, $arm"
            $lines = & "$tmp/$arm.exe" '-test.run' '^TestDanmakuD3D11$' '-test.v'
            $lines
            if ($LASTEXITCODE) { throw "Failed D3D11 rendering $arm" }
            $frames[$arm] = @($lines | Where-Object { $_ -match 'digest=' } | ForEach-Object { $_ -replace '^.*D3D11 ', '' })
        }
        if ($frames.base.Count -ne 18 -or ($frames.base -join '|') -cne ($frames.head -join '|')) {
            throw 'Different D3D11 frame sequence'
        }
        Write-Output 'All 903 D3D11 frames match in glyphs, source texels and fixed-packing readbacks.'
    }
} finally {
    Pop-Location
    $env:GOMAXPROCS, $env:CGO_ENABLED = $oldProcs, $oldCGO
    if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force }
}
