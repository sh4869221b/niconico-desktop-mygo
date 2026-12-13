# Run from this checkout with the reference commit available in Git.
# All comment responses and video frames are synthetic. No login, network
# playback or installed app is required. On Windows, -RenderD3D11 also
# draws the full sequences in a hidden window, using WARP if necessary.
# -FullHD repeats the 720p player scenarios at 1920x1080.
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
        '^Benchmark(NativeCommentReplay(FullHD)?|DanmakuPreparedStart)$'
    } else {
        '^Benchmark(NativeCommentReplay|DanmakuPreparedStart)$'
    }
    # Compare 720p and 1080p, changing only the bitmap work buffers
    # and the source rows preserved during a repack.
    $reference = 'af11c923192edafec97a2284a6968b99bdf0b11b'
    git fetch --no-tags --depth=1 origin $reference
    if ($LASTEXITCODE) { throw "Cannot fetch $reference" }
    New-Item -ItemType Directory "$tmp/previous" -Force | Out-Null
    $atlas = 'dependencies/mygo/internal/scene/atlas.go'
    $old = @($atlas, 'dependencies/mygo/internal/text/raster.go', 'dependencies/mygo/internal/text/label_phases.go', 'dependencies/mygo/internal/text/stroke.go')
    git archive -o "$tmp/previous.tar" $reference -- @old
    if ($LASTEXITCODE) { throw "Cannot export $reference" }
    tar -xf "$tmp/previous.tar" -C "$tmp/previous"
    if ($LASTEXITCODE) { throw 'Cannot unpack previous source' }
    foreach ($arm in 'previous','buffers') {
        $ov = @{}
        foreach ($path in $old) {
            if ($arm -eq 'previous' -or $path -eq $atlas) {
                $ov[(Resolve-Path $path).Path] = "$tmp/previous/$path"
            }
        }
        @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/$arm.json"
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/$arm.json" -tags mygo_danmaku_render -c -o "$tmp/$arm.exe" .
        if ($LASTEXITCODE) { throw "Cannot build $arm" }
    }
    $order = @('previous','buffers','head')
    foreach ($pair in 1..6) {
        foreach ($arm in $order) {
            Write-Output "Cache $pair, $arm"
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay(FullHD)?/Opening/(Unique|CJK)$' '-test.benchtime=1x' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed opening comparison $arm" }
        }
        $order = @($order[1], $order[2], $order[0])
    }

    # Test exact byte coverage tables for the outer ring of a stroke.
    # The variant with inverted coverage avoids a per-sample branch.
    $root = 'dependencies/mygo/internal/text'
    $table = @'
package text

import (
	"cmp"
	"math"
	"slices"
)

func strokePad(r float32) int { return int(math.Ceil(float64(r))) + 1 }

// strokeBitmap returns the coverage of a stroke along the edge of the
// coverage of b, reaching r pixels to each side of it, round at corners:
// what b dilated by r covers and b eroded by r does not. An edge pixel's
// coverage places the edge within it, so that the stroke's edges are as
// smooth as the glyph's. Color glyphs stroke the edge of their alpha.
func strokeBitmap(b bitmap, r float32) bitmap { return strokeInto(b, r, nil) }

// scratch is zeroed space for the result and optionally its padded source.
// The atlas copies the result before this storage can be reused.
func strokeInto(b bitmap, r float32, scratch []byte) bitmap {
	var k strokeKernel
	return k.outline(b, r, scratch)
}

type strokeCurve [2][256]byte

// Rounding after a maximum is equivalent to taking the maximum of
// the rounded coverages. Preserve both orders of float32 operations,
// including the final sum minus one. Zero coverage contributes nothing.
func (v *strokeCurve) fill(r, d float32) {
	for c := 1; c < 256; c++ {
		ink := min(r+float32(c)/255-d, 1)
		inverse := min(r+1-float32(255-c)/255-d, 1)
		v[0][c] = byte(max(ink+1-1, 0)*255 + 0.5)
		v[1][255-c] = byte(max(inverse+1-1, 0)*255 + 0.5)
	}
}

