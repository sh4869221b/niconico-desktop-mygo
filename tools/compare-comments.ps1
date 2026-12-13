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
    if ($images.base.Count -ne 60 -or ($images.base -join '|') -cne ($images.head -join '|')) {
        $images.base
        $images.head
        throw 'Different danmaku sequence'
    }
    Write-Output 'All 60 frame hashes and active counts match.'

    $playback = if ($FullHD) {
        '^Benchmark(NativeCommentReplay(FullHD)?|NativeCommentLimit|DanmakuPreparedStart|DanmakuSubtitles)$'
    } else {
        '^Benchmark(NativeCommentReplay|DanmakuPreparedStart|DanmakuSubtitles)$'
    }
    $layouts = $null
    $expected = $null
    $checks = if ($FullHD) { 20 } else { 11 }
    # Isolate redundant decoder lookahead checks.
    $path=(Resolve-Path 'native_comment_tokens.go').Path
    $raw=(Get-Content $path -Raw).Replace("`r`n","`n")
    $start=$raw.IndexOf('func (threads *commentThreads) readCommentRow(')
    $stop=$raw.Length
    $order=@('head')

    $code=@'
func (threads *commentThreads) readCommentRow(d *jsontext.Decoder, row *timedComment, keep bool) error {
	var authorID string
	err := commentContainer(d, '{', '}', func() error {
		t, err := d.ReadToken()
		if err != nil || t.Kind() != '"' {
			return errInvalidStreamJSON
		}
		switch commentField(t.String()) {
		case "body":
			switch d.PeekKind() {
			case 'n':
				err = d.SkipValue()
			case '"':
				if keep {
					// Decode directly into the string. The decoder already
					// knows whether this UTF-8 value needs unescaping.
					err = jsonv2.UnmarshalDecode(d, &row.Body)
				} else {
					err = d.SkipValue()
				}
			default:
				return errInvalidStreamJSON
			}
		case "vposMs":
			v, e := d.ReadValue()
			if e != nil {
				return e
			}
			if v[0] != 'n' {
				row.VposMs, err = strconv.ParseInt(string(v), 10, 64)
			}
		case "commands":
			if keep {
				err = threads.readCommands(d, &row.Commands)
			} else {
				err = skipCommentCommands(d)
			}
		case "userId":
			// Unlike body, userId accepts any JSON: only a string identifies an author.
			authorID = ""
			if keep && d.PeekKind() == '"' {
				t, err = d.ReadToken()
				if err == nil {
					authorID = t.String()
				}
			} else {
				err = d.SkipValue()
			}
		default:
			err = d.SkipValue()
		}
		return err
	})
	if err == nil && authorID != "" {
		row.author = threads.scope.author(authorID, row.Commands)
	}
	return err
}

func skipCommentCommands(d *jsontext.Decoder) error {
	return commentContainer(d, '[', ']', func() error {
		if k := d.PeekKind(); k != '"' && k != 'n' {
			return errInvalidStreamJSON
		}
		return d.SkipValue()
	})
}

// Match the ordinary decoder's case-insensitive field names; unknown fields are skipped.
func commentField(key string) string {
	if key == "" {
		return ""
	}
	// The four initials have only ASCII case equivalents. Select one
	// candidate before comparing the whole key, including Unicode folds.
	var name string
	switch key[0] {
	case 'b', 'B':
		name = "body"
	case 'c', 'C':
		name = "commands"
	case 'u', 'U':
		name = "userId"
	case 'v', 'V':
		name = "vposMs"
	default:
		return ""
	}
	if key == name || strings.EqualFold(key, name) {
		return name
	}
	return ""
}

// Decode the first array directly into a small shared block. Clip each
// result to its length so appending to one row can never affect another.
// A repeated commands field must merge into the row under the usual v1
// rules, including null elements that leave earlier values in place.
func (threads *commentThreads) readCommands(d *jsontext.Decoder, dst *[]string) error {
	if *dst != nil || d.PeekKind() != '[' {
		return jsonv2.UnmarshalDecode(d, dst)
	}
	const common = 4
	if len(threads.commands) < common {
		threads.commands = make([]string, 128)
	}
	*dst = threads.commands[:0:common]
	if err := jsonv2.UnmarshalDecode(d, dst); err != nil {
		return err
	}
	if n := len(*dst); n <= common {
		threads.commands = threads.commands[n:]
		*dst = (*dst)[:n:n]
	} else {
		// The decoder grew a separate slice for a longer array.
		clear(threads.commands[:common])
	}
	return nil
}
'@
    $src=$raw.Substring(0,$start)+$code+"`n"+$raw.Substring($stop)

    $src | Set-Content "$tmp/peek-pos.go"
    $ov=@{}
    $ov[$path]="$tmp/peek-pos.go"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/peek-pos.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/peek-pos.json" -tags mygo_danmaku_render -c -o "$tmp/peek-pos.exe" .
    if ($LASTEXITCODE) { throw 'Cannot build decoder trial pos' }
    & "$tmp/peek-pos.exe" '-test.run' 'Test.*Comment.*(Command|Row|Decode|Author|Token|Across|Request)|TestLargeComment|TestReadCommentBlocks|Fuzz.*Comment'
    if ($LASTEXITCODE) { throw 'Decoder trial pos differs from reference' }
    $order += 'pos'

    $code=@'
