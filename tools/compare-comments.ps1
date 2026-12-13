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
    $layouts = $null
    # Time the boundary search at different distances with the same inputs.
    $file = (Resolve-Path 'dependencies/mygo/internal/text/stroke.go').Path
    $src = Get-Content $file -Raw
    $prefix = $src.Substring(0, $src.IndexOf('covered := r.ink'))
    $suffix = $src.Substring($src.IndexOf('type strokeOffset struct'))
    $changes = [ordered]@{
        half = @'
covered := r.ink & r.gap & mask
			r.include(&rows, at, ring[:first])
			near := r.ink & r.gap & mask &^ covered
			r.include(&rows, at, ring[first:])
			edge := r.ink & r.gap & mask &^ covered &^ near
			off := y*w + x - radius
			for covered != 0 {
				pix[off+bits.TrailingZeros64(covered)] = 255
				covered &= covered - 1
			}
			for near != 0 {
				j := bits.TrailingZeros64(near)
				near &= near - 1
				i := at*stride + x + 1 + j
				pix[off+j] = strokeLevel(ring, cov, i, cov[i])
			}
			for edge != 0 {
				j := bits.TrailingZeros64(edge)
				edge &= edge - 1
				i := at*stride + x + 1 + j
				pix[off+j] = strokeLevel(ring[first:], cov, i, cov[i])
			}
		}
	}
}
'@
        pairs = @'
covered := r.ink & r.gap & mask
			off := y*w + x - radius
			remaining := mask &^ covered
			for covered != 0 {
				pix[off+bits.TrailingZeros64(covered)] = 255
				covered &= covered - 1
			}

			for step := 0; remaining != 0 && step < len(ring); step += 2 {
				stop := min(len(ring), step+2)
				r.include(&rows, at, ring[step:stop])
				edge := r.ink & r.gap & remaining
				remaining &^= edge
				for edge != 0 {
					j := bits.TrailingZeros64(edge)
					edge &= edge - 1
					i := at*stride + x + 1 + j
					pix[off+j] = strokeLevel(ring[step:], cov, i, cov[i])
				}
			}
		}
	}
}
'@
        groups = @'
covered := r.ink & r.gap & mask
			off := y*w + x - radius
			remaining := mask &^ covered
			for covered != 0 {
				pix[off+bits.TrailingZeros64(covered)] = 255
				covered &= covered - 1
			}

			for step := 0; remaining != 0 && step < len(ring); step += 5 {
				stop := min(len(ring), step+5)
				r.include(&rows, at, ring[step:stop])
				edge := r.ink & r.gap & remaining
				remaining &^= edge
				for edge != 0 {
					j := bits.TrailingZeros64(edge)
					edge &= edge - 1
					i := at*stride + x + 1 + j
					pix[off+j] = strokeLevel(ring[step:], cov, i, cov[i])
				}
			}
		}
	}
}
'@
    }
    foreach ($arm in $changes.Keys) {
        $before = $prefix
        if ($arm -eq 'half') { $before = $prefix.Replace('var rows [strokeWordRows]strokeRow','first:=(len(k.points)-k.saturated)/2; var rows [strokeWordRows]strokeRow') }
        $before + $changes[$arm] + [Environment]::NewLine + $suffix | Set-Content "$tmp/outline-$arm.go"
        $ov = @{}
        $ov[$file] = "$tmp/outline-$arm.go"
        @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/outline-$arm.json"
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/outline-$arm.json" -tags mygo_danmaku_render -c -o "$tmp/outline-$arm.exe" .
        if ($LASTEXITCODE) { throw "Cannot build player for $arm" }
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/outline-$arm.json" -c -o "$tmp/text-$arm.exe" github.com/egoist/mygo/internal/text
        if ($LASTEXITCODE) { throw "Cannot build text for $arm" }
    }
    go test -mod=readonly -buildvcs=false -c -o "$tmp/text-previous.exe" github.com/egoist/mygo/internal/text
    if ($LASTEXITCODE) { throw 'Cannot build previous outline' }
    $old = 'e647c240e5eab731fc516d0027524048f0b3a1e9'
    git fetch --no-tags --depth=1 origin $old
    if ($LASTEXITCODE) { throw "Cannot fetch $old" }
    $cache = 'dependencies/mygo/internal/text/label_phases.go'
    git archive -o "$tmp/previous.tar" $old -- $cache
    if ($LASTEXITCODE) { throw 'Cannot export cache' }
    tar -xf "$tmp/previous.tar" -C "$tmp"
    if ($LASTEXITCODE) { throw 'Cannot unpack cache' }
    $ov = @{}
    $ov[(Resolve-Path $cache).Path] = "$tmp/$cache"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/outline-before.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/outline-before.json" -tags mygo_danmaku_render -c -o "$tmp/outline-before.exe" .
    if ($LASTEXITCODE) { throw 'Cannot build comparison with the earlier cache' }
    $order = @('previous','half','pairs','groups')
    foreach ($arm in $order) {
        & "$tmp/text-$arm.exe" '-test.run' '^TestStroke'
        if ($LASTEXITCODE) { throw "Failed stroke coverage $arm" }
    }
    $order += 'before'
    foreach ($pair in 1..8) {
        foreach ($arm in $order) {
            $exe = if ($arm -eq 'previous') { 'head' } else { "outline-$arm" }
            Write-Output "Edge $pair, $arm"
            if ($arm -ne 'before') {
                & "$tmp/text-$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkCommentStrokes$' '-test.benchtime=180ms' '-test.benchmem'
                if ($LASTEXITCODE) { throw "Failed stroke comparison $arm" }
            }
            & "$tmp/$exe.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay(FullHD)?$/Opening/CJK$' '-test.benchtime=1x' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed replay comparison $arm" }
        }
        $order = @($order[1], $order[2], $order[3], $order[4], $order[0])
    }

    foreach ($round in 1..$Rounds) {
        $order = if ($round % 2) { 'base','head' } else { 'head','base' }
        foreach ($arm in $order) {
            Write-Output "Round $round, $arm"
            $lines = & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' $playback '-test.benchtime=1x' '-test.benchmem'
            $lines
            if ($LASTEXITCODE) { throw "Failed replay $arm" }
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