func (k *strokeKernel) outline(b bitmap, r float32, scratch []byte) bitmap {
	pad := strokePad(r)
	w, h := b.w+2*pad, b.h+2*pad
	// Pad the source once, including the neighborhood of edge pixels.
	// The common mask already holds exactly the coverage bytes we need.
	stride := w + 2*pad
	var smallCov [64 * 64]byte
	cov := smallCov[:]
	if size := stride * (h + 2*pad); size > len(cov) {
		if size+w*h <= len(scratch) {
			cov = scratch[w*h:][:size]
		} else {
			cov = make([]byte, size)
		}
	}
	for y := range b.h {
		row := cov[(y+2*pad)*stride+2*pad:][:b.w]
		if !b.color && !b.subpixel {
			copy(row, b.pix[y*b.w:][:b.w])
			continue
		}
		for x := range row {
			p := b.pix[4*(y*b.w+x):]
			if b.color {
				row[x] = p[3]
			} else {
				row[x] = max(p[0], p[1], p[2])
			}
		}
	}
	k.prepare(r, pad, stride)
	core, reach := k.core, r+1
	solid, ring := k.points[:k.saturated], k.points[k.saturated:]
	// Every contributing offset lies in a square of radius pad-1.
	// Track its coverage sum to skip wholly empty and wholly solid
	// neighborhoods, including the large blank areas between strokes.
	// One column sums at most 129 bytes (maximum radius 64).
	var short [256]uint16
	columns := short[:]
	if stride > len(columns) {
		columns = make([]uint16, stride)
	}
	columns = columns[:stride]
	side := 2*pad - 1
	full := 255 * side * side
	var smallInner [256]uint16
	var inner []uint16
	if core > 0 {
		if stride <= len(smallInner) {
			inner = smallInner[:stride]
		} else {
			inner = make([]uint16, stride)
		}
	}
	inset, diameter := pad-1-core, 2*core+1
	innerFull := 255 * diameter * diameter
	// The outer row and column are at least r+1 from the source.
	pix := scratch
	if w*h > len(pix) {
		pix = make([]byte, w*h)
	}
	pix = pix[: w*h : w*h]
	for y := 1; y < h-1; y++ {
		// Before the first step along each axis the square sees
		// only the zero padding, so both running sums start at zero.
		leaving := cov[y*stride:][:stride]
		entering := cov[(y+side)*stride:][:stride]
		innerLeaving := cov[(y+inset)*stride:][:stride]
		innerEntering := cov[(y+inset+diameter)*stride:][:stride]
		innerSum := 0
		for j := range inner {
			inner[j] += uint16(innerEntering[j]) - uint16(innerLeaving[j])
		}
		for j := range columns {
			columns[j] += uint16(entering[j]) - uint16(leaving[j])
		}
		sum := 0
	pixels:
		for x := 1; x < w-1; x++ {
			sum += int(columns[x+side]) - int(columns[x])
			if inner != nil {
				innerSum += int(inner[x+inset+diameter]) - int(inner[x+inset])
				// Any ink and any gap in the inner square saturate
				// both the dilation and its inverse.
				if innerSum != 0 && innerSum != innerFull {
					pix[y*w+x] = 255
					continue
				}
			}
			if sum == 0 || sum == full {
				continue
			}
			i := (y+pad)*stride + x + pad
			center := cov[i]
			// Every other pixel is at least one unit away, contributing
			// at most r to either dilation. A partly covered center thus
			// determines both maxima. A solid or empty one saturates one
			// side; only the opposite side needs a neighborhood search.
			var v float32
			if center != 0 && center != 255 {
				if r >= 1 {
					pix[y*w+x] = 255
					continue
				}
				c := float32(center) / 255
				v = min(r+c, 1) + min(reach-c, 1) - 1
			} else {
				for _, k := range solid {
					a, b := int(k.a), int(k.b)
					if cov[i+a] != center || cov[i-a] != center || cov[i+b] != center || cov[i-b] != center {
						pix[y*w+x] = 255
						continue pixels
					}
				}
				var level byte
				for _, p := range ring {
					if level >= p.limit {
						break
					}
					a, b := int(p.a), int(p.b)
					if center == 0 {
						c := max(cov[i+a], cov[i-a], cov[i+b], cov[i-b])
						level = max(level, p.curve[0][c])
					} else {
						c := min(cov[i+a], cov[i-a], cov[i+b], cov[i-b])
						level = max(level, p.curve[1][c])
					}
				}
				pix[y*w+x] = level
				continue
			}
			if v > 0 {
				pix[y*w+x] = uint8(v*255 + 0.5)
			}
		}
	}
	return bitmap{left: b.left - pad, top: b.top - pad, w: w, h: h, pix: pix}
}

type strokeOffset struct {
	a, b  int32
	x, y  int16
	d     float32
	limit byte
	curve *strokeCurve
}

// The radius determines the neighborhood and coverage. Only the
// byte offsets depend on the current glyph's padded width.
type strokeKernel struct {
	radius                  float32
	core, saturated, stride int
	points                  []strokeOffset
	curves                  []strokeCurve
}