func (threads *commentThreads) readCommentRow(d *jsontext.Decoder, row *timedComment, keep bool) error {
	var authorID string
	first, err := d.ReadToken()
	if err != nil {
		return err
	}
	if first.Kind() == 'n' {
		return nil
	}
	if first.Kind() != '{' {
		return errInvalidStreamJSON
	}
	for {
		t, err := d.ReadToken()
		if err != nil {
			return err
		}
		if t.Kind() == '}' {
			break
		}
		if t.Kind() != '"' {
			return errInvalidStreamJSON
		}
		switch commentField(t.String()) {
		case "body":
			if keep {
				err = jsonv2.UnmarshalDecode(d, &row.Body)
			} else {
				if k := d.PeekKind(); k != '"' && k != 'n' {
					return errInvalidStreamJSON
				}
				err = d.SkipValue()
			}
		case "vposMs":
			v, e := d.ReadValue()
			if e != nil {
				return e
			}
			if v[0] != 'n' {
				row.VposMs, err = strconv.ParseInt(string(v), 10, 64)
			}
		case "commands":
			if keep {
				err = threads.readCommands(d, &row.Commands)
			} else {
				err = skipCommentCommands(d)
			}
		case "userId":
			// Unlike body, userId accepts any JSON: only a string identifies an author.
			authorID = ""
			if keep && d.PeekKind() == '"' {
				t, err = d.ReadToken()
				if err == nil {
					authorID = t.String()
				}
			} else {
				err = d.SkipValue()
			}
		default:
			err = d.SkipValue()
		}
		if err != nil {
			return err
		}
	}
	if authorID != "" {
		row.author = threads.scope.author(authorID, row.Commands)
	}
	return nil
}

func skipCommentCommands(d *jsontext.Decoder) error {
	return commentContainer(d, '[', ']', func() error {
		if k := d.PeekKind(); k != '"' && k != 'n' {
			return errInvalidStreamJSON
		}
		return d.SkipValue()
	})
}

// Match the ordinary decoder's case-insensitive field names; unknown fields are skipped.
func commentField(key string) string {
	if key == "" {
		return ""
	}
	// The four initials have only ASCII case equivalents. Select one
	// candidate before comparing the whole key, including Unicode folds.
	var name string
	switch key[0] {
	case 'b', 'B':
		name = "body"
	case 'c', 'C':
		name = "commands"
	case 'u', 'U':
		name = "userId"
	case 'v', 'V':
		name = "vposMs"
	default:
		return ""
	}
	if key == name || strings.EqualFold(key, name) {
		return name
	}
	return ""
}

