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
        '^Benchmark(NativeCommentReplay(FullHD)?|NativeCommentLimit|DanmakuPreparedStart|DanmakuSubtitles)$'
    } else {
        '^Benchmark(NativeCommentReplay|DanmakuPreparedStart|DanmakuSubtitles)$'
    }
    $layouts = $null
    $expected = $null
    $checks = if ($FullHD) { 16 } else { 9 }
    # Isolate the fixed-label change with the rest of the pipeline held fixed.
    $old = '7477268a17895338c243c987a17e46ff6ab07db2'
    git fetch --no-tags --depth=1 origin $old
    if ($LASTEXITCODE) { throw "Cannot fetch $old" }
    $files = @('dependencies/mygo/ui/text_label.go', 'dependencies/mygo/internal/text/label.go', 'dependencies/mygo/internal/text/layout.go')
    git archive -o "$tmp/earlier.tar" $old -- @files
    if ($LASTEXITCODE) { throw 'Cannot export uncentered variant' }
    tar -xf "$tmp/earlier.tar" -C "$tmp"
    if ($LASTEXITCODE) { throw 'Cannot unpack uncentered variant' }
    $ov = @{}
    foreach ($file in $files) { $ov[(Resolve-Path $file).Path] = "$tmp/$file" }
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/uncentered.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/uncentered.json" -tags mygo_danmaku_render -c -o "$tmp/previous.exe" .
    if ($LASTEXITCODE) { throw 'Cannot build comparison without centered glyph reuse' }

    # Compare against keeping only the layouts measured for live labels.
    $file = (Resolve-Path 'dependencies/mygo/ui/text_label.go').Path
    (Get-Content $file -Raw).Replace('(prior == nil || prior.Params.KeepSpaces)', '(prior != nil && prior.Params.KeepSpaces)') | Set-Content "$tmp/direct.go"
    $ov = @{}
    $ov[$file] = "$tmp/direct.go"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/direct.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/direct.json" -tags mygo_danmaku_render -c -o "$tmp/direct.exe" .
    if ($LASTEXITCODE) { throw 'Cannot build comparison without warm measurement reuse' }
    $order = @('previous','direct','head')
    $expectedCenter = $null
    foreach ($pair in 1..9) {
        foreach ($arm in $order) {
            Write-Output "Centered $pair, $arm"
            $patterns = '^Benchmark(DanmakuSubtitles|NativeCommentLimit)$|^BenchmarkNativeCommentReplay$/(Opening|Dense)/Unique$'
            $lines = & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' $patterns '-test.benchtime=1x' '-test.benchmem'
            $lines
            if ($LASTEXITCODE) { throw "Failed fixed label comparison $arm" }
            $observed = @($lines | Where-Object { $_ -match 'frame-counts=|subtitle-layout=|burst-layout=' } |
                ForEach-Object { $_ -replace '^.*(frame-counts=|subtitle-layout=|burst-layout=)', '$1' })
            if ($null -eq $expectedCenter) { $expectedCenter = $observed -join '|' }
            if ($observed.Count -ne 6 -or ($observed -join '|') -cne $expectedCenter) {
                throw "Different label counts or layouts in $arm, pair $pair"
            }
        }
        $order = @($order[1],$order[2],$order[0])
    }
    Write-Output "All subtitle layouts, frame counts and restored positions match in the centering comparison."
    # Compare the same RGB coverage, varying only the loop over pixel pairs.
    $file = 'dependencies/mygo/internal/text/dwrite_windows.go'
    git archive -o "$tmp/rgb.tar" $old -- $file
    if ($LASTEXITCODE) { throw 'Cannot export earlier RGB code' }
    tar -xf "$tmp/rgb.tar" -C "$tmp"
    if ($LASTEXITCODE) { throw 'Cannot unpack earlier RGB code' }
    $src = Get-Content $file -Raw
    $eight = @'
const rgbOnes uint64 = 1<<32 | 1
const rgbMask = rgbOnes * 255

