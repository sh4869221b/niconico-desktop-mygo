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

    # Inspect an extreme 1080p opening. Only the test build uses these
    # switches. Each mode uses a new player and a new process.
    $src = (Resolve-Path 'native_danmaku_pipeline_bench_test.go').Path
    $phase = (Resolve-Path 'dependencies/mygo/internal/text/label_phases.go').Path
    $atlas = (Resolve-Path 'dependencies/mygo/internal/scene/atlas.go').Path
    (Get-Content $src -Raw).Replace('Width: 1280, Height: 720','Width: 1920, Height: 1080') | Set-Content "$tmp/large.go"
    $txt = Get-Content $phase -Raw
    $txt = $txt.Replace('package text', 'package text; import "flag"')
    $txt = $txt.Replace('total, n, outlined :=', 'var age [6]int; total, n, outlined :=')
    $txt = $txt.Replace('if recent(k, e) {', 'if e.OK && (color && e.Subpixel || !color && k.stroke!=0) { age[min(5,s.frame-e.used)] += int(e.W)*int(e.H)*a.BPP }; if recent(k, e) {')
    $txt = $txt.Replace('const maxBytes = 4 << 20', @'
    if *phaseTest=="trace"{ println("history",s.frame,color,a.W,n,total,age[0],age[1],age[2],age[3],age[4],age[5]) }
    maxBytes := 4 << 20
    switch *phaseTest {
    case "mask":
      if !color {maxBytes=12<<20}
    case "color":
      if color {maxBytes=12<<20}
    case "both","combined":
      maxBytes=12<<20
    case "budget":
      maxBytes=8<<20
    }
'@)
    $txt += 'var phaseTest = flag.String("phaseStudy", "previous", "")'
    $txt | Set-Content "$tmp/phase.go"
    $txt = Get-Content $atlas -Raw
    $txt = $txt.Replace('package scene', 'package scene; import "flag"; import "sync"')
    $txt = $txt.Replace('saved := make([]byte, 0, size)', @'
    var saved []byte
    if (*storageTest=="pool" || *storageTest=="combined") && size>=65536 && size<=8<<20 {
        buf,_:=repackBuffers.Get().(*[]byte)
        if buf==nil {buf=new([]byte)}
        if cap(*buf)<size {*buf=make([]byte,0,min(8<<20,size+size/4))}
        saved=(*buf)[:0]
        defer repackBuffers.Put(buf)
    } else { saved=make([]byte,0,size) }
'@)
    $txt += 'var storageTest=flag.String("storageStudy","previous",""); var repackBuffers sync.Pool'
    $txt | Set-Content "$tmp/store.go"
    $ov = @{}
    $ov[$src] = "$tmp/large.go"
    $ov[$phase] = "$tmp/phase.go"
    $ov[$atlas] = "$tmp/store.go"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/large.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/large.json" -tags mygo_danmaku_render -c -o "$tmp/large.exe" .
    if ($LASTEXITCODE) { throw 'Cannot compile 1080p study' }
    Write-Output 'Profile 1080p opening'
    & "$tmp/large.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay/Opening/CJK$' '-test.benchtime=1x' '-phaseStudy=trace' "-test.cpuprofile=$tmp/large.pprof" "-test.memprofile=$tmp/large.mem"
    if ($LASTEXITCODE) { throw 'Cannot collect profile' }
    go tool pprof -top -cum -nodecount=60 "$tmp/large.exe" "$tmp/large.pprof"
    if ($LASTEXITCODE) { throw 'Cannot inspect profile' }
    go tool pprof -top -alloc_space -nodecount=20 "$tmp/large.exe" "$tmp/large.mem"
    if ($LASTEXITCODE) { throw 'Cannot inspect allocations' }
    $order = @('previous','mask','color','both','budget','pool','combined')
    foreach ($pair in 1..4) {
        foreach ($arm in $order) {
            Write-Output "Cache $pair, $arm"
            & "$tmp/large.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay/Opening/CJK$' '-test.benchtime=1x' '-test.benchmem' "-phaseStudy=$arm" "-storageStudy=$arm"
            if ($LASTEXITCODE) { throw "Failed opening comparison $arm" }
        }
        $order = @($order[3..6]) + @($order[0..2])
    }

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
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^Benchmark(DanmakuLanes|DanmakuSeekLanes|DanmakuLyrics)$' '-test.benchtime=180ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed lane comparison $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkDanmakuFrame/(Moving|Unique|Long|Paused|Seek|ColdSeek)$' '-test.benchtime=250ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed overlay $arm" }
            & "$tmp/gpu-$arm.exe" '-test.run' '^TestGlyphRun' '-test.bench' '^BenchmarkClippedGlyph(Runs|Start)$' '-test.benchtime=300ms' '-test.benchmem'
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