// Decode the first array directly into a small shared block. Clip each
// result to its length so appending to one row can never affect another.
// A repeated commands field must merge into the row under the usual v1
// rules, including null elements that leave earlier values in place.
func (threads *commentThreads) readCommands(d *jsontext.Decoder, dst *[]string) error {
	if *dst != nil {
		return jsonv2.UnmarshalDecode(d, dst)
	}
	const common = 4
	if len(threads.commands) < common {
		threads.commands = make([]string, 128)
	}
	*dst = threads.commands[:0:common]
	if err := jsonv2.UnmarshalDecode(d, dst); err != nil {
		return err
	}
	if n := len(*dst); n <= common {
		threads.commands = threads.commands[n:]
		*dst = (*dst)[:n:n]
	} else {
		// The decoder grew a separate slice for a longer array.
		clear(threads.commands[:common])
	}
	return nil
}
'@
    $src=$raw.Substring(0,$start)+$code+"`n"+$raw.Substring($stop)

    $src | Set-Content "$tmp/peek-direct.go"
    $ov=@{}
    $ov[$path]="$tmp/peek-direct.go"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/peek-direct.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/peek-direct.json" -tags mygo_danmaku_render -c -o "$tmp/peek-direct.exe" .
    if ($LASTEXITCODE) { throw 'Cannot build decoder trial direct' }
    & "$tmp/peek-direct.exe" '-test.run' 'Test.*Comment.*(Command|Row|Decode|Author|Token|Across|Request)|TestLargeComment|TestReadCommentBlocks|Fuzz.*Comment'
    if ($LASTEXITCODE) { throw 'Decoder trial direct differs from reference' }
    $order += 'direct'

    foreach ($pair in 1..9) {
        foreach ($arm in $order) {
            Write-Output "Peek $pair, $arm"
            $app = if ($arm -eq 'head') { 'head' } else { "peek-$arm" }
            & "$tmp/$app.exe" '-test.run' '^$' '-test.bench' '^Benchmark(CommentRequest|AnonymousCommentRequest|CommentResponse)$' '-test.benchtime=260ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Failed input check for $arm" }
        }
        $order=@($order[1..($order.Count-1)])+@($order[0])
    }
    # Test a bulk write for full coverage against the original bit scan.
    $outline=(Resolve-Path 'dependencies/mygo/internal/text/stroke.go').Path
    $tests=(Resolve-Path 'dependencies/mygo/internal/text/stroke_test.go').Path
    $original=(Get-Content $outline -Raw).Replace("`r`n","`n")
    $begin=$original.IndexOf('for covered != 0 {')
    $end=$original.IndexOf('for near != 0 {',$begin)
    $bulk=@'
if covered != 0 {
				span := pix[off+radius:][:n]
				v := covered >> radius
				for len(span) >= 8 && v != 0 {
					binary.LittleEndian.PutUint64(span, strokeBytes(byte(v)))
					span = span[8:]
					v >>= 8
				}
				for v != 0 {
					span[bits.TrailingZeros64(v)] = 255
					v &= v - 1
				}
			}
'@
    $method=@'
func strokeBytes(c byte) uint64 {
	const lane = 0x0101010101010101
	const low = 0x7f7f7f7f7f7f7f7f
	v := uint64(c) * lane & 0x8040201008040201
	return ((((v & low) + low) | v) >> 7 & lane) * 255
}
'@
    $hot=@'
func BenchmarkHotStrokes(b *testing.B) {
	s := New()
	defer s.CloseEngine()
	for _, height := range []int{360, 540, 720, 1080, 1440, 2160} {
		style := Style{Family: "Arial", Size: float32(height) * 26 / 360, Weight: 700, Lang: "ja", LineHeight: 1.15}
		l := s.Layout(Params{Text: "弾幕テスト漢字あ日様野良猫！abc#0123456", Style: style})
		var images []bitmap
		for _, g := range l.Lines[0].Glyphs {
			bm := s.engine().glyph(g.Font, g.ID, 1, 0, 0, false)
			if bm.w > 0 && bm.h > 0 {
				bm.pix = bytes.Clone(bm.pix)
				images = append(images, bm)
			}
		}
		if len(images) == 0 {
			b.Skip("no system glyphs available")
		}
		radius := float32(strokeKey(2*float32(height)/280)) / 32
		b.Run(fmt.Sprint(height), func(b *testing.B) {
			i := 0
			var k strokeKernel;var pool labelCache
			for b.Loop() {
				m:=images[i%len(images)]
  pad:=strokePad(radius)
  w,h:=m.w+pad*2,m.h+pad*2
  var small [64*64]byte
  buf:=small[:]
  if size:=(w+2*pad)*(h+2*pad); size>len(buf) {buf=pool.strokeSpace(size+w*h)}
  k.outline(m,radius,buf)
				i++
			}
		})
	}
}
'@
    $verify=@'
