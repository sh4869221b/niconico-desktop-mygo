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

    # Compare graphics instance construction for the same player scenes.
    $reference = 'cc67b0fb4d78a36707baca4da81f5f504fc7aee3'
    git fetch --no-tags --depth=1 origin $reference
    if ($LASTEXITCODE) { throw "Cannot fetch $reference" }
    New-Item -ItemType Directory "$tmp/previous" -Force | Out-Null
    git archive -o "$tmp/previous.tar" $reference
    if ($LASTEXITCODE) { throw "Cannot export $reference" }
    tar -xf "$tmp/previous.tar" -C "$tmp/previous"
    if ($LASTEXITCODE) { throw "Cannot unpack $reference" }
    @'
package ui
import (
    "github.com/egoist/mygo/internal/gpu"
    "github.com/egoist/mygo/internal/scene"
)
type MeasureBuilder struct{ b gpu.Builder; gen,ver [2]uint64 }
func imageID(i *scene.Image) uintptr {return uintptr(i.ID())}
func (m *MeasureBuilder) Build(s *scene.Scene)(batches,instances,dirty int){
    m.b.Classes=true
    m.b.Build(s,imageID)
    for i,a:=range []*scene.Atlas{s.MaskAtlas,s.ColorAtlas}{
        if a==nil{continue}
        rects,full:=a.Changes(m.gen[i],m.ver[i])
        if full{ dirty+=a.W*a.H*a.BPP }
        for _,rc:=range rects{dirty+=rc.Dx()*rc.Dy()*a.BPP}
        m.gen[i],m.ver[i]=a.Generation(),a.Version()
    }
    return len(m.b.Batches),len(m.b.Instances)*gpu.InstanceSize,dirty
}

'@ | Set-Content "$tmp/measure.go"
    @'
package main
import (
 "testing"
 "time"
 "image"
 "slices"
 "github.com/egoist/mygo/ui"
)
func BenchmarkGPUProbe(b *testing.B) {
 for _,cfg:=range []struct{name string;step,burst int;kind string}{{"Normal",200,0,"Unique"},{"Opening",40,112,"Unique"},{"OpeningCJK",40,112,"CJK"},{"Dense",10,0,"Unique"}}{
 b.Run(cfg.name,func(b *testing.B){
 w:=replayCommentRequest(b,commentReplayJSON(1200,cfg.step,cfg.burst,cfg.kind))
 rows,err:=nativeComments(b.Context(),w);if err!=nil{b.Fatal(err)}
 stream,err:=ui.NewVideoPlayer(danmakuTestVideo{image.NewRGBA(image.Rect(0,0,64,36))});if err!=nil{b.Fatal(err)};defer stream.Close()
 n:=&nativePlayer{stream:stream,recorded:true,showComments:true,stagedComments:&nativeCommentData{rows:rows,cues:makeDanmakuCues(rows)}}
 p:=&playerWindow{native:n};app:=&browser{player:p}
 rec:=ui.NewRecorder(func(c *ui.Context){app.drawPlayer(p,c)},ui.RecorderOptions{Width:1280,Height:720});defer rec.Close()
 var builder ui.MeasureBuilder
 _,inStart,dirtyStart:=builder.Build(rec.Frame(0));var batches,ins,dirty,ops,glyphs int
 const frames=300
 times:=make([]int64,frames);totals:=make([]int64,frames)
 now:=replayClock(b); b.ResetTimer()
 for i:=range frames{
   t:=now();scene:=rec.Frame(time.Duration(i+1)*time.Second/60);start:=now()
   bt,in,d:=builder.Build(scene);times[i]=int64(now()-start);totals[i]=int64(now()-t);ops+=len(scene.Ops);glyphs+=len(scene.Glyphs)
   batches+=bt;ins+=in;dirty+=d
 }
 b.StopTimer()
 slices.Sort(times);slices.Sort(totals)
 for k,v:=range map[string]int{"initial-ins":inStart,"initial-dirty":dirtyStart,"batches":batches/frames,"ops":ops/frames,"glyphs":glyphs/frames,"inst-B":ins/frames,"dirty-B":dirty/frames,"build-us":int(times[149]/1000),"p95build-us":int(times[284]/1000),"p95full-us":int(totals[284]/1000)}{b.ReportMetric(float64(v),k)}
 })
 }
}

