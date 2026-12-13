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
    # Compare UpdateSubresource on the same glyph pixels per frame.
    # Each strategy gets a separate device. Rotate the first device used.
    # This measures the CPU call on the runner, not the hardware GPU.
    $scene = (Resolve-Path 'dependencies/mygo/internal/scene/atlas.go').Path
    $render = (Resolve-Path 'dependencies/mygo/internal/gpu/d3d11/offscreen.go').Path
    $test = (Resolve-Path 'native_danmaku_d3d11_windows_test.go').Path
    # Rotate strategies across devices as well as within each frame.
    # Keep the same 512-entry maximum. After wrapping, retain the
    # most recent 384 changes and model the old trimming point too.
    $src = (Get-Content -Raw $scene).Replace('type Atlas struct {', 'type Atlas struct { StudyPlan int; short int;')
    $src = $src.Replace('a.log = append(a.log, r)', 'a.short++; if a.short>atlasLog { a.short=atlasLog/2 }; a.log = append(a.log, r)')
    $src = $src.Replace('len(a.log)-atlasLog/2:', 'len(a.log)-atlasLog*3/4:')
    $src = $src.Replace('a.log = a.log[:0]', 'a.short=0; a.log = a.log[:0]')
    $src = $src.Replace('if n > uint64(len(a.log)) {', 'if n>uint64(len(a.log)) || a.StudyPlan==0 && n>uint64(a.short) {')
    $src = $src.Replace('var bands [32]image.Rectangle', 'var pool [48]image.Rectangle; bands := pool[:];if a.StudyPlan<2 {bands=bands[:32]}')
    $src = $src.Replace('if area*2 >= union.Dx()*union.Dy() {', 'saved:=(union.Dx()*union.Dy()-area)*a.BPP; if (a.StudyPlan<3 && area*2>=union.Dx()*union.Dy()) || (a.StudyPlan>=3 && saved<=(n-1)*a.StudyPlan*1024){')
    $src += @'

// Test-only access to the occupied rows at the end of each frame.
func (a *Atlas) TransferHeight() int {
    if a.top!=a.H {return a.H};return a.bottom
}
'@
    $src | Set-Content "$tmp/study-atlas.go"
    $src = Get-Content -Raw $render
    $src += @'

func (f *Frames) StudyUpload(s *scene.Scene, plan int) error {
    r:=f.r
    s.MaskAtlas.StudyPlan, s.ColorAtlas.StudyPlan = plan,plan
    if err := r.syncAtlas(&r.mask, s.MaskAtlas, formatR8Unorm); err != nil {return err}
    return r.syncAtlas(&r.color, s.ColorAtlas, formatR8G8B8A8Unorm)
}
'@
    $src | Set-Content "$tmp/study-render.go"
    $src = Get-Content -Raw $test
    $src += @'

