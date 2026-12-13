# Run from this checkout with the reference commit available in Git.
# All comment responses and video frames are synthetic. No login, network
# playback or installed app is required. On Windows, -RenderD3D11 also
# draws the full sequences in a hidden window, using WARP if necessary.
# -FullHD repeats the player scenarios at 1920x1080, tests 15,000
# simultaneous comments and replays a 12-second stream of CJK text.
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
    Copy-Item native_danmaku_mixed_test.go "$tmp/base/"
    Copy-Item dependencies/mygo/ui/mixed_testscene.go "$tmp/base/dependencies/mygo/ui/"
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
    if ($images.base.Count -ne 60 -or ($images.base -join '|') -cne ($images.head -join '|')) {
        $images.base
        $images.head
        throw 'Different danmaku sequence'
    }
    Write-Output 'All 60 frame hashes and active counts match.'

    if ($FullHD) {
        function Test-FirstSet($case,$kind,$tag) {
            $reference = $null
            $frames=@()
            foreach ($arm in 'base','base','head','head') {
                $params=@('-test.run','^TestDanmakuMixedTimeline$','-test.v','-mixedstart',"-mixedprobe=$kind","-mixedtag=$tag")
                if ($case -ne 'parallel') { $params+='-mixedlock' }
                $lines=& "$tmp/$arm.exe" @params
                if ($LASTEXITCODE) { $lines | Select-Object -Last 5; throw "Cannot check the first frame for $arm" }
                $hashes = @($lines | Where-Object { $_ -match 'char=' } | ForEach-Object { $_ -replace '^.*char=', 'char=' })
                $img = @( $lines | Where-Object { $_ -match 'mixed=' } | ForEach-Object { $_ -replace '^.*mixed=', 'mixed=' } )
                $frames += $img[0]
                if ($null -eq $reference) { $reference=$hashes; continue }
                $bad=0
                for ($idx=0; $idx -lt $hashes.Count; $idx++) {
                    if ($hashes[$idx] -cne $reference[$idx]) {
                        $bad++
                        if ($bad -le 3) {
                            Write-Output "Different $case $kind $tag origin $($reference[$idx])"
                            Write-Output "Different $case $kind $tag $arm $($hashes[$idx])"
                        }
                    }
                }
                Write-Output "Different images $case $kind $tag $arm $bad of $($hashes.Count)"
            }
            if (($frames|Sort-Object -Unique).Count -gt 1) { Write-Output "Frame-level difference $case $kind $tag" }
        }
        Test-FirstSet 'parallel' 'all' 0
        $env:GOMAXPROCS = '1'
        foreach ($kind in 'all','text','emoji','neutral','han','latin','digits') { Test-FirstSet 'locked' $kind 0 }
        foreach ($tag in 0..18) { Test-FirstSet 'line' 'one' $tag }
        $env:GOMAXPROCS = '2'
        $mixed = @{}
        $arms = @('base','head','repeat')
        # Check both a new process and a repeat on the same runner.
        foreach ($arm in $arms) {
            $exe = switch ($arm) { 'repeat' { 'base' } 'repeat-ordered' { 'ordered-base' } default { $arm } }
            Write-Output "Multilingual software frames, $arm"
            $lines = & "$tmp/$exe.exe" '-test.run' '^TestDanmakuMixedTimeline$' '-test.v' '-mixedlock'
            if ($LASTEXITCODE) { $lines; throw "Failed mixed timeline $arm" }
            $mixed[$arm] = @($lines | Where-Object { $_ -match 'mixed=' } | ForEach-Object { $_ -replace '^.*mixed=', 'mixed=' })
            if ($mixed[$arm].Count -ne 420) { throw "Expected 420 frames for $arm" }
        }
        $mismatch = $false
        foreach ($arm in $arms[1..($arms.Count-1)]) {
            $left = if ($arm -in @('ordered-head','repeat-ordered')) { 'ordered-base' } else { 'base' }
            $bad = 0
            for ($frame=0; $frame -lt 420; $frame++) {
                $a = $mixed[$left][$frame]
                $b = $mixed[$arm][$frame]
                if ($a -cne $b) {
                    $bad++
                    if ($bad -le 3) { Write-Output "$left $a"; Write-Output "$arm $b" }
                    $beforeFields=$a.Split(' ')
                    $afterFields=$b.Split(' ')
                    $which=@()
                    foreach ($i in 0..($beforeFields.Count-1)) {
                        if ($beforeFields[$i] -cne $afterFields[$i]) { $which+=$beforeFields[$i].Split('=')[0] }
                    }
                    Write-Output "Mismatch $arm $frame $which"
                }
            }
            Write-Output "Mixed difference between $left and $arm in $bad of 420 frames"
            if ($bad -gt 0) { $mismatch = $true }
        }
        if ($mismatch) { throw 'Different layouts, styles or software pixels across mixed timelines' }
        Write-Output 'All 420 mixed layout and software pixel hashes match.'
    }

    $playback = if ($FullHD) {
        '^Benchmark(NativeCommentReplay(FullHD)?|NativeCommentLimit|DanmakuPreparedStart|DanmakuSubtitles)$'
    } else {
        '^Benchmark(NativeCommentReplay|DanmakuPreparedStart|DanmakuSubtitles)$'
    }
    $layouts = $null
    $expected = $null
    $checks = if ($FullHD) { 20 } else { 11 }
    if ($RenderD3D11 -and $FullHD) {
    # Compare uploads from the same dirty history. Then queue actual
    # player frames and time syncAtlas inside the renderer without a
    # blocking readback on each frame. All overlays are test-only.
    $sourcePath=(Resolve-Path 'dependencies/mygo/internal/scene/atlas.go').Path
    $source=(Get-Content $sourcePath -Raw).Replace("`r`n","`n")
    $gpuPath=(Resolve-Path 'dependencies/mygo/internal/gpu/d3d11/d3d11.go').Path
    $gpu=(Get-Content $gpuPath -Raw).Replace("`r`n","`n")
    $framesPath=(Resolve-Path 'dependencies/mygo/internal/gpu/d3d11/offscreen.go').Path
    $frames=(Get-Content $framesPath -Raw).Replace("`r`n","`n")
    $testsPath=(Resolve-Path 'native_danmaku_d3d11_windows_test.go').Path
    $tests=(Get-Content $testsPath -Raw).Replace("`r`n","`n")
    $gpu=$gpu.Replace(('type Renderer struct {').Replace("`r`n","`n"), @'
type Renderer struct {studyBefore,studyAfter func();studyInstance func(int);
'@)
    $gpu=$gpu.Replace(('if n := len(b.Instances); n > 0 {').Replace("`r`n","`n"), @'
if n := len(b.Instances); n > 0 {if b==&r.b && r.studyInstance!=nil{r.studyInstance(0)}
'@)
    $gpu=$gpu.Replace(('call(r.ctx, ctxUnmap, r.instBuf, 0)').Replace("`r`n","`n"), @'
call(r.ctx, ctxUnmap, r.instBuf, 0);if b==&r.b && r.studyInstance!=nil{r.studyInstance(n*gpu.InstanceSize)}
'@)
    $gpu=$gpu.Replace(('if err := r.syncAtlas(&r.mask, s.MaskAtlas, formatR8Unorm); err != nil {').Replace("`r`n","`n"), @'
if r.studyBefore!=nil{r.studyBefore()};if err := r.syncAtlas(&r.mask, s.MaskAtlas, formatR8Unorm); err != nil {
'@)
    $gpu=$gpu.Replace(('r.atlases = [2]*scene.Atlas{s.MaskAtlas, s.ColorAtlas}').Replace("`r`n","`n"), @'
if r.studyAfter!=nil{r.studyAfter()};r.atlases = [2]*scene.Atlas{s.MaskAtlas, s.ColorAtlas}
'@)
    $frames+="`n"+@'

func(f *Frames)StudyWatch(start,stop func(),inst func(int)){ f.r.studyBefore,f.r.studyAfter,f.r.studyInstance=start,stop,inst }
func(f *Frames)StudyUpload(s *scene.Scene)error{
 r:=f.r
 if err:=r.syncAtlas(&r.mask,s.MaskAtlas,formatR8Unorm);err!=nil{return err}
 return r.syncAtlas(&r.color,s.ColorAtlas,formatR8G8B8A8Unorm)
}
'@
    $tests=$tests.Replace(('func recordPlayer(t *testing.T,').Replace("`r`n","`n"), @'
func recordPlayer(t testing.TB,
'@)
    $tests+="`n"+@'
// Exercise the normal renderer without inter-frame readbacks. Observe
// the two syncAtlas calls in place, including any waits on earlier work.
func BenchmarkQueuedCommentDraw(b *testing.B) {
 runtime.LockOSThread()
 defer runtime.UnlockOSThread()
 for _,cfg:=range renderScenes {
  if cfg.name=="DenseCJK"||cfg.name=="DenseFullHD" {queuedCommentDraw(b,cfg)}
 }
}
func queuedCommentDraw(b *testing.B,cfg replayScene){
 renderer,err:=ui.NewTestFrames(cfg.width,cfg.height)
 if err!=nil{b.Fatal(err)}
 defer renderer.Release()
 n,rec:=recordPlayer(b,cfg)
 defer n.stream.Close()
 defer rec.Close()
 now:=replayClock(b)
 first:=rec.Frame(0)
 if err:=renderer.Draw(first);err!=nil{b.Fatal(err)}
 pixels:=make([]byte,cfg.width*cfg.height*4)
 if err:=renderer.Read(pixels,cfg.width,cfg.height);err!=nil{b.Fatal(err)}
 var began,elapsed,total time.Duration
 var clocked,uploads,instanceBytes int
 var instanceStart,instanceTime,instanceTotal time.Duration
 renderer.StudyWatch(func(){began=now()},func(){elapsed=now()-began;total+=elapsed;clocked++},func(bytes int){
 if bytes==0{instanceStart=now();return}
 instanceTime=now()-instanceStart;instanceTotal+=instanceTime;uploads++;instanceBytes+=bytes
 })
 var submit,sync,instances [300]time.Duration
 active,glyphs:=0,0
 start:=now()
 for i:=1;i<=300;i++ {
  before:=now()
  frame:=rec.Frame(time.Duration(i)*time.Second/60)
  if err:=renderer.Draw(frame);err!=nil{b.Fatal(err)}
  submit[i-1]=now()-before
  sync[i-1]=elapsed
  instances[i-1]=instanceTime
  active+=len(n.danmaku.active)
  glyphs+=len(frame.Glyphs)
 }
 if err:=renderer.Read(pixels,cfg.width,cfg.height);err!=nil{b.Fatal(err)}
 all:=now()-start
 if active!=cfg.active||clocked!=300||uploads!=300{b.Fatal(active,clocked,uploads)}
 slices.Sort(submit[:]);slices.Sort(sync[:]);slices.Sort(instances[:])
 b.Logf("Queue h=%d active=%d glyphs=%d us=%d p95=%d p99=%d max=%d sync=%d s95=%d s99=%d smax=%d bytes=%d isum=%d i95=%d i99=%d imax=%d",cfg.height,active,glyphs,all.Microseconds(),submit[284].Microseconds(),submit[296].Microseconds(),submit[299].Microseconds(),total.Microseconds(),sync[284].Microseconds(),sync[296].Microseconds(),sync[299].Microseconds(),instanceBytes,instanceTotal.Microseconds(),instances[284].Microseconds(),instances[296].Microseconds(),instances[299].Microseconds())
}

'@
    $suite=$tests
    $suite+="`n"+@'
var historyRun int
func BenchmarkDirtyAtlas(b *testing.B){
 runtime.LockOSThread()
 defer runtime.UnlockOSThread()
 historyRun++
 for _,cfg:=range renderScenes {
  if cfg.kind=="CJK" {dirtyAtlas(b,cfg)}
 }
}
func dirtyAtlas(b *testing.B,cfg replayScene){
 n,rec:=recordPlayer(b,cfg)
 defer n.stream.Close()
 defer rec.Close()
 now:=replayClock(b)
 frame:=rec.Frame(0)
 mask,color:=frame.MaskAtlas,frame.ColorAtlas
 mg,cg,mv,cv:=mask.Generation(),color.Generation(),mask.Version(),color.Version()
 plans:=[...]int{512,768,1024,2048,4,8,16,32}
 var elapsed [len(plans)]time.Duration
 var bytes,all [len(plans)]int64
 var calls,over [len(plans)]int
 var upload [len(plans)]func()error
 for q:=range plans{
  j:=(q+historyRun)%len(plans)
  renderer,err:=ui.NewTestFrames(cfg.width,cfg.height)
  if err!=nil{b.Fatal(err)}
  defer renderer.Release()
  upload[j]=func()error{return renderer.StudyUpload(frame)}
  if err:=upload[j]();err!=nil{b.Fatal(err)}
 }
 bursts,active,peak:=0,0,0
 for i:=1;i<=300;i++{
  frame=rec.Frame(time.Duration(i)*time.Second/60)
  active+=len(n.danmaku.active)
  burst:=mg==mask.Generation()&&cg==color.Generation()&&(mask.Version()-mv>32||color.Version()-cv>32)
  if burst{bursts++}
  if mg==mask.Generation(){peak=max(peak,int(mask.Version()-mv))}
  if cg==color.Generation(){peak=max(peak,int(color.Version()-cv))}
  for q:=range plans{
   j:=(i+q+historyRun)%len(plans)
   mask.StudyPlan,color.StudyPlan=plans[j],plans[j]
   start:=now()
   err:=upload[j]()
   spent:=now()-start
   if err!=nil{b.Fatal(err)}
   rc,full:=mask.Changes(mg,mv)
   size:=textureUpdateBytes(rc,full,len(mask.Pix),mask.BPP)
   count:=countTransfers(rc,full)
   if full&&mg==mask.Generation(){over[j]++}
   rc,full=color.Changes(cg,cv)
   size+=textureUpdateBytes(rc,full,len(color.Pix),color.BPP)
   count+=countTransfers(rc,full)
   if full&&cg==color.Generation(){over[j]++}
   all[j]+=size
   if burst{elapsed[j]+=spent;bytes[j]+=size;calls[j]+=count}
  }
  mg,cg,mv,cv=mask.Generation(),color.Generation(),mask.Version(),color.Version()
 }
 if active!=cfg.active||bursts==0{b.Fatal(active,bursts)}
 for j,plan:=range plans{b.Logf("Tape scene=%s run=%d plan=%d frames=%d peak=%d us=%d bytes=%d calls=%d total=%d lost=%d",cfg.name,historyRun,plan,bursts,peak,elapsed[j].Microseconds(),bytes[j],calls[j],all[j],over[j])}
}

'@
    $compact=$source
    $compact=$compact.Replace(('log     []image.Rectangle').Replace("`r`n","`n"), @'
log     []atlasChange
'@)
    $compact=$compact.Replace(('type shelf struct').Replace("`r`n","`n"), @'
// Atlas positions fit in 16 bits. A larger history can still use
// less space than 512 full image.Rectangles on desktop targets.
type atlasChange struct{ x, y, right, bottom uint16 }

func (r atlasChange) rect() image.Rectangle {
	return image.Rectangle{Min: image.Point{X: int(r.x), Y: int(r.y)}, Max: image.Point{X: int(r.right), Y: int(r.bottom)}}
}

type shelf struct
'@)
    $compact=$compact.Replace(('const atlasLog = 512').Replace("`r`n","`n"), @'
const atlasLog = 1024
'@)
    $compact=$compact.Replace(('uploadBands(recent []image.Rectangle)').Replace("`r`n","`n"), @'
uploadBands(recent []atlasChange)
'@)
    $compact=$compact.Replace(('for _, r := range recent {').Replace("`r`n","`n"), @'
for _, update := range recent {
r:=update.rect()
'@)
    $compact=$compact.Replace(('a.log = append(a.log, r)').Replace("`r`n","`n"), @'
// A caller may construct an atlas wider than MaxAtlasSize. Drop
	// earlier history across a change we cannot represent exactly.
	if r.Max.X > 65535 || r.Max.Y > 65535 || r.Min.X < 0 || r.Min.Y < 0 {
		a.log = a.log[:0]
		return
	}
	a.log = append(a.log, atlasChange{uint16(r.Min.X), uint16(r.Min.Y), uint16(r.Max.X), uint16(r.Max.Y)})
'@)
    $adjacent=$compact
    $adjacent=$adjacent.Replace(('area, n := 0, 0
	for _, r := range bands {
		if !r.Empty() {
			area += r.Dx() * r.Dy()
			n++
		}
	}
	const bytesPerCall = 32 << 10
	if n <= 1 || (union.Dx()*union.Dy()-area)*a.BPP <= (n-1)*bytesPerCall {
		return []image.Rectangle{union}
	}
	result := make([]image.Rectangle, 0, n)
	for _, r := range bands {
		if !r.Empty() {
			result = append(result, r)
		}
	}
	return result').Replace("`r`n","`n"), @'
area, n := 0, 0
	const bytesPerCall = 32 << 10
	for _, r := range bands {
		if r.Empty() {
			continue
		}
		if n > 0 {
			p := bands[n-1]
			larger := p.Union(r)
			extra := larger.Dx()*larger.Dy() - p.Dx()*p.Dy() - r.Dx()*r.Dy()
			if extra*a.BPP <= 16<<10 {
				bands[n-1] = larger
				area += extra + r.Dx()*r.Dy()
				continue
			}
		}
		bands[n] = r
		n++
		area += r.Dx() * r.Dy()
	}
	if n <= 1 || (union.Dx()*union.Dy()-area)*a.BPP <= (n-1)*bytesPerCall {
		return []image.Rectangle{union}
	}
	return slices.Clone(bands[:n])
'@)
    $matrix=$adjacent
    $matrix=$matrix.Replace(('type Atlas struct {').Replace("`r`n","`n"), @'
type Atlas struct{StudyPlan int; seen [4]int;
'@)
    $matrix=$matrix.Replace(('const atlasLog = 1024').Replace("`r`n","`n"), @'
const atlasLog = 2048
'@)
    $matrix=$matrix.Replace(('a.log = a.log[:0]').Replace("`r`n","`n"), @'
a.seen=[4]int{};a.log=a.log[:0]
'@)
    $matrix=$matrix.Replace(('a.log = append(a.log, atlasChange').Replace("`r`n","`n"), @'
for j,cap:=range [...]int{512,768,1024,2048}{
 a.seen[j]++
 if a.seen[j]>cap{a.seen[j]=cap*3/4}
}
a.log = append(a.log, atlasChange
'@)
    $matrix=$matrix.Replace(('if n > uint64(len(a.log)) {').Replace("`r`n","`n"), @'
kept:=a.seen[2]
switch a.StudyPlan{case 512:kept=a.seen[0];case 768:kept=a.seen[1];case 2048:kept=a.seen[3]}
if n>uint64(len(a.log))||n>uint64(kept){
'@)
    $matrix=$matrix.Replace(('if extra*a.BPP <= 16<<10 {').Replace("`r`n","`n"), @'
if a.StudyPlan<512 && extra*a.BPP <= a.StudyPlan<<10 {
'@)

    if (!$matrix.Contains('a.StudyPlan<512') -or !$matrix.Contains('a.seen=[4]int{}') -or !$suite.Contains('BenchmarkDirtyAtlas')) { throw 'Unexpected atlas overlay' }
    $variants=@{original=$source;compact=$compact;adjacent=$adjacent;matrix=$matrix}
    $gpu | Set-Content "$tmp/study-gpu.go"
    $frames | Set-Content "$tmp/study-frames.go"
    foreach ($arm in 'matrix','original','compact','adjacent') {
        $variants[$arm] | Set-Content "$tmp/hist-$arm.go"
        $content = if ($arm -eq 'matrix') { $suite } else { $tests }
        $content | Set-Content "$tmp/hist-$arm-test.go"
        $overlay=@{}
        $overlay[$sourcePath]="$tmp/hist-$arm.go"
        $overlay[$gpuPath]="$tmp/study-gpu.go"
        $overlay[$framesPath]="$tmp/study-frames.go"
        $overlay[$testsPath]="$tmp/hist-$arm-test.go"
        @{Replace=$overlay} | ConvertTo-Json | Set-Content "$tmp/hist-$arm.json"
        if ($arm -ne 'matrix') {
            go test -mod=readonly -buildvcs=false "-overlay=$tmp/hist-$arm.json" github.com/egoist/mygo/internal/scene
            if ($LASTEXITCODE) { throw "Failed scene comparison $arm" }
        }
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/hist-$arm.json" -tags mygo_danmaku_render -c -o "$tmp/hist-$arm.exe" .
        if ($LASTEXITCODE) { throw "Cannot compile transfer comparison $arm" }
    }
    & "$tmp/hist-matrix.exe" '-test.run' '^$' '-test.bench' '^BenchmarkDirtyAtlas$' '-test.benchtime=1x' '-test.count=8'
    if ($LASTEXITCODE) { throw 'Cannot compare alternate update histories' }
    Push-Location "$tmp/base"
    try {
        $overlay=@{}
        $overlay[(Resolve-Path 'dependencies/mygo/internal/gpu/d3d11/d3d11.go').Path]="$tmp/study-gpu.go"
        $overlay[(Resolve-Path 'dependencies/mygo/internal/gpu/d3d11/offscreen.go').Path]="$tmp/study-frames.go"
        $overlay[(Resolve-Path 'native_danmaku_d3d11_windows_test.go').Path]="$tmp/hist-original-test.go"
        @{Replace=$overlay} | ConvertTo-Json | Set-Content "$tmp/hist-reference.json"
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/hist-reference.json" -tags mygo_danmaku_render -c -o "$tmp/hist-reference.exe" .
        if ($LASTEXITCODE) { throw 'Cannot compile the queued baseline' }
    } finally { Pop-Location }
    $order=@('reference','original','compact','adjacent')
    $ref=$null
    foreach ($pair in 1..8) {
        foreach ($arm in $order) {
            Write-Output "Pending $pair, $arm"
            $lines=& "$tmp/hist-$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkQueuedCommentDraw$' '-test.benchtime=1x'
            $lines
            if ($LASTEXITCODE) { throw "Cannot measure queued rendering $arm" }
            $counts=@($lines | Where-Object { $_ -match 'Queue h=' } | ForEach-Object { $_ -replace '^.*Queue (.*?) us=.*$', '$1' })
            if ($null -eq $ref) { $ref=$counts -join '|' }
            if ($counts.Count -ne 2 -or ($counts -join '|') -cne $ref) { throw "Different queued drawing counts $arm" }
        }
        $order=@($order[1..3])+@($order[0])
    }
    # Compare the cost of failed and evicted glyph allocations, then
    # reuse the bookkeeping arrays needed for an atlas repack.
    function Edit-ReplaySource($Text,$Before,$After) {
        if (!$Text.Contains($Before)) { throw "Unrecognized test source $Before" }
        return $Text.Replace($Before,$After)
    }
    function Build-ReplayCase($Name) {
        $recycle=@{}
        foreach ($k in $sources.Keys) {
            $file="$tmp/recycle-$Name-$k.go"
            $sources[$k] | Set-Content $file
            $recycle[$paths[$k]]=$file
        }
        @{Replace=$recycle} | ConvertTo-Json | Set-Content "$tmp/recycle-$Name.json"
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/recycle-$Name.json" github.com/egoist/mygo/internal/text github.com/egoist/mygo/internal/scene
        if ($LASTEXITCODE) { throw "Failed slot tests for $Name" }
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/recycle-$Name.json" -tags mygo_danmaku_render -c -o "$tmp/$Name.exe" .
        if ($LASTEXITCODE) { throw "Cannot build glyph slot test $Name" }
    }
    $sources=@{}
    $paths=@{}
    $paths.raster=(Resolve-Path 'dependencies/mygo/internal/text/raster.go').Path
    $sources.raster=(Get-Content $paths.raster -Raw).Replace("`r`n","`n")
    $paths.layout=(Resolve-Path 'dependencies/mygo/internal/text/layout.go').Path
    $sources.layout=(Get-Content $paths.layout -Raw).Replace("`r`n","`n")
    $paths.atlas=(Resolve-Path 'dependencies/mygo/internal/scene/atlas.go').Path
    $sources.atlas=(Get-Content $paths.atlas -Raw).Replace("`r`n","`n")
    $sources.raster=Edit-ReplaySource $sources.raster (@'
			}
		}
		e = &atlasEntry{GlyphImage: g, scale: scale, used: s.frame}
		if s.failed == failed { // not left out of a full atlas
			s.glyphs[key] = e
		} else {
			if s.outGlyphs == nil {
				s.outGlyphs = map[glyphKey]struct{}{}
			}
			s.outGlyphs[key] = struct{}{}
		}
	}
	e.used = s.frame
'@).Replace("`r`n","`n") (@'
			}
		}
		if s.failed != failed {
			if s.outGlyphs == nil {
				s.outGlyphs = map[glyphKey]struct{}{}
			}
			s.outGlyphs[key] = struct{}{}
			g.Left += carry
			return g
		}
		e = &atlasEntry{GlyphImage: g, scale: scale, used: s.frame}
		s.glyphs[key] = e
	}
	e.used = s.frame
'@).Replace("`r`n","`n")
    Build-ReplayCase late
    $sources.raster=Edit-ReplaySource $sources.raster (@'
	clear(s.glyphs)
	s.glyphHints, s.labels = nil, nil
	s.strokes = strokeKernel{}
}
'@).Replace("`r`n","`n") (@'
	clear(s.glyphs)
	s.glyphHints, s.labels = nil, nil
	s.room = repackSpace{}
	s.strokes = strokeKernel{}
}
'@).Replace("`r`n","`n")
    $sources.raster=Edit-ReplaySource $sources.raster (@'
}

// BeginFrame starts painting a frame: the masks drawn for the previous
// frame alone are forgotten.
'@).Replace("`r`n","`n") (@'
}

type repackSpace struct {
	frame uint64
	spare []*atlasEntry
}

// BeginFrame starts painting a frame: the masks drawn for the previous
// frame alone are forgotten.
'@).Replace("`r`n","`n")
    $sources.raster=Edit-ReplaySource $sources.raster (@'
	if h := s.labels; h != nil {
		h.expire(s.frame)
	}
	clear(s.transient)
'@).Replace("`r`n","`n") (@'
	if h := s.labels; h != nil {
		h.expire(s.frame)
		if s.frame-s.room.frame > 16 {
			s.room = repackSpace{}
		}
	}
	clear(s.transient)
'@).Replace("`r`n","`n")
    $sources.raster=Edit-ReplaySource $sources.raster (@'
	if h := s.labels; h != nil {
		h.save(s, a, color)
	}
	var keep []*atlasEntry
'@).Replace("`r`n","`n") (@'
	if h := s.labels; h != nil {
		h.save(s, a, color)
		s.room.frame = s.frame
	}
	var keep []*atlasEntry
'@).Replace("`r`n","`n")
    $sources.raster=Edit-ReplaySource $sources.raster (@'
		if e.used != s.frame {
			delete(s.glyphs, k)
			continue
		}
'@).Replace("`r`n","`n") (@'
		if e.used != s.frame {
			delete(s.glyphs, k)
			if s.labels != nil && len(s.room.spare) < 4096 {
				s.room.spare = append(s.room.spare, e)
			}
			continue
		}
'@).Replace("`r`n","`n")
    $sources.raster=Edit-ReplaySource $sources.raster (@'
			return g
		}
		e = &atlasEntry{GlyphImage: g, scale: scale, used: s.frame}
		s.glyphs[key] = e
	}
'@).Replace("`r`n","`n") (@'
			return g
		}
		if n := len(s.room.spare); n != 0 {
			e = s.room.spare[n-1]
			s.room.spare[n-1] = nil
			s.room.spare = s.room.spare[:n-1]
		} else {
			e = new(atlasEntry)
		}
		*e = atlasEntry{GlyphImage: g, scale: scale}
		s.glyphs[key] = e
	}
'@).Replace("`r`n","`n")
    $sources.layout=Edit-ReplaySource $sources.layout (@'
	glyphHints   *glyphHints
	labels       labelBitmaps
	strokes      strokeKernel
	places       map[placeKey]placement
'@).Replace("`r`n","`n") (@'
	glyphHints   *glyphHints
	labels       labelBitmaps
	room         repackSpace
	strokes      strokeKernel
	places       map[placeKey]placement
'@).Replace("`r`n","`n")
    Build-ReplayCase spare
    $sources.raster=Edit-ReplaySource $sources.raster (@'
	frame uint64
	spare []*atlasEntry
}
'@).Replace("`r`n","`n") (@'
	frame uint64
	spare []*atlasEntry
	keep  []*atlasEntry
	rects []image.Rectangle
}
'@).Replace("`r`n","`n")
    $sources.raster=Edit-ReplaySource $sources.raster (@'
		s.room.frame = s.frame
	}
	var keep []*atlasEntry
	need := want
	if !color {
'@).Replace("`r`n","`n") (@'
		s.room.frame = s.frame
	}
	keep := s.room.keep[:0]
	need := want
	if !color {
'@).Replace("`r`n","`n")
    $sources.raster=Edit-ReplaySource $sources.raster (@'
		keep = append(keep, e)
	}
	rects := make([]image.Rectangle, len(keep))
	for i, e := range keep {
		rects[i] = image.Rect(int(e.X), int(e.Y), int(e.X)+int(e.W), int(e.Y)+int(e.H))
'@).Replace("`r`n","`n") (@'
		keep = append(keep, e)
	}
	rects := s.room.rects
	if cap(rects) < len(keep) {
		n := len(keep)
		if s.labels != nil && n <= 4096 {
			n = min(4096, n+n/4)
		}
		rects = make([]image.Rectangle, n)
	}
	rects = rects[:len(keep)]
	for i, e := range keep {
		rects[i] = image.Rect(int(e.X), int(e.Y), int(e.X)+int(e.W), int(e.Y)+int(e.H))
'@).Replace("`r`n","`n")
    $sources.raster=Edit-ReplaySource $sources.raster (@'
	a.GrowFor(need*2, size, grow)
	pos, ok := a.Repack(rects)
	if !ok {
		a.Reset()
'@).Replace("`r`n","`n") (@'
	a.GrowFor(need*2, size, grow)
	pos, ok := a.Repack(rects)
	if s.labels != nil {
		if cap(keep) <= 4096 {
			s.room.keep = keep[:0]
		}
		if cap(rects) <= 4096 {
			s.room.rects = rects[:0]
		}
		defer clear(keep)
	}
	if !ok {
		a.Reset()
'@).Replace("`r`n","`n")
    Build-ReplayCase scratch
    $sources.raster=Edit-ReplaySource $sources.raster (@'
	keep  []*atlasEntry
	rects []image.Rectangle
}
'@).Replace("`r`n","`n") (@'
	keep  []*atlasEntry
	rects []image.Rectangle
	plan  scene.RepackBuffer
}
'@).Replace("`r`n","`n")
    $sources.raster=Edit-ReplaySource $sources.raster (@'
	// Shelves waste room: keep the atlas at most half full.
	a.GrowFor(need*2, size, grow)
	pos, ok := a.Repack(rects)
	if s.labels != nil {
		if cap(keep) <= 4096 {
'@).Replace("`r`n","`n") (@'
	// Shelves waste room: keep the atlas at most half full.
	a.GrowFor(need*2, size, grow)
	var scratch scene.RepackBuffer
	plan := &scratch
	if s.labels != nil && len(rects) <= 4096 {
		plan = &s.room.plan
	}
	pos, ok := plan.Repack(a, rects)
	if s.labels != nil {
		if cap(keep) <= 4096 {
'@).Replace("`r`n","`n")
    $sources.atlas=Edit-ReplaySource $sources.atlas (@'
// went, or false, changing nothing, when they do not fit.
func (a *Atlas) Repack(rects []image.Rectangle) ([]image.Point, bool) {
	order := make([]int, len(rects))
	for i := range order {
		order[i] = i
'@).Replace("`r`n","`n") (@'
// went, or false, changing nothing, when they do not fit.
func (a *Atlas) Repack(rects []image.Rectangle) ([]image.Point, bool) {
	var buf RepackBuffer
	return buf.Repack(a, rects)
}

type RepackBuffer struct {
	order []int
	pos   []image.Point
}

func (buf *RepackBuffer) Repack(a *Atlas, rects []image.Rectangle) ([]image.Point, bool) {
	if len(rects) > cap(buf.order) {
		n := len(rects)
		if n <= 4096 {
			n = min(4096, n+n/4)
		}
		buf.order = make([]int, n)
		buf.pos = make([]image.Point, n)
	}
	order := buf.order[:len(rects)]
	for i := range order {
		order[i] = i
'@).Replace("`r`n","`n")
    $sources.atlas=Edit-ReplaySource $sources.atlas (@'
	})
	plan := Atlas{W: a.W, H: a.H, top: a.H}
	pos := make([]image.Point, len(rects))
	for _, i := range order {
		x, y, ok := plan.Alloc(rects[i].Dx(), rects[i].Dy())
'@).Replace("`r`n","`n") (@'
	})
	plan := Atlas{W: a.W, H: a.H, top: a.H}
	pos := buf.pos[:len(rects)]
	for _, i := range order {
		x, y, ok := plan.Alloc(rects[i].Dx(), rects[i].Dy())
'@).Replace("`r`n","`n")
    Build-ReplayCase plan

    $order=@('head','late','spare','scratch','plan')
    $ref=$null
    foreach ($pair in 1..7) {
        foreach ($arm in $order) {
            Write-Output "Recycle $pair, $arm"
            $lines=& "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay(FullHD)?$/(Dense|Opening)$/CJK$' '-test.benchtime=1x' '-test.benchmem'
            $lines
            if ($LASTEXITCODE) { throw "Failed playback using $arm" }
            $counts=@($lines | Where-Object { $_ -match 'frame-counts=' } | ForEach-Object { $_ -replace '^.*frame-counts=', '' })
            if ($null -eq $ref) { $ref=$counts -join '|' }
            if ($counts.Count -ne 4 -or ($counts -join '|') -cne $ref) { throw "Different glyph counts in $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkDanmakuFrame/(Moving|Unique|ColdSeek)$' '-test.benchtime=200ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed frame test $arm" }
        }
        $order=@($order[2..4])+@($order[0..1])
    }
    # Compare lossless storage for fully empty and saturated areas of
    # subpixel glyphs under the same byte cap. Test at all widths too.
    $sources=@{}
    $paths=@{}
    $paths.label_phases=(Resolve-Path 'dependencies/mygo/internal/text/label_phases.go').Path
    $sources.label_phases=(Get-Content $paths.label_phases -Raw).Replace("`r`n","`n")
    $paths.label_subpixel=(Resolve-Path 'dependencies/mygo/internal/text/label_subpixel.go').Path
    $sources.label_subpixel=(Get-Content $paths.label_subpixel -Raw).Replace("`r`n","`n")
    $paths.label_subpixel_test=(Resolve-Path 'dependencies/mygo/internal/text/label_subpixel_test.go').Path
    $sources.label_subpixel_test=(Get-Content $paths.label_subpixel_test -Raw).Replace("`r`n","`n")

    $paths.measure=Join-Path (Split-Path $paths.label_phases) 'color_measure_test.go'
    $sources.measure=(@'
package text

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/bits"
	"runtime"
	"testing"
)

func coverageCases(t testing.TB, height int) []bitmap {
	s := New()
	defer s.CloseEngine()
	if runtime.GOOS == "linux" {
		s.SetFontRendering("subpixel", "slight", "rgb")
	}
	s.TextParams()
	st := Style{Family: "Arial", Size: float32(height) * 26 / 360, Weight: 700, Lang: "ja", LineHeight: 1.15}
	runes := []rune("弾幕テスト 漢字あ日様野良猫！abc#0123456789")
	for i := range 768 {
		runes = append(runes, rune(0x4e00+i))
	}
	l := s.Layout(Params{Text: string(runes), Style: st})
	var samples []bitmap
	for _, line := range l.Lines {
		for j, g := range line.Glyphs {
			b := s.engine().glyph(g.Font, g.ID, 1, float32(j%6)/6, 0, true)
			if b.w == 0 || b.h == 0 || !b.subpixel {
				continue
			}
			b.pix = bytes.Clone(b.pix)
			samples = append(samples, b)
		}
	}
	if len(samples) == 0 {
		t.Fatal("no sample glyphs")
	}
	return samples
}

func TestColorSpace(t *testing.T) {
	for _, height := range []int{720, 1080} {
		images := coverageCases(t, height)
		var rgba, rgb, raw, fill, nonzero, mid, zero, full, pack, colors, sum, low, high int
		var sparse, uniform [6]int
		var trip [256]bool
		for _, b := range images {
			rgba += len(b.pix)
			stride := packedStride(b.w)
			p := make([]byte, stride*b.h)
			rgb += len(p)
			palette := map[uint32]bool{}
			for y := 0; y < b.h; y++ {
				q := b.pix[y*4*b.w:][:4*b.w]
				if !packCoverage(p[y*stride:][:stride], q) {
					t.Fatal("mean mismatch")
				}
				l, r := len(q), 0
				for x := 0; x < b.w; x++ {
					v := binary.LittleEndian.Uint32(q[4*x:])
					palette[v] = true
					if v != 0 {
						nonzero++
						l = min(l, x)
						r = max(r, x+1)
					}
					for _, c := range q[4*x : 4*x+3] {
						trip[c] = true
						if c == 255 {
							full++
						} else if c == 0 {
							zero++
						} else {
							mid++
						}
					}
				}
				fill += 2 + max(0, r-l)*3
			}
			raw += 3 * b.w * b.h
			colors += len(palette)
			sum += min(b.w*b.h+3*len(palette), b.w*b.h*3)
			if len(palette) <= 256 {
				low++
			} else {
				high++
			}
			pack += packOutline(make([]byte, len(p)*2), p)
			for i := range sparse {
				block := 4 << i
				for x := 0; x < len(b.pix); x += block {
					hi := min(x+block, len(b.pix))
					ok, nz := true, false
					for k := x; k < hi; k++ {
						ok = ok && b.pix[k] == 255
						nz = nz || b.pix[k] != 0
					}
					if nz {
						sparse[i] += 3 * (hi - x) / 4
					}
					if nz && !ok {
						uniform[i] += 3 * (hi - x) / 4
					}
				}
				n := (len(b.pix) + block - 1) / block
				sparse[i] += (n + 7) / 8
				uniform[i] += (n + 7) / 8 * 2
			}
		}
		codes := 0
		for _, v := range trip {
			if v {
				codes++
			}
		}
		t.Logf("Channels height=%d images=%d raw=%d padded=%d rgb=%d zero=%d full=%d partial=%d nonzero=%d rowTrimmed=%d outline=%d levels=%d width=%d totalColors=%d palette=%d within=%d over=%d sparse=%v uniform=%v", height, len(images), rgba, rgb, raw, zero, full, mid, nonzero, fill, pack, codes, bits.Len(uint(codes-1)), colors, sum, low, high, sparse, uniform)
	}
}
func BenchmarkColorCases(b *testing.B) {
	for _, height := range []int{720, 1080} {
		images := coverageCases(b, height)
		b.Run(fmt.Sprint(height), func(b *testing.B) {
			var out []byte
			for _, v := range images {
				out = make([]byte, max(cap(out), len(v.pix)*2))
			}
			b.Run("pack", func(b *testing.B) {
				i := 0
				for b.Loop() {
					v := images[i%len(images)]
					i++
					stride := packedStride(v.w)
					row := v.w * 4
					for y := range v.h {
						if !packCoverage(out[y*stride:][:stride], v.pix[y*row:][:row]) {
							b.Fatal()
						}
					}
				}
			})
			padded := make([][]byte, len(images))
			for i, v := range images {
				stride := packedStride(v.w)
				row := v.w * 4
				p := make([]byte, stride*v.h)
				for y := range v.h {
					if !packCoverage(p[y*stride:][:stride], v.pix[y*row:][:row]) {
						b.Fatal()
					}
				}
				padded[i] = p
			}
			b.Run("unpack", func(b *testing.B) {
				i := 0
				for b.Loop() {
					j := i % len(images)
					i++
					v := images[j]
					p := padded[j]
					stride := packedStride(v.w)
					row := v.w * 4
					for y := range v.h {
						unpackCoverage(out[y*row:][:row], p[y*stride:][:stride], 0)
					}
				}
			})
		})
	}
}
func TestPairedCoverage(t *testing.T) {
	for w := 1; w <= 128; w++ {
		p := make([]byte, w*4)
		out := make([]byte, 16+len(p))
		for seed := 0; seed < 10; seed++ {
			for n := range p {
				switch (n/8 + seed) % 5 {
				case 0, 1:
					p[n] = 0
				case 2:
					p[n] = 255
				case 3, 4:
					p[n] = byte(15*n + seed*911)
				}
			}
			n := packColorPairs(out, p)
			dst := bytes.Repeat([]byte{127}, len(p))
			if n == 0 {
				t.Fatal(w, seed)
			}
			tail := unpackColorPairs(dst, out[:n])
			if len(tail) > 0 || !bytes.Equal(p, dst) {
				t.Fatal(w, seed, n)
			}
			for i := 0; i < min(16, len(out)); i++ {
				if packColorPairs(out[:i], p) != 0 {
					t.Fatal("short buffer")
				}
			}
		}
	}
}
func BenchmarkPairedCoverage(b *testing.B) {
	for _, height := range []int{720, 1080} {
		cases := coverageCases(b, height)
		b.Run(fmt.Sprint(height), func(b *testing.B) {
			var out = make([]byte, 256<<10)
			total := 0
			input := 0
			packed := make([][]byte, len(cases))
			for j, v := range cases {
				row := 4 * v.w
				n := 0
				for y := range v.h {
					used := packColorPairs(out[n:], v.pix[y*row:][:row])
					if used == 0 {
						b.Fatal("pack failed", v.w)
					}
					n += used
				}
				packed[j] = bytes.Clone(out[:n])
				total += n
				input += len(v.pix)
			}
			b.Run("pack", func(b *testing.B) {
				i := 0
				for b.Loop() {
					v := cases[i%len(cases)]
					i++
					row := 4 * v.w
					n := 0
					for y := range v.h {
						n += packColorPairs(out[n:], v.pix[y*row:][:row])
					}
				}
				b.ReportMetric(float64(total)/float64(input), "fraction")
			})
			b.Run("unpack", func(b *testing.B) {
				i := 0
				for b.Loop() {
					j := i % len(cases)
					v := cases[j]
					i++
					p := packed[j]
					row := 4 * v.w
					for y := range v.h {
						p = unpackColorPairs(out[y*row:][:row], p)
					}
				}
			})
		})
	}
}
'@).Replace("`r`n","`n")
    $sources.label_subpixel=Edit-ReplaySource $sources.label_subpixel (@'
import (
	"bytes"
	"encoding/binary"
)

// record keeps the exact output of a subpixel font call while the recent
'@).Replace("`r`n","`n") (@'
import (
	"bytes"
	"encoding/binary"
	"math/bits"
)

// record keeps the exact output of a subpixel font call while the recent
'@).Replace("`r`n","`n")
    $sources.label_subpixel=Edit-ReplaySource $sources.label_subpixel (@'
	image := GlyphImage{OK: true, Subpixel: true, Thin: k.font.thin,
		W: uint16(b.w), H: uint16(b.h), Left: float32(b.left), Top: float32(b.top)}
	entry := savedPhase{image: image, scale: scale}
	if k.subX < 6 && c.matchShift(k, &entry, b.pix) {
		c.entries[k] = entry
		return
	}
'@).Replace("`r`n","`n") (@'
	image := GlyphImage{OK: true, Subpixel: true, Thin: k.font.thin,
		W: uint16(b.w), H: uint16(b.h), Left: float32(b.left), Top: float32(b.top)}
	entry := savedPhase{image: image, scale: scale}
	if !pairedColor(b.w) && k.subX < 6 && c.matchShift(k, &entry, b.pix) {
		c.entries[k] = entry
		return
	}
	if pairedColor(b.w) {
		// Leave room for all headers, odd tails, and a worst-case last row.
		row := 4 * b.w
		if cap(c.pixels)-len(c.pixels) < (16+row%8)*b.h+row {
			return
		}
		n := len(c.pixels)
		entry.offset = uint32(n)
		space := c.pixels[:cap(c.pixels)]
		for y := range b.h {
			used := packColorPairs(space[n:], b.pix[y*row:][:row])
			if used == 0 {
				return
			}
			n += used
		}
		entry.sourceW = uint16(b.w)
		c.pixels = space[:n]
		c.entries[k] = entry
		return
	}
'@).Replace("`r`n","`n")
    $sources.label_subpixel=Edit-ReplaySource $sources.label_subpixel (@'
			continue
		}
		ref, ok := c.entries[prev]
		if !ok || ref.shift != 0 || ref.sourceW == 0 || e.image.W > ref.sourceW+1 ||
			ref.scale != e.scale || ref.image.H != e.image.H || ref.image.Top != e.image.Top {
			continue
		}
'@).Replace("`r`n","`n") (@'
			continue
		}
		ref, ok := c.entries[prev]
		if !ok || ref.shift != 0 || ref.sourceW == 0 || pairedColor(int(ref.sourceW)) || e.image.W > ref.sourceW+1 ||
			ref.scale != e.scale || ref.image.H != e.image.H || ref.image.Top != e.image.Top {
			continue
		}
'@).Replace("`r`n","`n")
    $sources.label_subpixel=Edit-ReplaySource $sources.label_subpixel (@'
	// 3*683 = 2049, so the error is less than 1/3 in each lane.
	return rgb | (sum*683>>11&mask)<<24
}
'@).Replace("`r`n","`n") (@'
	// 3*683 = 2049, so the error is less than 1/3 in each lane.
	return rgb | (sum*683>>11&mask)<<24
}

func pairedColor(w int) bool { return w >= 16 && w <= 128 }
func restoreColorRow(dst, src []byte, w, shift int) []byte {
	if !pairedColor(w) {
		n := packedStride(w)
		unpackCoverage(dst, src[:n], shift)
		return src[n:]
	}

	return unpackColorPairs(dst, src)
}

// Store each pair of neighboring RGBA pixels as empty, full or eight
// original bytes. There are at most 64 pairs in an eligible row. The
// two bits describe all channels, including the font engine's alpha.
func packColorPairs(dst, src []byte) int {
	if len(dst) < 16+len(src) {
		return 0
	}
	n := 16
	var white, mixed uint64
	j := 0
	for len(src) >= 8 {
		v := binary.LittleEndian.Uint64(src)
		src = src[8:]
		if v+1 <= 1 {
			white |= (v & 1) << j
		} else {
			mixed |= 1 << j
			binary.LittleEndian.PutUint64(dst[n:], v)
			n += 8
		}
		j++
	}
	binary.LittleEndian.PutUint64(dst, white)
	binary.LittleEndian.PutUint64(dst[8:], mixed)
	return n + copy(dst[n:], src)
}
func unpackColorPairs(dst, src []byte) []byte {
	white := binary.LittleEndian.Uint64(src)
	mixed := binary.LittleEndian.Uint64(src[8:])
	src = src[16:]
	base := dst
	for len(dst) >= 8 {
		binary.LittleEndian.PutUint64(dst, 0-(white&1))
		dst = dst[8:]
		white >>= 1
	}
	for mixed != 0 {
		j := bits.TrailingZeros64(mixed)
		binary.LittleEndian.PutUint64(base[j*8:], binary.LittleEndian.Uint64(src))
		src = src[8:]
		mixed &= mixed - 1
	}
	return src[copy(dst, src):]
}
'@).Replace("`r`n","`n")
    $sources.label_phases=Edit-ReplaySource $sources.label_phases (@'
		if old.packedStroke {
			unpackOutline(dst, pixels)
		} else {
			row, stride := int(g.W)*4, packedStride(int(old.sourceW))
			for i := range int(g.H) {
				unpackCoverage(dst[i*row:][:row], pixels[i*stride:][:stride], int(old.shift))
			}
		}
		pixels = dst
'@).Replace("`r`n","`n") (@'
		if old.packedStroke {
			unpackOutline(dst, pixels)
		} else {
			row := int(g.W) * 4
			for y := range int(g.H) {
				pixels = restoreColorRow(dst[y*row:][:row], pixels, int(old.sourceW), int(old.shift))
			}
		}
		pixels = dst
'@).Replace("`r`n","`n")
    $sources.label_subpixel_test=Edit-ReplaySource $sources.label_subpixel_test (@'
		t.Fatal("retained the sample after an idle interval")
	}
}
'@).Replace("`r`n","`n") (@'
		t.Fatal("retained the sample after an idle interval")
	}
}

const expectPairedShift = false

func TestPairedColorRestore(t *testing.T) {
	r := rand.New(rand.NewPCG(17, 94))
	for w := 16; w <= 128; w++ {
		c := phaseCache{entries: make(map[glyphKey]savedPhase), pixels: make([]byte, 0, 65536)}
		f := &Font{Size: 52}
		k := glyphKey{font: f, id: uint32(w), subpixel: true, scale: 256, subX: 2}
		b := bitmap{w: w, h: 7, pix: make([]byte, 4*w*7), subpixel: true}
		for j := 0; j < len(b.pix); j++ {
			switch j / 8 % 4 {
			case 2:
				b.pix[j] = 255
			case 3:
				b.pix[j] = byte(r.Uint32())
			}
		}
		b.pix = shiftedReference(b.pix, w*7, 0)
		c.record(k, 1, b)
		first := len(c.pixels)
		if first == 0 {
			t.Fatal("no storage", w)
		}
		for _, delta := range []int{-1, 0, 1} {
			z := k
			z.subX = uint8(2 - 2*delta)
			width := w
			if delta != 0 {
				width++
			}
			var want []byte
			for y := range b.h {
				want = append(want, shiftedReference(b.pix[y*w*4:][:w*4], width, delta)...)
			}
			c.record(z, 1, bitmap{w: width, h: b.h, pix: want, subpixel: true})
			e, ok := c.entries[z]
			if !ok {
				t.Fatal(w, delta)
			}
			if expectPairedShift && len(c.pixels) != first {
				t.Fatal("didn't share verified shift", w, delta)
			}
			out := bytes.Repeat([]byte{125}, len(want))
			src := c.pixels[e.offset:]
			for y := range b.h {
				src = restoreColorRow(out[y*width*4:][:width*4], src, int(e.sourceW), int(e.shift))
			}
			if !bytes.Equal(want, out) {
				t.Fatal("bad shift", w, delta)
			}
		}
		wrong := k
		wrong.subX = 0
		delete(c.entries, wrong)
		wrongPixels := bytes.Clone(b.pix)
		wrongPixels[len(wrongPixels)-1] ^= 1
		c.record(wrong, 1, bitmap{w: w, h: b.h, pix: wrongPixels, subpixel: true})
		src := c.pixels[c.entries[wrong].offset:]
		out := bytes.Repeat([]byte{125}, len(wrongPixels))
		for y := range b.h {
			src = restoreColorRow(out[y*w*4:][:w*4], src, w, 0)
		}
		if !bytes.Equal(out, wrongPixels) {
			t.Fatal("bad original alpha", w)
		}
	}
}
'@).Replace("`r`n","`n")
    Build-ReplayCase paired
    $sources.label_subpixel=Edit-ReplaySource $sources.label_subpixel (@'
	image := GlyphImage{OK: true, Subpixel: true, Thin: k.font.thin,
		W: uint16(b.w), H: uint16(b.h), Left: float32(b.left), Top: float32(b.top)}
	entry := savedPhase{image: image, scale: scale}
	if !pairedColor(b.w) && k.subX < 6 && c.matchShift(k, &entry, b.pix) {
		c.entries[k] = entry
		return
	}
'@).Replace("`r`n","`n") (@'
	image := GlyphImage{OK: true, Subpixel: true, Thin: k.font.thin,
		W: uint16(b.w), H: uint16(b.h), Left: float32(b.left), Top: float32(b.top)}
	entry := savedPhase{image: image, scale: scale}
	if k.subX < 6 && c.matchShift(k, &entry, b.pix) {
		c.entries[k] = entry
		return
	}
'@).Replace("`r`n","`n")
    $sources.label_subpixel=Edit-ReplaySource $sources.label_subpixel (@'
			continue
		}
		ref, ok := c.entries[prev]
		if !ok || ref.shift != 0 || ref.sourceW == 0 || pairedColor(int(ref.sourceW)) || e.image.W > ref.sourceW+1 ||
			ref.scale != e.scale || ref.image.H != e.image.H || ref.image.Top != e.image.Top {
			continue
		}
'@).Replace("`r`n","`n") (@'
			continue
		}
		ref, ok := c.entries[prev]
		if !ok || ref.shift != 0 || ref.sourceW == 0 || e.image.W > ref.sourceW+1 ||
			ref.scale != e.scale || ref.image.H != e.image.H || ref.image.Top != e.image.Top {
			continue
		}
'@).Replace("`r`n","`n")
    $sources.label_subpixel=Edit-ReplaySource $sources.label_subpixel (@'
			continue
		}
		row := tmp[:int(e.image.W)*4]
		src, stride := c.pixels[ref.offset:], packedStride(int(ref.sourceW))
		match := true
		for y := range int(e.image.H) {
			unpackCoverage(row, src[y*stride:][:stride], shift)
			if !bytes.Equal(row, data[y*len(row):][:len(row)]) {
				match = false
				break
'@).Replace("`r`n","`n") (@'
			continue
		}
		row := tmp[:int(e.image.W)*4]
		src := c.pixels[ref.offset:]
		match := true
		for y := range int(e.image.H) {
			src = restoreColorRow(row, src, int(ref.sourceW), shift)
			if !bytes.Equal(row, data[y*len(row):][:len(row)]) {
				match = false
				break
'@).Replace("`r`n","`n")
    $sources.label_subpixel=Edit-ReplaySource $sources.label_subpixel (@'
		unpackCoverage(dst, src[:n], shift)
		return src[n:]
	}

	return unpackColorPairs(dst, src)
}
'@).Replace("`r`n","`n") (@'
		unpackCoverage(dst, src[:n], shift)
		return src[n:]
	}
	if shift != 0 {
		var tmp [128 * 4]byte
		rest := unpackColorPairs(tmp[:w*4], src)
		shiftCoverage(dst, tmp[:w*4], shift)
		return rest
	}
	return unpackColorPairs(dst, src)
}
'@).Replace("`r`n","`n")
    $sources.label_subpixel=Edit-ReplaySource $sources.label_subpixel (@'
	}
	return src[copy(dst, src):]
}
'@).Replace("`r`n","`n") (@'
	}
	return src[copy(dst, src):]
}

func shiftCoverage(dst, src []byte, delta int) {
	if delta < 0 {
		rgb := binary.LittleEndian.Uint32(src) << uint(-delta*8) & 0xffffff
		binary.LittleEndian.PutUint32(dst, uint32(coverageAlpha(uint64(rgb))))
		dst = dst[4:]
		delta += 3
	}
	shift := uint(delta * 8)
	const ones uint64 = 1<<32 | 1
	keep := ones * (0xffffff >> shift)
	moved := ones * ((1 << shift) - 1)
	for len(dst) >= 8 && len(src) >= 12 {
		a, b := binary.LittleEndian.Uint64(src), binary.LittleEndian.Uint64(src[4:])
		rgb := a>>shift&keep | (b&moved)<<(24-shift)
		binary.LittleEndian.PutUint64(dst, coverageAlpha(rgb))
		src, dst = src[8:], dst[8:]
	}
	for len(dst) > 0 {
		var pair uint64
		if len(src) > 0 {
			pair = uint64(binary.LittleEndian.Uint32(src) & 0xffffff)
			src = src[4:]
			if len(src) > 0 {
				pair |= uint64(binary.LittleEndian.Uint32(src)) << 24
			}
		}
		rgb := pair >> shift & 0xffffff
		binary.LittleEndian.PutUint32(dst, uint32(coverageAlpha(rgb)))
		dst = dst[4:]
	}
}
'@).Replace("`r`n","`n")
    $sources.label_subpixel_test=Edit-ReplaySource $sources.label_subpixel_test (@'
	}
}

const expectPairedShift = false

func TestPairedColorRestore(t *testing.T) {
	r := rand.New(rand.NewPCG(17, 94))
'@).Replace("`r`n","`n") (@'
	}
}

const expectPairedShift = true

func TestPairedColorRestore(t *testing.T) {
	r := rand.New(rand.NewPCG(17, 94))
'@).Replace("`r`n","`n")
    Build-ReplayCase shared
    $sources.label_subpixel=Edit-ReplaySource $sources.label_subpixel (@'
	mixed := binary.LittleEndian.Uint64(src[8:])
	src = src[16:]
	base := dst
	for len(dst) >= 8 {
		binary.LittleEndian.PutUint64(dst, 0-(white&1))
		dst = dst[8:]
		white >>= 1
	}
	for mixed != 0 {
		j := bits.TrailingZeros64(mixed)
'@).Replace("`r`n","`n") (@'
	mixed := binary.LittleEndian.Uint64(src[8:])
	src = src[16:]
	base := dst
	clear(base)
	dst = dst[len(dst)&^7:]
	for white != 0 {
		j := bits.TrailingZeros64(white)
		binary.LittleEndian.PutUint64(base[j*8:], ^uint64(0))
		white &= white - 1
	}
	for mixed != 0 {
		j := bits.TrailingZeros64(mixed)
'@).Replace("`r`n","`n")
    Build-ReplayCase skipped

    foreach ($arm in 'shared','skipped') {
        Write-Output "Channel tests, $arm"
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/recycle-$arm.json" github.com/egoist/mygo/internal/text -run '^TestColorSpace$' -v
        if ($LASTEXITCODE) { throw "Cannot measure color density in $arm" }
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/recycle-$arm.json" github.com/egoist/mygo/internal/text -run '^$' -bench '^Benchmark(ColorCases|PairedCoverage)$' -count=5 -benchtime=150ms -benchmem
        if ($LASTEXITCODE) { throw "Cannot measure pair storage $arm" }
    }
    $order=@('head','paired','shared','skipped')
    $ref=$null
    foreach ($pair in 1..7) {
        foreach ($arm in $order) {
            Write-Output "Shade $pair, $arm"
            $lines=& "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay(FullHD)?$/(Dense|Opening)$/CJK$' '-test.benchtime=1x' '-test.benchmem'
            $lines
            if ($LASTEXITCODE) { throw "Cannot compare player $arm" }
            $more=& "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentSustained$' '-test.benchtime=1x' '-test.benchmem'
            $more
            if ($LASTEXITCODE) { throw "Cannot compare long player $arm" }
            $counts=@(($lines+$more) | Where-Object { $_ -match 'frame-counts=' } | ForEach-Object { $_ -replace '^.*frame-counts=', '' })
            if ($null -eq $ref) { $ref=$counts -join '|' }
            if ($counts.Count -ne 6 -or ($counts -join '|') -cne $ref) { throw "Different counts for color storage $arm" }
        }
        $order=@($order[1..3])+@($order[0])
    }
    }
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
                if ($burst.Count -ne 2 -or ($burst -join '|') -cne $layouts) {
                    throw "Different layouts for 15,000 comments after restoring NG in $arm"
                }
            }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^Benchmark(CommentRequest|AnonymousCommentRequest|CommentResponse|NativeCommentRebuild)$' '-test.benchtime=300ms' '-test.benchmem'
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
    Write-Output 'Per-frame active and glyph counts and fixed subtitle layouts match.'
    if ($FullHD) {
        Write-Output 'All 15,000 restored layouts match for repeated and distinct text.'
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
    if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force }
}
