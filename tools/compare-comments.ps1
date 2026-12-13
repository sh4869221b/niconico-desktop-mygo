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

    # Measure the inner-square shortcut independently of recycled scratch.
    $revision = 'a2c76c9192e5b8b6ee54f7b77cd29dc133eb276c'
    git fetch --no-tags --depth=1 origin $revision
    if ($LASTEXITCODE) { throw "Cannot fetch $revision" }
    New-Item -ItemType Directory "$tmp/previous" -Force | Out-Null
    $stroke = 'dependencies/mygo/internal/text/stroke.go'
    git archive -o "$tmp/previous.tar" $revision $stroke
    if ($LASTEXITCODE) { throw "Cannot export $revision" }
    tar -xf "$tmp/previous.tar" -C "$tmp/previous"
    if ($LASTEXITCODE) { throw "Cannot unpack $revision" }
    $ov = @{}
    $ov[(Resolve-Path $stroke).Path] = "$tmp/previous/$stroke"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/previous.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/previous.json" -tags mygo_danmaku_render -c -o "$tmp/previous.exe" .
    if ($LASTEXITCODE) { throw 'Cannot compile reference opening' }
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/previous.json" -c -o "$tmp/text-previous.exe" github.com/egoist/mygo/internal/text
    if ($LASTEXITCODE) { throw 'Cannot compile reference outlines' }
    go test -mod=readonly -buildvcs=false -c -o "$tmp/text-head.exe" github.com/egoist/mygo/internal/text
    if ($LASTEXITCODE) { throw 'Cannot compile outlines' }

    $phase = (Resolve-Path 'dependencies/mygo/internal/text/label_phases.go').Path
    $atlas = (Resolve-Path 'dependencies/mygo/internal/scene/atlas.go').Path
    $txt = Get-Content $phase -Raw
    $txt = $txt.Replace('package text', 'package text; import "flag"')
    $txt = $txt.Replace('retryBytes  int', 'retryBytes int; retryArena []byte; retryFrame uint64')
    $txt = $txt.Replace('h.retryBytes = 0', 'h.retryBytes = 0; h.retryArena=h.retryArena[:0]; h.retryFrame=frame }else if frame-h.retryFrame>8 { h.retryArena=nil')
    $txt = $txt.Replace('*c = phaseCache{}','if *phaseTest=="linger"||*phaseTest=="reuse" { clear(c.entries); c.pixels=c.pixels[:0] }else{*c=phaseCache{}}')
    $txt = $txt.Replace('b.pix = append([]byte(nil), b.pix...)', @'
    if *phaseTest=="retry"||*phaseTest=="reuse"{
       if cap(h.retryArena)-len(h.retryArena)<len(b.pix) {
          n:=min(4<<20,max(64<<10,len(b.pix),2*cap(h.retryArena)))
          h.retryArena=make([]byte,0,n)
       }
       start:=len(h.retryArena)
       h.retryArena=append(h.retryArena,b.pix...)
       b.pix=h.retryArena[start:]
    }else{b.pix = append([]byte(nil), b.pix...)}
'@)
    $txt += 'var phaseTest=flag.String("phaseStudy","previous","")'
    $txt | Set-Content "$tmp/phase.go"
    $txt = Get-Content $atlas -Raw
    $txt = $txt.Replace('package scene', 'package scene; import "flag"; import "sync"')
    $txt = $txt.Replace('saved := make([]byte, 0, size)', @'
    var saved []byte
    if (*storageTest=="pool" || *storageTest=="reuse") && size>=65536 && size<=8<<20 {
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
    $ov[$phase] = "$tmp/phase.go"
    $ov[$atlas] = "$tmp/store.go"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/study.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/study.json" -tags mygo_danmaku_render -c -o "$tmp/study.exe" .
    if ($LASTEXITCODE) { throw 'Cannot compile scratch tests' }
    $order = @('previous','head','linger','retry','pool','reuse')
    foreach ($pair in 1..7) {
        foreach ($arm in $order) {
            Write-Output "Cache $pair, $arm"
            if ($arm -eq 'previous' -or $arm -eq 'head') {
                & "$tmp/text-$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkCommentStrokes$' '-test.benchtime=280ms' '-test.benchmem'
                if ($LASTEXITCODE) { throw "Failed outline comparison $arm" }
                & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay/Opening/(Unique|CJK)$' '-test.benchtime=1x' '-test.benchmem'
            } else {
                & "$tmp/study.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay/Opening/(Unique|CJK)$' '-test.benchtime=1x' '-test.benchmem' "-phaseStudy=$arm" "-storageStudy=$arm"
            }
            if ($LASTEXITCODE) { throw "Failed opening comparison $arm" }
        }
        $order = @($order[1..5]) + @($order[0])
    }

    # Check ordinary and metadata-heavy rows, including fields ignored by the overlay.
    $bench = (Resolve-Path 'native_danmaku_pipeline_bench_test.go').Path
    (Get-Content $bench -Raw) + @'
func BenchmarkCommentFields(b *testing.B){
    for _,kind:=range []string{"Unique","Anonymous","Metadata"} {
      b.Run(kind,func(b *testing.B) {
        data:=commentReplayJSON(15000,10,112,kind)
        if kind=="Metadata" {
          data=strings.ReplaceAll(data,`"isPremium":false`,`"isPremium":false,"nicoruId":null,"source":"nicoru","score":0,"postedAt":"2020-03-10","sharedNgLevel":"NONE","isMyPost":false,"nicoruCount":0`)
        }
        raw:=[]byte(data)
        for b.Loop(){ rows,err:=decodeNativeCommentRows(raw,"sm9");if err!=nil||len(rows)!=15000 {b.Fatal(err,len(rows))}}
      })
    }
}
'@ | Set-Content "$tmp/fields-test.go"
    $ov = @{}
    $ov[$bench] = "$tmp/fields-test.go"
    $tokens = (Resolve-Path 'native_comment_tokens.go').Path
    $txt = Get-Content $tokens -Raw
    $from = $txt.IndexOf('switch key {')
    $until = $txt.IndexOf('// Decode the first array')
    $function = @'
    if key == "" { return "" }
    var want string
    switch key[0] {
    case 'b','B': want="body"
    case 'c','C': want="commands"
    case 'u','U': want="userId"
    case 'v','V': want="vposMs"
    default: return ""
    }
    if key==want || strings.EqualFold(key,want) {return want}
    return ""
}

'@
    ($txt.Substring(0,$from) + $function + $txt.Substring($until)) | Set-Content "$tmp/fields.go"
    foreach ($arm in 'previous','first') {
        if ($arm -eq 'first') { $ov[$tokens] = "$tmp/fields.go" }
        @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/fields.json"
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/fields.json" -c -o "$tmp/fields-$arm.exe" .
        if ($LASTEXITCODE) { throw "Cannot compile fields $arm" }
    }
    foreach ($pair in 1..7) {
        $order = if ($pair % 2) { 'previous','first' } else { 'first','previous' }
        foreach ($arm in $order) {
            Write-Output "Fields $pair, $arm"
            & "$tmp/fields-$arm.exe" '-test.run' '^Fuzz(NativeCommentRowTokens|StreamCommentRows)$' '-test.bench' '^BenchmarkCommentFields$' '-test.benchtime=340ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed field comparison $arm" }
        }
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