'@ | Set-Content "$tmp/measure_test.go"
    foreach ($arm in 'previous','head') {
        if ($arm -eq 'previous') { Push-Location "$tmp/previous" }
        try {
            $ov = @{}
            $ov[(Join-Path $PWD.Path 'dependencies/mygo/ui/measure_gpu.go')] = "$tmp/measure.go"
            $ov[(Join-Path $PWD.Path 'gpuprobe_test.go')] = "$tmp/measure_test.go"
            @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/groups.json"
            go test -mod=readonly -buildvcs=false "-overlay=$tmp/groups.json" -c -o "$tmp/group-$arm.exe" .
            if ($LASTEXITCODE) { throw "Cannot build group $arm" }
        } finally { if ($arm -eq 'previous') { Pop-Location } }
    }
    foreach ($pair in 1..7) {
        $order = if ($pair % 2) { 'previous','head' } else { 'head','previous' }
        foreach ($arm in $order) {
            Write-Output "Groups $pair, $arm"
            & "$tmp/group-$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkGPUProbe/(Normal|Opening|Dense)$' '-test.benchtime=1x' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed group comparison $arm" }
        }
    }

    # Compare how many old glyphs need copying and which recent
    # positions help a 1080p opening under the same 4 MiB cap.
    $src = (Resolve-Path 'native_danmaku_pipeline_bench_test.go').Path
    $phase = (Resolve-Path 'dependencies/mygo/internal/text/label_phases.go').Path
    $atlas = (Resolve-Path 'dependencies/mygo/internal/scene/atlas.go').Path
    (Get-Content $src -Raw).Replace('Width: 1280, Height: 720','Width: 1920, Height: 1080') | Set-Content "$tmp/large.go"
    $txt = Get-Content $phase -Raw
    $txt = $txt.Replace('package text', 'package text; import "flag"')
    $txt = $txt.Replace('recent := func(key', 'minAge,maxAge:=uint64(1),uint64(4); var bytesAt [5]int; recent := func(key')
    $txt = $txt.Replace('e.used != s.frame && s.frame-e.used <= 4', 's.frame-e.used>=minAge && s.frame-e.used<=maxAge')
    $txt = $txt.Replace('if recent(k, e) {', 'if recent(k, e) {bytesAt[s.frame-e.used]+=int(e.W)*int(e.H)*a.BPP;')
    $txt = $txt.Replace('const maxBytes = 4 << 20', @'
    const maxBytes = 4 << 20
    if total>maxBytes {
       switch *ageTest {
       case "recent":
         for total>maxBytes && maxAge>1 {total-=bytesAt[maxAge]; maxAge--}
       case "older":
         for total>maxBytes && minAge<4 {total-=bytesAt[minAge]; minAge++}
       case "largest":
         best,low,high:=0,0,0
         for i:=1;i<=4;i++ {
           chunk:=0
           for j:=i;j<=4;j++ {
              chunk+=bytesAt[j]
              if chunk<=maxBytes&&chunk>best {best,low,high=chunk,i,j}
           }
         }
         total=best
         minAge,maxAge=uint64(low),uint64(high)
       }
    }
'@)
    $txt = $txt.Replace('*c = phaseCache{}','if *ageTest=="largest"||*ageTest=="recent"||*ageTest=="older" {clear(c.entries); c.pixels=c.pixels[:0]}else{*c=phaseCache{}}')
    $txt += 'var ageTest = flag.String("ageStudy", "previous", "")'
    $txt | Set-Content "$tmp/phase.go"
    $txt = Get-Content $atlas -Raw
    $txt = $txt.Replace('package scene', 'package scene; import "flag"')
    $from = $txt.IndexOf('// A dense frame')
    $until = $txt.IndexOf('a.shelves, a.bottom = plan.shelves')
    $stage = @'
if *moveTest=="tail" {
    // Only rows [0,plan.bottom) can overwrite a source. Keep those
 // in order, and copy lower rows straight to their destination.
 size:=0
 for _,r:=range rects { if r.Min.Y<plan.bottom{size+=r.Dx()*r.Dy()*a.BPP} }
 saved:=make([]byte,0,size)
 for _,r:=range rects {
    if r.Min.Y>=plan.bottom{continue}
    row:=r.Dx()*a.BPP
    for j:=range r.Dy(){
        src:=((r.Min.Y+j)*a.W+r.Min.X)*a.BPP
        saved=append(saved,a.Pix[src:][:row]...)
    }
 }
 cut:=plan.bottom*a.W*a.BPP
 clear(a.Pix[:cut])
 for i,r:=range rects {
    row:=r.Dx()*a.BPP
    from,pitch:=saved,row
    if r.Min.Y<plan.bottom{
       saved=saved[row*r.Dy():]
    }else{
       from=a.Pix[(r.Min.Y*a.W+r.Min.X)*a.BPP:]
       pitch=a.W*a.BPP
    }
    for j:=range r.Dy(){
       dst:=((pos[i].Y+j)*a.W+pos[i].X)*a.BPP
       copy(a.Pix[dst:][:row],from[j*pitch:][:row])
    }
 }
 clear(a.Pix[cut:])

    }else{
       size:=0
       for _,r:=range rects {size+=r.Dx()*r.Dy()*a.BPP}
       if *moveTest!="compact" || !a.compactRows(rects,order,pos,plan.bottom,size){
       saved := make([]byte, 0, size)
	for _, r := range rects {
		row := r.Dx() * a.BPP
		for j := 0; j < r.Dy(); j++ {
			src := ((r.Min.Y+j)*a.W + r.Min.X) * a.BPP
			saved = append(saved, a.Pix[src:][:row]...)
		}
	}
	clear(a.Pix)
	for i, r := range rects {
		row := r.Dx() * a.BPP
		for j := 0; j < r.Dy(); j++ {
			dst := ((pos[i].Y+j)*a.W + pos[i].X) * a.BPP
			copy(a.Pix[dst:][:row], saved[:row])
			saved = saved[row:]
		}
	}

       }
    }

'@
    $extra = @'
// Try to use the bottom of this atlas as scratch. Each source shelf
// is traversed from bottom right, so compaction into the tail cannot
// overwrite pixels that have yet to be read. A second traversal uses
// the same order to restore the rows at their new positions.
func (a *Atlas) compactRows(rects []image.Rectangle, order []int,pos []image.Point,bottom,size int) bool {
    cut:=len(a.Pix)-size
    if cut < bottom*a.W*a.BPP{return false}
    slices.SortFunc(order,func(i,j int)int{
      x,y:=rects[i],rects[j]
      return cmp.Or(cmp.Compare(y.Min.Y,x.Min.Y),cmp.Compare(y.Min.X,x.Min.X))
    })
    // Require nonoverlapping shelves. Fall back to a separate copy
    // when the caller is repacking arbitrary subrectangles.
    edge,y1,y0:=a.W,a.H,a.H
    for _,i:=range order {
        r:=rects[i]
        if r.Min.Y!=y0 { edge,y1,y0=a.W,y0,r.Min.Y }
        if r.Max.X>edge||r.Max.Y>y1{return false}
        edge=r.Min.X
    }
    for pass:=range 2 {
       if pass==1 {clear(a.Pix[:cut])}
       tail:=len(a.Pix)
       for i:=0;i<len(order);{
          first,h,y:=i,0,rects[order[i]].Min.Y
          for i<len(order)&&rects[order[i]].Min.Y==y { h=max(h,rects[order[i]].Dy());i++}
          for row:=h-1;row>=0;row--{
             for _,k:=range order[first:i]{
                r:=rects[k]
                if row>=r.Dy(){continue}
                width:=r.Dx()*a.BPP
                tail-=width
                if pass==0{
                   src:=((r.Min.Y+row)*a.W+r.Min.X)*a.BPP
                   copy(a.Pix[tail:][:width],a.Pix[src:])
                }else{
                   dst:=((pos[k].Y+row)*a.W+pos[k].X)*a.BPP
                   copy(a.Pix[dst:][:width],a.Pix[tail:])
                }
             }
          }
       }
    }
    clear(a.Pix[cut:])
    return true
}

var moveTest = flag.String("moveStudy","previous","")
'@
    ($txt.Substring(0,$from) + $stage + $txt.Substring($until) + $extra) | Set-Content "$tmp/store.go"
    $ov = @{}
    $ov[$src] = "$tmp/large.go"
    $ov[$phase] = "$tmp/phase.go"
    $ov[$atlas] = "$tmp/store.go"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/large.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/large.json" -tags mygo_danmaku_render -c -o "$tmp/large.exe" .
    if ($LASTEXITCODE) { throw 'Cannot compile 1080p study' }
    $order = @('previous','tail','compact','recent','older','largest')
    foreach ($pair in 1..5) {
        foreach ($arm in $order) {
            Write-Output "Cache $pair, $arm"
            & "$tmp/large.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay/Opening/CJK$' '-test.benchtime=1x' '-test.benchmem' "-ageStudy=$arm" "-moveStudy=$arm"
            if ($LASTEXITCODE) { throw "Failed opening comparison $arm" }
        }
        $order = @($order[1..5]) + @($order[0])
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