func (k *strokeKernel) prepare(r float32, pad, stride int) {
	if k.radius != r || k.stride == 0 {
		// Inside this square even its corners are at most r-1 away.
		// A running sum can test it as a whole, so omit its offsets from
		// both passes that build the kernel. Check the rounded distance
		// with the very same calculation as for an individual offset.
		core := int(max(0, r-1) / math.Sqrt2)
		if core > 0 && float32(math.Sqrt(float64(2*core*core))) > r-1 {
			core--
		}

		k.radius, k.core, k.stride = r, core, 0
		// One quadrant enumerates all four rotations of each nonzero
		// offset. They have equal distance, so only their maximum (or
		// minimum for a solid center) can affect the result. The offsets
		// fit in int32 even at the 2048-pixel glyph and 64-pixel radius limits.

		k.points = k.points[:0]
		for dy := 0; dy < pad; dy++ {
			for dx := 1; dx < pad; dx++ {
				if dx <= core && dy <= core {
					continue
				}
				d := float32(math.Sqrt(float64(dx*dx + dy*dy)))
				if d < r+1 {
					k.points = append(k.points, strokeOffset{x: int16(dx), y: int16(dy), d: d})
				}
			}
		}
		slices.SortFunc(k.points, func(a, b strokeOffset) int { return cmp.Compare(a.d, b.d) })
		// A positive sample within r-1 always saturates the stroke. Only
		// distances in the outer ring need coverage tables.
		k.saturated = 0
		for k.saturated < len(k.points) && k.points[k.saturated].d <= r-1 {
			k.saturated++
		}
		ring := k.points[k.saturated:]
		if cap(k.curves) < len(ring) {
			k.curves = make([]strokeCurve, len(ring))
		}
		k.curves = k.curves[:len(ring)]
		for i := range ring {
			p := &ring[i]
			p.curve = &k.curves[i]
			p.curve.fill(r, p.d)
			p.limit = p.curve[0][255]
		}
	}
	if k.stride != stride {
		k.stride = stride
		for i := range k.points {
			p := &k.points[i]
			p.a = int32(int(p.y)*stride + int(p.x))
			p.b = int32(int(p.x)*stride - int(p.y))
		}
	}
}
'@
    $ov = @{}
    foreach ($file in 'layout.go','raster.go','stroke_test.go') {
        $path = (Resolve-Path "$root/$file").Path
        $txt = Get-Content $path -Raw
        $txt = $txt.Replace('labels       labelBitmaps', 'labels       labelBitmaps; strokes strokeKernel')
        $txt = $txt.Replace('mask := strokeInto(', 'mask := s.strokes.outline(').Replace('b = strokeBitmap(b, min(stroke, 128)/2)','b = s.strokes.outline(b,min(stroke,128)/2,nil)')
        $txt = $txt.Replace('radius := float32(strokeKey(', 'var ruler strokeKernel; radius := float32(strokeKey(').Replace('strokeBitmap(images[i%len(images)], radius)', 'ruler.outline(images[i%len(images)], radius, nil)')
        $txt | Set-Content "$tmp/$file"
        $ov[$path] = "$tmp/$file"
    }
    $path = (Resolve-Path "$root/stroke.go").Path
    go test -mod=readonly -buildvcs=false -c -o "$tmp/curve-head.exe" github.com/egoist/mygo/internal/text
    if ($LASTEXITCODE) { throw 'Cannot build baseline stroke test' }
    foreach ($arm in 'table','inverse') {
        if ($arm -eq 'inverse') {
            $table = $table.Replace('v[1][255-c]', 'v[1][c]')
            $from = $table.IndexOf('if center == 0 {')
            $until = $table.IndexOf('pix[y*w+x] = level')
            $table = $table.Substring(0,$from) + 'c:=max(cov[i+a]^center,cov[i-a]^center,cov[i+b]^center,cov[i-b]^center); level=max(level,p.curve[center&1][c])};' + $table.Substring($until)
        }
        $table | Set-Content "$tmp/$arm-stroke.go"
        $ov[$path] = "$tmp/$arm-stroke.go"
        @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/$arm.json"
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/$arm.json" -c -o "$tmp/curve-$arm.exe" github.com/egoist/mygo/internal/text
        if ($LASTEXITCODE) { throw "Cannot build $arm stroke test" }
        & "$tmp/curve-$arm.exe" '-test.run' '^TestStroke'
        if ($LASTEXITCODE) { throw "Wrong stroke in $arm" }
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/$arm.json" -tags mygo_danmaku_render -c -o "$tmp/$arm.exe" .
        if ($LASTEXITCODE) { throw "Cannot build $arm player" }
    }
    $order = @('head','table','inverse')
    foreach ($pair in 1..6) {
        foreach ($arm in $order) {
            Write-Output "Curves $pair, $arm"
            & "$tmp/curve-$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkCommentStrokes$' '-test.benchtime=180ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed stroke comparison $arm" }
            & "$tmp/$arm.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplay(FullHD)?/Opening/CJK$' '-test.benchtime=1x' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed curve comparison $arm" }
        }
        $order = @($order[1], $order[2], $order[0])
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
