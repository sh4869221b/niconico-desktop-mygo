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

    # Keep each successive change separate for a short seek/NG benchmark.
    $steps = [ordered]@{
        previous = '0da9af19ab18a379ae496bb730d36ebc8c54e2c5'
        pair     = '742060630f70e4f3960b16e469b51e3119080f3d'
        index    = 'ac683cc03ea79c48084af1f5e2fcf34ca9f52164'
        bounds   = '094c8a3596caa53d2a169a0c4e4036e250796d91'
    }
    foreach ($arm in $steps.Keys) {
        $revision = $steps[$arm]
        git fetch --no-tags --depth=1 origin $revision
        if ($LASTEXITCODE) { throw "Cannot fetch $revision" }
        New-Item -ItemType Directory "$tmp/$arm" -Force | Out-Null
        git archive -o "$tmp/$arm.tar" $revision
        if ($LASTEXITCODE) { throw "Cannot export $revision" }
        tar -xf "$tmp/$arm.tar" -C "$tmp/$arm"
        if ($LASTEXITCODE) { throw "Cannot unpack $revision" }
        Push-Location "$tmp/$arm"
        try {
            go test -mod=readonly -buildvcs=false -tags mygo_danmaku_render -c -o "$tmp/$arm.exe" .
            if ($LASTEXITCODE) { throw "Cannot compile $revision" }
        } finally { Pop-Location }
    }
    $order = @($steps.Keys) + @('head')
    foreach ($pair in 1..7) {
        foreach ($arm in $order) {
            Write-Output "Cache $pair, $arm"
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentRebuild/(Seek|NG)$' '-test.benchtime=340ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed seek comparison $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkDanmakuFrame/(Moving|Unique|Seek)$' '-test.benchtime=200ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed paint comparison $arm" }
        }
        [array]::Reverse($order)
    }

    # Count the same set of actual dirty rectangles for each partition.
    # Use a separate, untimed binary so the probes do not slow measured draws.
    $scene = (Resolve-Path 'dependencies/mygo/internal/scene/atlas.go').Path
    $test = (Resolve-Path 'native_danmaku_pipeline_bench_test.go').Path
    $src = (Get-Content -Raw $scene).Replace('type Atlas struct {', 'type Atlas struct { Probes [10][2]int;').Replace('return a.uploadBands(recent), false','a.measureBands(recent); return a.uploadBands(recent), false')
    $src += @'

func (a *Atlas) measureBands(recent []image.Rectangle) {
    for i, shape := range [][2]int{{1,8},{1,16},{2,4},{4,4},{4,8},{8,4},{8,2},{2,8},{8,1},{1,32}} {
        w,h:=shape[0],shape[1]
        var tiles [32]image.Rectangle
        var union image.Rectangle
        for _,r:=range recent {
            idx := (r.Min.Y*h/a.H)*w + r.Min.X*w/a.W
            tiles[idx]=tiles[idx].Union(r)
            union=union.Union(r)
        }
        n,area:=0,0
        for _,r:=range tiles {
            if !r.Empty() { n++;area+=r.Dx()*r.Dy() }
        }
        if area*2>=union.Dx()*union.Dy(){area=union.Dx()*union.Dy();n=1}
        a.Probes[i][0]+=n
        a.Probes[i][1]+=area*a.BPP
    }
}
'@
    $src | Set-Content "$tmp/transfer.go"
    (Get-Content -Raw $test).Replace('atlasBytes += len(mask.Pix)', 'fmt.Println("Transfer", cfg.name, label, mask.Probes,color.Probes); atlasBytes += len(mask.Pix)') | Set-Content "$tmp/transfer_test.go"
    $ov = @{}
    $ov[$scene] = "$tmp/transfer.go"
    $ov[$test] = "$tmp/transfer_test.go"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/probe.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/probe.json" -tags mygo_danmaku_render -c -o "$tmp/transfer.exe" .
    if ($LASTEXITCODE) { throw 'Cannot compile transfer probe' }
    & "$tmp/transfer.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay$' '-test.benchtime=1x' '-test.v' | Select-String 'Transfer '
    if ($LASTEXITCODE) { throw 'Cannot run transfer probe' }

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
        $frames = @{}
        foreach ($arm in 'base','head','ordered-base','repeat','ordered-head') {
            Write-Output "Direct3D comparison, $arm"
            $exe = if ($arm -eq 'repeat') { 'ordered-base' } else { $arm }
            $lines = & "$tmp/$exe.exe" '-test.run' '^TestDanmakuD3D11$' '-test.v'
            $lines
            if ($LASTEXITCODE) { throw "Failed D3D11 rendering $arm" }
            $frames[$arm] = @($lines | Where-Object { $_ -match 'digest=' } | ForEach-Object { $_ -replace '^.*D3D11 ', '' })
        }
        $sources = ($frames.base -replace ' digest=.*$', '') -join '|'
        foreach ($arm in $frames.Keys) {
            if ($frames[$arm].Count -ne 18 -or $sources -cne (($frames[$arm] -replace ' digest=.*$', '') -join '|')) {
                throw "Different glyph positions, styles, texels or counts in $arm"
            }
        }
        if (($frames['ordered-base'] -join '|') -cne ($frames.repeat -join '|')) {
            throw 'The reference D3D11 readbacks were not repeatable'
        }
        if (($frames['ordered-base'] -join '|') -cne ($frames['ordered-head'] -join '|')) {
            throw 'Different D3D11 readbacks with the same atlas tie order'
        }
        Write-Output 'All 903 D3D11 frames match in glyphs and texels in both modes and in every BGRA byte with stable atlas ties.'
    }
} finally {
    Pop-Location
    $env:GOMAXPROCS, $env:CGO_ENABLED = $oldProcs, $oldCGO
    if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force }
}
