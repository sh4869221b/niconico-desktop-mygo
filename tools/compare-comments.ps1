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

    # Compare recreating the texture with updating the existing texture
    # on a repack. Keep the same format, dimensions and full byte count.
    $source = (Resolve-Path 'dependencies/mygo/internal/gpu/d3d11/d3d11.go').Path
    $test = (Resolve-Path 'native_danmaku_d3d11_windows_test.go').Path
    $src = Get-Content -Raw $source
    $src = $src.Replace('type Renderer struct {', 'type Renderer struct { replaceAtlas bool;')
    $src = $src.Replace('t.tex == 0 || t.gen != a.Generation() || t.w != a.W', 't.tex == 0 || t.srv == 0 || (r.replaceAtlas && t.gen != a.Generation()) || t.w != a.W')
    $src = $src.Replace('t.ver = a.Version()', 't.gen, t.ver = a.Generation(), a.Version()')
    $src += @'

func (f *Frames) StudyUpload(s *scene.Scene,recreate bool) error {
    r:=f.r
    r.replaceAtlas=recreate
    if err:=r.syncAtlas(&r.mask,s.MaskAtlas,formatR8Unorm);err!=nil{return err}
    return r.syncAtlas(&r.color,s.ColorAtlas,formatR8G8B8A8Unorm)
}
'@
    $src | Set-Content "$tmp/reload.go"
    $src = Get-Content -Raw $test
    $src += @'

// Time only the D3D11 calls and texture management at unchanged dimensions.
// In the second loop submit an actual draw on the frame before each
// repack in the first loop, without waiting for a readback.
func BenchmarkD3D11Reload(b *testing.B) {
    runtime.LockOSThread()
    defer runtime.UnlockOSThread()
    now:=replayClock(b)
    w:=replayCommentRequest(b,commentReplayJSON(1200,40,112,"CJK"))
    rows,err:=nativeComments(b.Context(),w)
    if err!=nil{b.Fatal(err)}
    var refresh [301]bool
    for trial:=range 2 {
      func(){
        stream,err:=ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0,0,64,36))})
        if err!=nil{b.Fatal(err)}
        defer stream.Close()
        n:=&nativePlayer{stream:stream,recorded:true,showComments:true,stagedComments:&nativeCommentData{rows:rows,cues:makeDanmakuCues(rows)}}
        p:=&playerWindow{native:n}
        app:=&browser{player:p}
        rec:=ui.NewRecorder(func(c *ui.Context){app.drawPlayer(p,c)},ui.RecorderOptions{Width:1280,Height:720})
        defer rec.Close()
        frame:=rec.Frame(0)
        mask,color:=frame.MaskAtlas,frame.ColorAtlas
        mg,cg,ml,cl:=mask.Generation(),color.Generation(),len(mask.Pix),len(color.Pix)
        var elapsed [2]time.Duration
        var upload,submit [2]func()error
        for j:=range upload{
            renderer,err:=ui.NewTestFrames(1280,720)
            if err!=nil{b.Fatal(err)}
            defer renderer.Release()
            upload[j]=func()error{return renderer.StudyUpload(frame,j==0)}
            submit[j]=func()error{return renderer.Draw(frame)}
            if err:=upload[j]();err!=nil{b.Fatal(err)}
            if trial==0 && j==0{b.Logf("Reload adapter %q",renderer.Name())}
        }
        count,active,total:=0,0,0
        for i:=1;i<=300;i++ {
            if trial==1 && refresh[i] {
                for k:=range submit {if err:=submit[(count+k)%2]();err!=nil{b.Fatal(err)}}
            }
            frame=rec.Frame(time.Duration(i)*time.Second/60)
            active+=len(n.danmaku.active)
            changed:=(mg!=mask.Generation()||cg!=color.Generation())&&ml==len(mask.Pix)&&cl==len(color.Pix)
            if trial==0{refresh[i]=changed}else if refresh[i]!=changed{b.Fatalf("different repack at %d",i)}
            for k:=range upload{
                j:=(count+k+trial)%2
                start:=now()
                err:=upload[j]()
                spent:=now()-start
                if err!=nil{b.Fatal(err)}
                if changed {elapsed[j]+=spent}
            }
            if changed{
                count++
                if mg!=mask.Generation(){total+=ml}
                if cg!=color.Generation(){total+=cl}
            }
            mg,cg,ml,cl=mask.Generation(),color.Generation(),len(mask.Pix),len(color.Pix)
        }
        if active!=42101||count==0{b.Fatal(active,count)}
        b.Logf("Reload priorDraw=%d frames=%d bytes=%d createUs=%d updateUs=%d",trial,count,total,elapsed[0].Microseconds(),elapsed[1].Microseconds())
      }()
    }
}
'@
    $src | Set-Content "$tmp/reload_test.go"
    $ov = @{}
    $ov[$source] = "$tmp/reload.go"
    $ov[$test] = "$tmp/reload_test.go"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/reload.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/reload.json" -tags mygo_danmaku_render -c -o "$tmp/reload.exe" .
    if ($LASTEXITCODE) { throw 'Cannot compile the atlas study' }
    & "$tmp/reload.exe" '-test.run' '^$' '-test.bench' '^BenchmarkD3D11Reload$' '-test.benchtime=1x' '-test.count=9' '-test.v'
    if ($LASTEXITCODE) { throw 'Cannot run the atlas study' }
    Write-Output 'Profile dense opening'
    & "$tmp/head.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay/Opening/CJK$' '-test.benchtime=6s' '-test.benchmem' "-test.cpuprofile=$tmp/opening.pprof" "-test.memprofile=$tmp/opening.mem"
    if ($LASTEXITCODE) { throw 'Cannot profile opening' }
    go tool pprof -top -nodecount=40 "$tmp/head.exe" "$tmp/opening.pprof"
    if ($LASTEXITCODE) { throw 'Cannot inspect opening' }
    go tool pprof -top -cum -nodecount=55 "$tmp/head.exe" "$tmp/opening.pprof"
    if ($LASTEXITCODE) { throw 'Cannot inspect opening' }
    go tool pprof -top -alloc_space -nodecount=30 "$tmp/head.exe" "$tmp/opening.mem"
    if ($LASTEXITCODE) { throw 'Cannot inspect opening' }

    $revision = 'ef95f8b16839c8fba478fd378d691b9a736fb28a'
    git fetch --no-tags --depth=1 origin $revision
    if ($LASTEXITCODE) { throw "Cannot fetch $revision" }
    New-Item -ItemType Directory "$tmp/previous" -Force | Out-Null
    git archive -o "$tmp/previous.tar" $revision
    if ($LASTEXITCODE) { throw "Cannot export $revision" }
    tar -xf "$tmp/previous.tar" -C "$tmp/previous"
    if ($LASTEXITCODE) { throw "Cannot unpack $revision" }
    Copy-Item native_danmaku_pipeline_bench_test.go "$tmp/previous/"
    Push-Location "$tmp/previous"
    try {
        go test -mod=readonly -buildvcs=false -tags mygo_danmaku_render -c -o "$tmp/previous.exe" .
        if ($LASTEXITCODE) { throw "Cannot compile $revision" }
    } finally { Pop-Location }
    foreach ($pair in 1..7) {
        $order = if ($pair % 2) { 'previous','head' } else { 'head','previous' }
        foreach ($arm in $order) {
            Write-Output "Cache $pair, $arm"
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkDanmakuLyrics$' '-test.benchtime=300ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed multiline comparison $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkDanmakuFrame/(Moving|Unique|Long|Paused|Seek)$' '-test.benchtime=220ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed overlay comparison $arm" }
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