var testRound int
func BenchmarkD3D11Transfers(b *testing.B) {
    testRound++
    for _,h:=range []int{720,1080}{
       benchmarkTransfers(b,h*16/9,h)
    }
}
func benchmarkTransfers(b *testing.B,width,height int) {
    runtime.LockOSThread()
    defer runtime.UnlockOSThread()
    now:=replayClock(b)
    w:=replayCommentRequest(b,commentReplayJSON(1200,40,112,"CJK"))
    rows,err:=nativeComments(b.Context(),w)
    if err!=nil{b.Fatal(err)}
    stream,err:=ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0,0,64,36))})
    if err!=nil{b.Fatal(err)}
    defer stream.Close()
    n:=&nativePlayer{stream:stream,recorded:true,showComments:true,stagedComments:&nativeCommentData{rows:rows,cues:makeDanmakuCues(rows)}}
    p:=&playerWindow{native:n}
    app:=&browser{player:p}
    rec:=ui.NewRecorder(func(c *ui.Context){app.drawPlayer(p,c)},ui.RecorderOptions{Width:width,Height:height})
    defer rec.Close()
    frame:=rec.Frame(0)
    mask,color:=frame.MaskAtlas, frame.ColorAtlas
    mv,cv,mg,cg:=mask.Version(),color.Version(),mask.Generation(),color.Generation()
    plans:=[...]int{0,1,2,4,8,16,32,64}
    var elapsed [len(plans)]time.Duration
    var bytes,all [len(plans)]int64
    var full,used int64
    var refresh,tooMany,maxN int
    var calls [len(plans)]int
    var upload [len(plans)]func()error
    for q:=range plans {
        j:=(q+testRound)%len(plans);plan:=plans[j]
        renderer,err:=ui.NewTestFrames(width,height)
        if err!=nil{b.Fatal(err)}
        defer renderer.Release()
        upload[j]=func()error{return renderer.StudyUpload(frame,plan)}
        if err:=upload[j]();err!=nil{b.Fatal(err)}
        if j==0{b.Logf("Transfer adapter %q",renderer.Name())}
    }
    bursts,active:=0,0
    for i:=1;i<=300;i++ {
        frame=rec.Frame(time.Duration(i)*time.Second/60)
        active+=len(n.danmaku.active)
        burst:=mg==mask.Generation() && cg==color.Generation() && (mask.Version()-mv>32||color.Version()-cv>32)
        if burst{bursts++}
        if mg!=mask.Generation(){refresh++;full+=int64(len(mask.Pix));used+=int64(mask.TransferHeight()*mask.W*mask.BPP)}
        if cg!=color.Generation(){refresh++;full+=int64(len(color.Pix));used+=int64(color.TransferHeight()*color.W*color.BPP)}
        if mg==mask.Generation() && mask.Version()-mv>256{tooMany++}
        if cg==color.Generation() && color.Version()-cv>256{tooMany++}
        if mg==mask.Generation() {maxN=max(maxN,int(mask.Version()-mv))}
        if cg==color.Generation() {maxN=max(maxN,int(color.Version()-cv))}
        for k:=range plans{
            j:=(i+k+testRound)%len(plans)
            start:=now()
            err:=upload[j]()
            spent:=now()-start
            if err!=nil {b.Fatal(err)}
            rc,whole:=mask.Changes(mg,mv)
            all[j]+=textureUpdateBytes(rc,whole,len(mask.Pix),mask.BPP)
            rc,whole=color.Changes(cg,cv)
            all[j]+=textureUpdateBytes(rc,whole,len(color.Pix),color.BPP)
            if burst {
                elapsed[j]+=spent
                r,full:=mask.Changes(mg,mv)
                bytes[j]+=textureUpdateBytes(r,full,len(mask.Pix),mask.BPP)
                calls[j]+=countTransfers(r,full)
                r,full=color.Changes(cg,cv)
                bytes[j]+=textureUpdateBytes(r,full,len(color.Pix),color.BPP)
                calls[j]+=countTransfers(r,full)
            }
        }
        mv,cv,mg,cg=mask.Version(),color.Version(),mask.Generation(),color.Generation()
    }
    if active!=42101||bursts==0{b.Fatal(active,bursts)}
    b.Logf("Repack h=%d refresh=%d full=%d used=%d over256=%d max=%d",height,refresh,full,used,tooMany,maxN)
    for j,plan:=range plans{
        b.Logf("Burst h=%d plan=%d frames=%d us=%d bytes=%d calls=%d total=%d",height,plan,bursts,elapsed[j].Microseconds(),bytes[j],calls[j],all[j])
    }
}
'@
    $src | Set-Content "$tmp/study-test.go"
    $ov = @{}
    $ov[$scene] = "$tmp/study-atlas.go"
    $ov[$render] = "$tmp/study-render.go"
    $ov[$test] = "$tmp/study-test.go"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/upload.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/upload.json" -tags mygo_danmaku_render -c -o "$tmp/transfer.exe" .
    if ($LASTEXITCODE) { throw 'Cannot compile transfer probe' }
    & "$tmp/transfer.exe" '-test.run' '^$' '-test.bench' '^BenchmarkD3D11Transfers$' '-test.benchtime=1x' '-test.count=8' '-test.v'
    if ($LASTEXITCODE) { throw 'Cannot run transfer probe' }

    # Change the outline alone. Run the full CPU replay with both
    # implementations before comparing the final renderer outputs.
    $previous = 'd098747d7e8ae7448965e2f3bb883681ce166990'
    git fetch --no-tags --depth=1 origin $previous
    if ($LASTEXITCODE) { throw "Cannot fetch $previous" }
    $file = 'dependencies/mygo/internal/text/stroke.go'
    git archive -o "$tmp/previous.tar" $previous -- $file
    if ($LASTEXITCODE) { throw "Cannot export $previous" }
    tar -xf "$tmp/previous.tar" -C "$tmp"
    if ($LASTEXITCODE) { throw 'Cannot unpack stroke test' }
    $ov = @{}
    $ov[(Resolve-Path $file).Path] = "$tmp/$file"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/previous.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/previous.json" -tags mygo_danmaku_render -c -o "$tmp/previous.exe" .
    if ($LASTEXITCODE) { throw 'Cannot build player with the previous outline' }
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/previous.json" -c -o "$tmp/outline-previous.exe" github.com/egoist/mygo/internal/text
    if ($LASTEXITCODE) { throw 'Cannot build previous outline' }
    go test -mod=readonly -buildvcs=false -c -o "$tmp/outline-head.exe" github.com/egoist/mygo/internal/text
    if ($LASTEXITCODE) { throw 'Cannot build new outline' }
    $order = @('previous','head')
    foreach ($arm in $order) {
        & "$tmp/outline-$arm.exe" '-test.run' '^TestStroke' '-test.v'
        if ($LASTEXITCODE) { throw "Failed stroke coverage $arm" }
    }
    foreach ($pair in 1..8) {
        foreach ($arm in $order) {
            Write-Output "Cache $pair, $arm"
            & "$tmp/outline-$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkCommentStrokes$' '-test.benchtime=200ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed stroke comparison $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay(FullHD)?$/Opening/CJK$' '-test.benchtime=1x' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed replay comparison $arm" }
        }
        $order = @($order[1], $order[0])
    }
    Write-Output "Report 1, extra"
    foreach ($case in 'ReplayFullHD$/Opening/CJK$', 'Replay$/Dense/Unique$', 'Limit$/Unique$') {
        Write-Output "CPU profile $case"
        & "$tmp/head.exe" '-test.run' '^$' '-test.bench' "^BenchmarkNativeComment$case" '-test.benchtime=4x' "-test.cpuprofile=$tmp/cpu.pprof" "-test.memprofile=$tmp/alloc.pprof"
        if ($LASTEXITCODE) { throw 'Failed CPU profile' }
        go tool pprof -top -nodecount=24 "$tmp/head.exe" "$tmp/cpu.pprof"
        if ($LASTEXITCODE) { throw 'Failed CPU report' }
        go tool pprof -top -alloc_space -nodecount=15 "$tmp/head.exe" "$tmp/alloc.pprof"
        if ($LASTEXITCODE) { throw 'Failed allocation report' }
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
