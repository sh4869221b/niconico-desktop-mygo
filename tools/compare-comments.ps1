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
    # Compare only the DirectWrite implementation. Run every arm on
    # the current player and the same input, including paused seeks.
    $steps = [ordered]@{
        previous = '187900f954e3a384f9ce9f5697755539fc594d52'
        capture = '7eab607b7f3f4a95515e7fbfe38f216e78b7ceff'
        metrics = '4419c724b3d2d5c9065702f7cd515508e2594bb2'
        line = '96b758e2dffbabff802fc2c2caa879998f8bf497'
    }
    $file = 'dependencies/mygo/internal/text/dwrite_windows.go'
    foreach ($arm in $steps.Keys) {
        $revision = $steps[$arm]
        git fetch --no-tags --depth=1 origin $revision
        if ($LASTEXITCODE) { throw "Cannot fetch $revision" }
        New-Item -ItemType Directory "$tmp/$arm" -Force | Out-Null
        git archive -o "$tmp/$arm.tar" $revision -- $file
        if ($LASTEXITCODE) { throw "Cannot export $revision" }
        tar -xf "$tmp/$arm.tar" -C "$tmp/$arm"
        if ($LASTEXITCODE) { throw "Cannot unpack $revision" }
        $ov = @{}
        $ov[(Resolve-Path $file).Path] = "$tmp/$arm/$file"
        @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/$arm.json"
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/$arm.json" -tags mygo_danmaku_render -c -o "$tmp/$arm.exe" .
        if ($LASTEXITCODE) { throw "Cannot build player $arm" }
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/$arm.json" -c -o "$tmp/text-$arm.exe" github.com/egoist/mygo/internal/text
        if ($LASTEXITCODE) { throw "Cannot build text $arm" }
    }
    go test -mod=readonly -buildvcs=false -c -o "$tmp/text-head.exe" github.com/egoist/mygo/internal/text
    if ($LASTEXITCODE) { throw 'Cannot build text head' }
    $order = @('previous','capture','metrics','line','head')
    $geometry = $null
    foreach ($arm in $order) {
        $lines = & "$tmp/text-$arm.exe" '-test.run' '^TestDirectWriteCommentGeometry$' '-test.v'
        $lines
        if ($LASTEXITCODE) { throw "Failed DirectWrite geometry test $arm" }
        $result = $lines | Where-Object { $_ -match 'layout-sha=' } | ForEach-Object { $_ -replace '^.*layout-sha=', '' }
        if ($arm -eq 'previous') { $geometry = $result }
        if (!$result -or $geometry -cne $result) { throw "Geometry changed in $arm" }
    }
    foreach ($pair in 1..5) {
        foreach ($arm in $order) {
            Write-Output "Cache $pair, $arm"
            & "$tmp/text-$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkCommentShape$' '-test.benchtime=300ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed shaping comparison $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentLimit$/Unique$' '-test.benchtime=1x' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed limit comparison $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay$/(Normal|Opening|Dense)/Unique$' '-test.benchtime=1x' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed replay comparison $arm" }
        }
        $order = @($order[1], $order[2], $order[3], $order[4], $order[0])
    }

    foreach ($round in 1..$Rounds) {
        $order = if ($round % 2) { 'base','head' } else { 'head','base' }
        foreach ($arm in $order) {
            Write-Output "Round $round, $arm"
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' $playback '-test.benchtime=1x' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed replay $arm" }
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
    if ($RenderD3D11) {
        $draw = '^TestDanmakuD3D11$/^(Normal|Opening|Dense)$'
        $scenes = 3
        if ($FullHD) {
            $draw = '^TestDanmakuD3D11$'
            $scenes = 4
        }
        $frames = @{}
        foreach ($arm in 'base','head','ordered-base','repeat','ordered-head') {
            Write-Output "Direct3D comparison, $arm"
            $exe = if ($arm -eq 'repeat') { 'ordered-base' } else { $arm }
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