func pairRGBA(pair uint64, bgr bool) uint64 {
	rgb := pair&0xffffff | (pair>>24&0xffffff)<<32
	if bgr {
		rgb = rgb&(rgbMask<<8) | (rgb&rgbMask)<<16 | (rgb >> 16 & rgbMask)
	}
	sum := (rgb & rgbMask) + (rgb >> 8 & rgbMask) + (rgb >> 16 & rgbMask) + rgbOnes
	// For 0..766 this divides by 3 exactly, rounding down:
	// 3*683 = 2049, so the error is less than 1/3 in each lane.
	mean := sum * 683 >> 11 & rgbMask

	return rgb | mean<<24
}
func expandSubpixels(pix []byte, level float32, bgr bool) {
	// Full strength keeps each channel. The mean of three bytes
	// never lands exactly on a rounding tie.
	if level == 1 {
		// Expand two RGB triples in parallel in two 32-bit lanes.
		// The two extra bytes of the load are within the RGBA output.

		n := len(pix) / 4

		if n >= 8 {
			src := pix[:3*n+2]
			dst := pix
			for len(src) >= 26 && len(dst) >= 32 {
				in := src[len(src)-26:]
				out := dst[len(dst)-32:]
				p0 := binary.LittleEndian.Uint64(in[0:])
				p2 := binary.LittleEndian.Uint64(in[6:])
				p4 := binary.LittleEndian.Uint64(in[12:])
				p6 := binary.LittleEndian.Uint64(in[18:])
				binary.LittleEndian.PutUint64(out[0:], pairRGBA(p0, bgr))
				binary.LittleEndian.PutUint64(out[8:], pairRGBA(p2, bgr))
				binary.LittleEndian.PutUint64(out[16:], pairRGBA(p4, bgr))
				binary.LittleEndian.PutUint64(out[24:], pairRGBA(p6, bgr))

				src = src[:len(src)-24]
				dst = dst[:len(dst)-32]
				n -= 8
			}
		}
		for i := n - 2; i >= 0; i -= 2 {
			pair := binary.LittleEndian.Uint64(pix[3*i:])
			binary.LittleEndian.PutUint64(pix[4*i:], pairRGBA(pair, bgr))
		}
		if n%2 != 0 {
			if bgr {
				pix[0], pix[2] = pix[2], pix[0]
			}
			pix[3] = uint8((uint16(pix[0]) + uint16(pix[1]) + uint16(pix[2]) + 1) / 3)
		}
		return
	}
	for i := len(pix)/4 - 1; i >= 0; i-- {
		data := pix[3*i:][:3]
		r, g, b := data[0], data[1], data[2]
		if bgr {
			r, b = b, r
		}
		out := pix[4*i:][:4]
		mean := (float32(r) + float32(g) + float32(b)) / 3
		out[0] = uint8(mean + (float32(r)-mean)*level + 0.5)
		out[1] = uint8(mean + (float32(g)-mean)*level + 0.5)
		out[2] = uint8(mean + (float32(b)-mean)*level + 0.5)
		out[3] = uint8(mean + 0.5)
	}
}

'@
    $src.Substring(0,$src.IndexOf('func expandSubpixels')) + $eight + [Environment]::NewLine + $src.Substring($src.IndexOf('// isThin reports whether')) | Set-Content "$tmp/eight.go"
    foreach ($arm in 'previous','eight') {
        $ov = @{}
        $source = if ($arm -eq 'previous') { "$tmp/$file" } else { "$tmp/eight.go" }
        $ov[(Resolve-Path $file).Path] = $source
        @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/rgb-$arm.json"
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/rgb-$arm.json" -tags mygo_danmaku_render -c -o "$tmp/rgb-$arm.exe" .
        if ($LASTEXITCODE) { throw "Cannot build RGB replay $arm" }
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/rgb-$arm.json" -c -o "$tmp/rgb-text-$arm.exe" github.com/egoist/mygo/internal/text
        if ($LASTEXITCODE) { throw "Cannot build RGB comparison $arm" }
    }
    go test -mod=readonly -buildvcs=false -c -o "$tmp/rgb-text-head.exe" github.com/egoist/mygo/internal/text
    if ($LASTEXITCODE) { throw 'Cannot compile text checks' }
    $order = @('previous','head','eight')
    foreach ($arm in $order) {
        & "$tmp/rgb-text-$arm.exe" '-test.run' '^TestDirectWrite'
        if ($LASTEXITCODE) { throw "Failed RGB check $arm" }
    }
    $expectedRGB = $null
    foreach ($pair in 1..9) {
        foreach ($arm in $order) {
            Write-Output "Expand $pair, $arm"
            & "$tmp/rgb-text-$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkCommentGlyphBitmap$/Subpixel$' '-test.benchtime=250ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed RGB glyph $arm" }
            $exe = if ($arm -eq 'head') { 'head' } else { "rgb-$arm" }
            $lines = & "$tmp/$exe.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay(FullHD)?$/Opening/CJK$' '-test.benchtime=1x' '-test.benchmem'
            $lines
            if ($LASTEXITCODE) { throw "Failed RGB replay $arm" }
            $observed = @($lines | Where-Object { $_ -match 'frame-counts=' } | ForEach-Object { $_ -replace '^.*frame-counts=', '' })
            if ($null -eq $expectedRGB) { $expectedRGB = $observed -join '|' }
            if ($observed.Count -ne 2 -or ($observed -join '|') -cne $expectedRGB) {
                throw "Different RGB replay counts in $arm, pair $pair"
            }
        }
        $order = @($order[1],$order[2],$order[0])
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
    Write-Output 'Per-frame active and glyph counts and fixed subtitle layouts match.'
    if ($FullHD) { Write-Output 'All 15,000 restored layouts match for repeated and distinct text.' }
    if ($RenderD3D11) {
        $draw = '^TestDanmakuD3D11$/^(Normal|Opening|Dense)$'
        $scenes = 3
        if ($FullHD) {
            $draw = '^TestDanmakuD3D11$'
            $scenes = 4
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
