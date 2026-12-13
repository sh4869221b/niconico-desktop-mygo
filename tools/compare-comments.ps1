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
        previous = '27283836243e571e8428b0afc98c51ccb92ddc01'
        draw = '201a07fd1b1800bd8c4a19d6f5b3e74de4d7ea09'
        indices = '301ef0045c313277f056fa5cc264686d9b968842'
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
    $order = @('previous','draw','indices','head')
    $geometry = $null
    foreach ($arm in $order) {
        $lines = & "$tmp/text-$arm.exe" '-test.run' '^TestDirectWriteCommentGeometry$' '-test.v'
        $lines
        if ($LASTEXITCODE) { throw "Failed DirectWrite geometry test $arm" }
        $result = $lines | Where-Object { $_ -match 'layout-sha=' } | ForEach-Object { $_ -replace '^.*layout-sha=', '' }
        if ($arm -eq 'previous') { $geometry = $result }
        if (!$result -or $geometry -cne $result) { throw "Geometry changed in $arm" }
    }
    foreach ($pair in 1..6) {
        foreach ($arm in $order) {
            Write-Output "Cache $pair, $arm"
            & "$tmp/text-$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkCommentShape$' '-test.benchtime=300ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed shaping comparison $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentLimit$/Unique$' '-test.benchtime=1x' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed limit comparison $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay$/(Normal|Opening|Dense)/Unique$' '-test.benchtime=1x' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed replay comparison $arm" }
        }
        $order = @($order[1], $order[2], $order[3], $order[0])
    }

    # Count rasterizations and unavailable atlas slots in a separate,
    # untimed player. The instrumented build still calls the normal painter.
    $file='dependencies/mygo/internal/text/label_phases.go'
    $txt=Get-Content $file -Raw
    $txt=$txt.Replace('type labelCache struct {', 'type labelCache struct {aliasStudy;requests,hits,failed,failedBytes [2]int;')
    $txt=$txt.Replace('clear(s.glyphHints[:])','var i int; if color {i=1};println("failures",i,s.frame,h.requests[i],h.hits[i],h.failed[i],h.failedBytes[i]);h.requests[i],h.hits[i],h.failed[i],h.failedBytes[i]=0,0,0,0;clear(s.glyphHints[:])')
    $txt=$txt.Replace('old, ok := c.entries[k]','var i int; if color { i=1 };h.requests[i]++;old, ok := c.entries[k]')
    $txt=$txt.Replace('g := old.image','h.hits[i]++; g := old.image')
    $txt=$txt.Replace('if !fit {','if !fit { h.failed[i]++;h.failedBytes[i]+=int(g.W)*int(g.H)*a.BPP;')
    $txt=$txt.Replace('return s.engine().glyph(key.font, key.id, scale, dx, key.shade, key.subpixel && key.stroke == 0)','b:=s.engine().glyph(key.font,key.id,scale,dx,key.shade,key.subpixel && key.stroke==0); h.record(key,scale,b); return b')
    $txt=$txt.Replace('func (h *labelCache) expire(frame uint64) {','func (h *labelCache) expire(frame uint64) {if frame==299 || frame==1 {r:=&h.aliasStudy; println("aliases",frame,r.size,r.all,r.fresh,r.repeat,r.copied,r.shifted,r.strokes,r.oldStrokes,r.canonStrokes)};')
    $txt+=@'
// Measure only observed fractional positions. No changes to the rendered image.
type aliasStudy struct {
    images map[retryKey]bitmap
    size int
    all,fresh,repeat,copied,shifted,strokes,oldStrokes,canonStrokes int
}

func (r *aliasStudy) record(key glyphKey,scale float32,b bitmap) {
    if len(b.pix)==0 || !key.subpixel || b.color || b.w>200 || b.h>200 {return}
    if r.images==nil {r.images=make(map[retryKey]bitmap)}
    k:=retryKey{key,scale}
    r.all++
    if key.stroke!=0 {r.strokes++}
    if _,ok:=r.images[k];ok {
        r.repeat++
        if key.stroke!=0 {r.oldStrokes++}
        return
    }
    r.fresh++
    if r.size>128<<20{return}
    r.size+=len(b.pix)
    first:=b
    first.pix=append([]byte{},b.pix...)
    r.images[k]=first
    prev:=k
    for x:=uint8(0);x<6;x++{
        if x==key.subX {continue}
        prev.glyph.subX=x
        old,ok:=r.images[prev]
        if !ok || old.top!=b.top || old.h!=b.h {continue}
        if key.stroke!=0 {
            if old.w==b.w && string(old.pix)==string(b.pix){r.canonStrokes++;return}
            continue
        }
        if !b.subpixel || !old.subpixel || x%2!=key.subX%2 {continue}
        if old.w==b.w && string(old.pix)==string(b.pix) {r.copied++;return}
        offset:=3*(b.left-old.left)+(int(x)-int(key.subX))/2
        if canShift(old,b,offset){r.shifted++;return}
    }
}

func canShift(a,b bitmap,off int) bool {
    for y:=0;y<b.h;y++{
        row:=a.pix[4*y*a.w:][:4*a.w]
        dst:=b.pix[4*y*b.w:][:4*b.w]
        for x:=0;x<3*b.w;x++{
            var v byte
            j:=x+off
            if j>=0 && j<a.w*3 {v=row[4*(j/3)+j%3]}
            if v!=dst[4*(x/3)+x%3] {return false}
        }
        for x:=0;x<len(dst);x+=4 {
            if dst[x+3]!=byte((uint16(dst[x])+uint16(dst[x+1])+uint16(dst[x+2])+1)/3){return false}
        }
    }
    return true
}

'@
    $txt|Set-Content "$tmp/phase.go"
    $ov=@{}
    $ov[(Resolve-Path $file).Path]="$tmp/phase.go"
    @{Replace=$ov}|ConvertTo-Json|Set-Content "$tmp/phase.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/phase.json" -tags mygo_danmaku_render -c -o "$tmp/phase.exe" .
    if ($LASTEXITCODE) { throw 'Cannot build diagnostic' }
    & "$tmp/phase.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay(FullHD)?/Opening/CJK$' '-test.benchtime=1x'
    if ($LASTEXITCODE) { throw 'Cannot measure glyph availability' }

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