func TestStrokeEightPixels(t *testing.T) {
 for value:=range 256 {
   row:=strokeBytes(byte(value))
   for j:=range 8 {
      want:=byte((value>>j)&1)*255
      if byte(row>>(8*j))!=want {t.Fatalf("mask %d at %d",value,j)}
   }
 }
}
'@
    ($original.Substring(0,$begin)+$bulk+"`n"+$original.Substring($end)+"`n"+$method) | Set-Content "$tmp/bulk.go"
    $content=(Get-Content $tests -Raw)+"`n"+$hot
    $content | Set-Content "$tmp/plain_test.go"
    ($content+"`n"+$verify) | Set-Content "$tmp/word_test.go"
    $order=@('plain','word')
    foreach ($arm in $order) {
        $ov=@{}
        $ov[$tests]="$tmp/${arm}_test.go"
        if ($arm -eq 'word') { $ov[$outline]="$tmp/bulk.go" }
        @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/$arm.json"
        go test -mod=readonly -buildvcs=false "-overlay=$tmp/$arm.json" -c -o "$tmp/text-$arm.exe" github.com/egoist/mygo/internal/text
        if ($LASTEXITCODE) { throw "Cannot build stroke tests $arm" }
        & "$tmp/text-$arm.exe" '-test.run' '^TestStroke'
        if ($LASTEXITCODE) { throw "Changed stroke bitmap $arm" }
    }
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/word.json" -tags mygo_danmaku_render -c -o "$tmp/word.exe" .
    if ($LASTEXITCODE) { throw 'Cannot build alternate outline' }
    $ref=$null
    foreach ($pair in 1..9) {
        foreach ($arm in $order) {
            Write-Output "Outline $pair, $arm"
            & "$tmp/text-$arm.exe" '-test.run' '^$' '-test.bench' '^Benchmark(Hot|Comment)Strokes$' '-test.benchtime=230ms' '-test.benchmem'
            if ($LASTEXITCODE) { throw "Cannot time stroke writes $arm" }
            $app = if ($arm -eq 'word') { 'word' } else { 'head' }
            $lines = & "$tmp/$app.exe" '-test.run' '^$' '-test.bench' '^BenchmarkNativeCommentReplayFullHD$/(Dense|Opening)$/CJK$' '-test.benchtime=1x' '-test.benchmem'
            $lines
            if ($LASTEXITCODE) { throw "Cannot time stroke playback $arm" }
            $counts = @($lines | Where-Object { $_ -match 'frame-counts=' } | ForEach-Object { $_ -replace '^.*frame-counts=', '' })
            if ($null -eq $ref) { $ref = $counts -join '|' }
            if ($counts.Count -ne 2 -or ($counts -join '|') -cne $ref) { throw "Stroke playback changed in $arm" }
        }
        $order=@($order[1], $order[0])
    }
    # Compare storage policies only when the mask suffers repeated overflow.
    $ov=@{}
    $path=(Resolve-Path 'dependencies/mygo/internal/text/label_phases.go').Path
    $src=(Get-Content $path -Raw).Replace("`r`n","`n")
    $src=$src.Replace(('package text').Replace("`r`n","`n"), @'
package text; import ("flag";"encoding/binary";"math/bits")
'@)
    $src=$src.Replace(('type phaseCache struct {').Replace("`r`n","`n"), @'
var policy = flag.String("strokeStore","","")
type phaseCache struct {
'@)
    $src=$src.Replace(('if !color || !c.burst || s.frame-c.frame > 8 {').Replace("`r`n","`n"), @'
if !c.burst || s.frame-c.frame > maxAge {
'@)
    $src=$src.Replace(('burst: color').Replace("`r`n","`n"), @'
burst: true
'@)
    $src=$src.Replace(('if h.mask.entries != nil && frame-h.mask.frame > 8 {').Replace("`r`n","`n"), @'
if h.mask.entries != nil && (frame-h.mask.frame > 16 || !h.mask.burst && frame-h.mask.frame > 8) {
'@)
    $src=$src.Replace(('if total > phaseBytes {').Replace("`r`n","`n"), @'
maxAge:=uint64(8)
 limit:=phaseBytes
 if !color {
  maxAge=16
  if len(a.Pix)>=phaseBytes {
   switch *policy {
   case "steady","sample":limit=phaseBytes/4
   case "medium":limit=phaseBytes/2
   }
  }
 }
 if total > limit {
'@)
    $src=$src.Replace(('if old.sourceW != 0 {').Replace("`r`n","`n"), @'
if old.sourceW != 0 && !color {
  size := int(g.W)*int(g.H)
  if cap(h.stroke)<size { h.stroke=make([]byte,size) }
  expandWords(h.stroke[:size],pixels)
  pixels=h.stroke[:size]
 }else if old.sourceW != 0 {
'@)
    $src=$src.Replace(('type savedPhase struct {').Replace("`r`n","`n"), @'
func bitsBytes(c byte) uint64 {
	const lane = 0x0101010101010101
	const low = 0x7f7f7f7f7f7f7f7f
	v := uint64(c) * lane & 0x8040201008040201
	return ((((v & low) + low) | v) >> 7 & lane) * 255
}

func compressWords(dst, src []byte) int {
	n := 0
	for len(src) >= 64 {
		var f, k uint64
		for j := 0; j < 64; j += 8 {
			p := binary.LittleEndian.Uint64(src[j:])
			f |= coverageBits(p) << j
			k |= coverageBits(^p) << j
		}
		k &= f
		if n+16+bits.OnesCount64(k)>len(dst){return 0};binary.LittleEndian.PutUint64(dst[n:], f)
		binary.LittleEndian.PutUint64(dst[n+8:], k)
		n += 16
		for k != 0 {
			i := bits.TrailingZeros64(k)
			dst[n] = src[i]
			n++
			k &= k - 1
		}
		src = src[64:]
	}
	if n+len(src)>len(dst){return 0};return n + copy(dst[n:], src)
}

func expandWords(dst, src []byte) {
	for len(dst) >= 64 {
		k := binary.LittleEndian.Uint64(src[8:])
		for j := 0; j < 8; j++ {
			binary.LittleEndian.PutUint64(dst[j*8:], bitsBytes(src[j]))
		}
		src = src[16:]
		for k != 0 {
			dst[bits.TrailingZeros64(k)] = src[0]
			src = src[1:]
			k &= k - 1
		}
		dst = dst[64:]
	}
	copy(dst, src)
}

type savedPhase struct {
'@)
    $src | Set-Content "$tmp/masktrial-label_phases.go"
    $ov[$path]="$tmp/masktrial-label_phases.go"
    $path=(Resolve-Path 'dependencies/mygo/internal/text/raster.go').Path
    $src=(Get-Content $path -Raw).Replace("`r`n","`n")
    $src=$src.Replace(('s.MaskAtlas.Put(x, y, mask.w, mask.h, mask.pix, mask.w)').Replace("`r`n","`n"), @'
if p, ok:=s.labels.(*labelCache);ok&&p.mask.burst&&p.mask.entries!=nil {
 c:=&p.mask
 size:=mask.w*mask.h
 if size<=256<<10 && len(c.entries)<4096 && len(c.pixels)+size/4<=cap(c.pixels) {
   if _,ok:=c.entries[key];!ok {
    e:=savedPhase{scale:scale,offset:uint32(len(c.pixels)),image:GlyphImage{OK:true,W:uint16(mask.w),H:uint16(mask.h),Left:float32(mask.left),Top:float32(mask.top)}}
    dst:=c.pixels[len(c.pixels):cap(c.pixels)]
    n:=0
    if *policy!="flat"&&*policy!="sample"{ n=compressWords(dst,mask.pix[:size]); e.sourceW=uint16(mask.w) } else if len(dst)>=size {n=copy(dst,mask.pix[:size])}
    if n>0 {c.entries[key]=e;c.pixels=c.pixels[:len(c.pixels)+n]}
   }
 }
}
s.MaskAtlas.Put(x,y,mask.w,mask.h,mask.pix,mask.w)
'@)
    $src | Set-Content "$tmp/masktrial-raster.go"
    $ov[$path]="$tmp/masktrial-raster.go"
    @{Replace=$ov} | ConvertTo-Json | Set-Content "$tmp/masks.json"
    go test -mod=readonly -buildvcs=false "-overlay=$tmp/masks.json" -tags mygo_danmaku_render -c -o "$tmp/masks.exe" .
    if ($LASTEXITCODE) { throw 'Cannot build coverage experiment' }
    $order=@('head','flat','words','medium','sample','steady')
    $ref=$null
    foreach ($pair in 1..7) {
        foreach ($arm in $order) {
            Write-Output "Masks $pair, $arm"
            $flags=@('-test.run','^$','-test.bench','^BenchmarkNativeCommentReplay(FullHD)?$/(Dense|Opening)$/CJK$','-test.benchtime=1x','-test.benchmem')
            if ($arm -eq 'head') { $lines = & "$tmp/head.exe" @flags }
            else { $lines = & "$tmp/masks.exe" @flags "-strokeStore=$arm" }
            $lines
            if ($LASTEXITCODE) { throw "Cannot time mask policy $arm" }
            $counts = @($lines | Where-Object { $_ -match 'frame-counts=' } | ForEach-Object { $_ -replace '^.*frame-counts=', '' })
            if ($null -eq $ref) { $ref = $counts -join '|' }
            if ($counts.Count -ne 4 -or ($counts -join '|') -cne $ref) { throw "Mask playback changed in $arm" }
        }
        $order=@($order[1..5])+@($order[0])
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
    if ($FullHD) { Write-Output 'All 15,000 restored layouts match for repeated and distinct text.' }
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
