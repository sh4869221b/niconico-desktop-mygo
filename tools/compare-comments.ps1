# Run from this checkout with the reference commit available in Git.
# All comment responses and video frames are synthetic. No login, network
# playback or installed app is required. On Windows, -RenderD3D11 also
# draws the full sequences in a hidden window, using WARP if necessary.
# -FullHD repeats the player scenarios at 1920x1080, tests 15,000
# simultaneous comments and replays a 12-second stream of CJK text.
param(
    [ValidateRange(1, 99)][int]$Rounds = 5,
    [switch]$RenderD3D11,
    [switch]$FullHD,
    [ValidatePattern('\A[0-9a-fA-F]{40}\z')]
    [string]$Baseline = '613a92ff28423c769edd134ce9aa4a414b216835'
)

$ErrorActionPreference = 'Stop'
$tmp = Join-Path ([IO.Path]::GetTempPath()) ("niconico-comments-" + [guid]::NewGuid())
$oldProcs, $oldCGO = $env:GOMAXPROCS, $env:CGO_ENABLED
Push-Location (Join-Path $PSScriptRoot '..')
try {
    $base = git rev-parse --verify --end-of-options "${Baseline}^{commit}"
    if ($LASTEXITCODE) { throw "Cannot find baseline commit $Baseline. Fetch its history before comparing." }
    $head = git rev-parse --verify HEAD
    if ($LASTEXITCODE) { throw 'Cannot resolve the candidate commit' }
    Write-Output "Baseline: $base"
    Write-Output "Candidate: $head"
    $flags = if ($RenderD3D11) { ' -RenderD3D11' } else { '' }
    if ($FullHD) { $flags += ' -FullHD' }
    Write-Output "To reproduce, check out $head and run ./tools/compare-comments.ps1 -Baseline $base -Rounds $Rounds$flags"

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
    Copy-Item tools/trace_sequence_test.go.txt "$tmp/trace_sequence_test.go"
    $windowsMixed = $FullHD -and $env:OS -eq 'Windows_NT'
    foreach ($arm in 'base','head') {
        if ($arm -eq 'base') { Push-Location "$tmp/base" }
        try {
            go test -mod=readonly -buildvcs=false -tags mygo_danmaku_render -c -o "$tmp/$arm.exe" .
            if ($LASTEXITCODE) { throw "Cannot build $arm" }
            go test -mod=readonly -buildvcs=false -c -o "$tmp/gpu-$arm.exe" github.com/egoist/mygo/internal/gpu
            if ($LASTEXITCODE) { throw "Cannot build GPU test $arm" }
            if ($windowsMixed) {
                # Some DirectWrite masks vary across processes on the same
                # host. Apply one fixed grid-fitting mode in BOTH additional,
                # untimed test builds. The timed code keeps the system mode.
                $dw = (Resolve-Path 'dependencies/mygo/internal/text/dwrite_windows.go').Path
                $src = Get-Content $dw -Raw
                $selection = 'mode, gridFit := e.mode(f, scale)'
                if (!$src.Contains($selection)) { throw "Cannot fix grid fitting for $arm" }
                $src = $src.Replace($selection, "$selection; gridFit = 1 // DWRITE_GRID_FIT_MODE_DISABLED")
                $src | Set-Content "$tmp/dwrite-$arm.go"
                $overlay = @{}
                $overlay[$dw] = "$tmp/dwrite-$arm.go"
                @{Replace=$overlay} | ConvertTo-Json | Set-Content "$tmp/font-$arm.json"
                go test -mod=readonly -buildvcs=false "-overlay=$tmp/font-$arm.json" -tags mygo_danmaku_render -c -o "$tmp/font-$arm.exe" .
                if ($LASTEXITCODE) { throw "Cannot build fixed DirectWrite test $arm" }
            }
        } finally {
            if ($arm -eq 'base') { Pop-Location }
        }
    }

    # Isolated probe of the two short sequences only. First run the original
    # test binaries, then include extra geometry and source hashes.
    $unstable = $false
    foreach ($kind in 'original', 'instrumented') {
        if ($kind -eq 'instrumented') {
            foreach ($arm in 'base','head') {
                if ($arm -eq 'base') { Push-Location "$tmp/base" }
                try {
                    $overlay = @{}
                    foreach ($name in 'native_danmaku_bench_test.go','native_danmaku_pipeline_bench_test.go') {
                        $path = (Resolve-Path $name).Path
                        $src = Get-Content $path -Raw
                        $prefix = if ($name -eq 'native_danmaku_bench_test.go') { '&d, ms' } else { 'd, wantMS' }
                        $src.Replace('t.Logf("scale=', "traceSequence(t, view, $prefix)`n`tt.Logf(`"scale=") | Set-Content "$tmp/$arm-$name"
                        $overlay[$path] = "$tmp/$arm-$name"
                    }
                    $overlay[(Join-Path $PWD 'trace_sequence_test.go')] = "$tmp/trace_sequence_test.go"
                    @{Replace=$overlay} | ConvertTo-Json | Set-Content "$tmp/trace-$arm.json"
                    go test -mod=readonly -buildvcs=false "-overlay=$tmp/trace-$arm.json" -tags mygo_danmaku_render -c -o "$tmp/$arm.exe" .
                    if ($LASTEXITCODE) { throw "Cannot build trace $arm" }
                    $overlay[(Resolve-Path 'dependencies/mygo/internal/text/dwrite_windows.go').Path] = "$tmp/dwrite-$arm.go"
                    @{Replace=$overlay} | ConvertTo-Json | Set-Content "$tmp/trace-font-$arm.json"
                    go test -mod=readonly -buildvcs=false "-overlay=$tmp/trace-font-$arm.json" -tags mygo_danmaku_render -c -o "$tmp/font-$arm.exe" .
                    if ($LASTEXITCODE) { throw "Cannot build trace fixed $arm" }
                } finally {
                    if ($arm -eq 'base') { Pop-Location }
                }
            }
        }
        foreach ($mode in 'native', 'fixed') {
            $prefix = if ($mode -eq 'native') { '' } else { 'font-' }
            $roundsToCheck = if ($mode -eq 'native') { 5 } else { 3 }
            foreach ($round in 1..$roundsToCheck) {
                foreach ($arm in 'base','head') {
                    Write-Output "$kind $mode $round $arm"
                    $lines = & "$tmp/$prefix$arm.exe" '-test.run' '^TestDanmaku(FrameSequence|PlayerTimeline)$' '-test.v'
                    if ($LASTEXITCODE) { $lines; throw "Failed rendering $arm" }
                    $pixels = @($lines | Where-Object { $_ -match 'image=' } | ForEach-Object { $_ -replace '^.*scale=', 'scale=' })
                    $trace = @($lines | Where-Object { $_ -match 'probe=' } | ForEach-Object { $_ -replace '^.*probe=', 'probe=' })
                    if ($pixels.Count -ne 60 -or ($kind -eq 'instrumented' -and $trace.Count -ne 60)) { throw 'Missing frames' }
                    if ($arm -eq 'base' -and $round -eq 1) { $ref = $pixels; $details = $trace }
                    if ($round -eq 1 -and $kind -eq 'original') { $pixels }
                    if ($arm -eq 'base') { $paired = $pixels }
                    $meta, $geom, $texels, $changed, $cross, $positions = 0, 0, 0, 0, 0, @()
                    foreach ($i in 0..59) {
                        if (($ref[$i] -split ' image=')[0] -cne ($pixels[$i] -split ' image=')[0]) { $meta++ }
                        if ($trace.Count -gt 0) {
                            if (($details[$i] -split ' texels=')[0] -cne ($trace[$i] -split ' texels=')[0]) { $geom++ }
                            if (($details[$i] -split ' texels=')[1] -cne ($trace[$i] -split ' texels=')[1]) { $texels++ }
                        }
                        if ($ref[$i] -cne $pixels[$i]) { $changed++; $positions += $i }
                        if ($paired[$i] -cne $pixels[$i]) { $cross++ }
                    }
                    Write-Output "probe $kind $mode $round $arm metadata=$meta geometry=$geom source=$texels pixels=$changed paired=$cross frames=$positions"
                    if ($meta -or $geom -or ($mode -eq 'fixed' -and ($texels -or $changed))) { $unstable = $true }
                }
            }
        }
    }
    if ($unstable) { throw 'Unstable reference or different output' }
} finally {
    Pop-Location
    $env:GOMAXPROCS, $env:CGO_ENABLED = $oldProcs, $oldCGO
    if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force }
}
