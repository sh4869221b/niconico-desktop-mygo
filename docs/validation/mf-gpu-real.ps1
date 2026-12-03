param(
    [Parameter(Mandatory=$true)][string]$Exe,
    [Parameter(Mandatory=$true)][string]$OutputDirectory,
    [ValidateSet('short','warm')][string]$Phase = 'short',
    [ValidateSet('baseline-first','gpu-first')][string]$Order = 'baseline-first'
)
$ErrorActionPreference = 'Stop'
$exePath = (Resolve-Path -LiteralPath $Exe).ProviderPath
$directory = (Resolve-Path -LiteralPath $OutputDirectory).ProviderPath
if ($directory -notmatch '^[a-zA-Z]:\\' -or $directory -match '["\r\n]') { throw 'Use a local drive directory.' }
$modes = if ($Order -eq 'baseline-first') { @('baseline','gpu') } else { @('gpu','baseline') }
$files = @{}
foreach ($mode in $modes) {
    $files[$mode] = Join-Path $directory "$Phase-$mode.json"
    if (Test-Path -LiteralPath $files[$mode]) { throw 'Use a new comparison directory.' }
}
$report = @{}
$windowSamples = @{}

function Measure-MyGoArm($mode) {
    # Do not redirect app log streams or collect private desktop/window data.
    $process = Start-Process -FilePath $exePath -ArgumentList "--diagnostic-mf-gpu-play $mode $Phase `"$($files[$mode])`"" -PassThru
    $null = $process.Handle
    $samples = [Collections.Generic.List[object]]::new()
    $watch = [Diagnostics.Stopwatch]::StartNew()
    $deadlineSeconds = if ($Phase -eq 'short') { 195 } else { 970 }
    $gpuProvider = $true
    try {
        while (-not $process.HasExited -and $watch.Elapsed.TotalSeconds -lt $deadlineSeconds) {
            $at = [DateTimeOffset]::UtcNow
            $process.Refresh()
            try {
                $cpu = $process.TotalProcessorTime.TotalSeconds
                $rss = $process.WorkingSet64
            } catch [InvalidOperationException] { break }
            $engines = @{}
            if ($gpuProvider) {
                try {
                    $rows = Get-CimInstance -ClassName Win32_PerfFormattedData_GPUPerformanceCounters_GPUEngine `
                        -Filter "Name LIKE 'pid_$($process.Id)_%'" -OperationTimeoutSec 2
                    foreach ($row in $rows) {
                        if ($null -ne $row.UtilizationPercentage -and $row.Name -match "^pid_$($process.Id)_(luid_.*_phys_[0-9]+_eng_[0-9]+_engtype_[^_]+)$") {
                            $value = [double]$row.UtilizationPercentage
                            if ($engines.ContainsKey($Matches[1]) -or $value -lt 0 -or $value -gt 100) {
                                $engines.Clear()
                                break
                            }
                            $engines[$Matches[1]] = $value
                        }
                    }
                } catch { $gpuProvider = $false }
            }
            $sampleEnd = [DateTimeOffset]::UtcNow
            $samples.Add([pscustomobject]@{At=$at; End=$sampleEnd; CPU=$cpu; RSS=$rss; GPU=$engines})
            $pause = [Math]::Max(25, 1000 - ($sampleEnd - $at).TotalMilliseconds)
            $null = $process.WaitForExit([int]$pause)
        }
        if (-not $process.HasExited) { throw "unknown: $mode did not close; the other arm was not started." }
        if (-not (Test-Path -LiteralPath $files[$mode])) { throw "unknown: $mode did not reserve a receipt." }
        $receipt = Get-Item -LiteralPath $files[$mode]
        if ($receipt.Length -eq 0 -or $receipt.Length -gt 32768) { throw "unknown: invalid $mode receipt size." }
        $run = Get-Content -LiteralPath $files[$mode] -Raw | ConvertFrom-Json
        if ($process.ExitCode -ne 0 -or $run.Reason -ne 'complete' -or -not $run.OwnerRetired) {
            throw "unknown: $mode failed ($($run.Reason)), inspect its local aggregate receipt."
        }
        return @{Run=$run; Samples=$samples}
    } finally { $process.Dispose() }
}

foreach ($mode in $modes) {
    $arm = Measure-MyGoArm $mode
    $run = $arm.Run
    $expectedPath = if ($mode -eq 'baseline') { 'mf-ui-shared-texture' } else { 'mf-owner-gpu-private' }
    $warm = $run.Warm
    $stages = $warm.Stages
    if ($run.Mode -ne $mode -or $run.Phase -ne $Phase -or $run.Path -ne $expectedPath -or
        $run.RequestedQuality -ne 'high' -or $run.DecodedWidth -ne 1920 -or $run.DecodedHeight -ne 1080 -or
        $warm.DecodedWidth -ne 1920 -or $warm.DecodedHeight -ne 1080 -or $warm.DecodedChanged -or
        $warm.Overflow -or $warm.GeometryChanged -or -not $warm.MFHardware -or -not $warm.RendererHardware -or
        $warm.RewoundPTS -ne 0 -or -not $run.Danmaku -or -not $run.CommentList -or -not $run.Follow -or
        $run.DisplayHz -le 0 -or $run.CueCount -le 0 -or $run.ListRowCount -le 0 -or
        $stages.mf_transfer.Count -le 0 -or $stages.overlay.Count -le 0 -or $stages.view.Count -le 0 -or
        $stages.present_s_ok.Count -le 1 -or $warm.FramebufferWidth -ne $run.Geometry.Video.Framebuffer[0] -or
        $warm.FramebufferHeight -ne $run.Geometry.Video.Framebuffer[1] -or
        ($mode -eq 'baseline' -and $stages.adopt.Count -ne 0) -or
        ($mode -eq 'gpu' -and $stages.adopt.Count -le 0)) {
        throw "unknown: $mode failed the path, raster, clock or rendering gate."
    }

    if ($run.WarmStartUnixMS -le 0 -or $run.WarmEndUnixMS -le $run.WarmStartUnixMS) {
        throw "unknown: missing $mode measurement bounds."
    }
    $from = [DateTimeOffset]::FromUnixTimeMilliseconds($run.WarmStartUnixMS).AddMilliseconds(1)
    $to = [DateTimeOffset]::FromUnixTimeMilliseconds($run.WarmEndUnixMS)
    $samples = @($arm.Samples | Where-Object { $_.At -ge $from -and $_.End -le $to })
    $windowSamples[$mode] = $samples
    $resources = @{sample_count=$samples.Count; cpu_and_rss='unknown'}
    if ($samples.Count -ge 10) {
        $seconds = ($samples[-1].At - $samples[0].At).TotalSeconds
        $cpu = $samples[-1].CPU - $samples[0].CPU
        if ($seconds -ge 15 -and $cpu -ge 0) {
            $resources.cpu_and_rss = 'sampled'
            $resources.cpu_cores = $cpu / $seconds
            $resources.sample_span_sec = $seconds
            $resources.rss_max_mib = ($samples | Measure-Object -Property RSS -Maximum).Maximum / 1MB
        }
    }
    $report[$mode] = @{run=$run; resources=$resources}
}

$a, $b = $report.baseline.run, $report.gpu.run
$matched = ($a.Geometry | ConvertTo-Json -Depth 8 -Compress) -eq ($b.Geometry | ConvertTo-Json -Depth 8 -Compress)
$matched = $matched -and $a.DisplayHz -eq $b.DisplayHz -and $a.CueCount -eq $b.CueCount -and $a.ListRowCount -eq $b.ListRowCount
$report.matched_geometry_display_and_comment_state = $matched

$gpu = @{}
foreach ($kind in '3D','Copy','VideoDecode','VideoProcessing') {
    $perMode = @{}
    $approved = $matched
    $identities = $null
    foreach ($mode in 'baseline','gpu') {
        $samples = $windowSamples[$mode]
        $keys = @($samples | ForEach-Object { $_.GPU.Keys } | Where-Object { $_.EndsWith("_engtype_$kind") } | Sort-Object -Unique)
        if ($keys.Count -eq 0 -or ($null -ne $identities -and ($keys -join ',') -ne $identities)) {
            $approved = $false
            break
        }
        $identities = $keys -join ','
        $values = @()
        $times = @()
        foreach ($entry in $samples) {
            if (@($keys | Where-Object { $entry.GPU.ContainsKey($_) }).Count -ne $keys.Count) { continue }
            $values += ($keys | ForEach-Object { $entry.GPU[$_] } | Measure-Object -Maximum).Maximum
            $times += $entry.At
        }
        if ($values.Count -lt 10 -or ($times[-1] - $times[0]).TotalSeconds -lt 15) { $approved = $false; break }
        $stats = $values | Measure-Object -Average -Maximum
        $perMode[$mode] = @{matched_engines=$keys.Count; samples=$values.Count; span_seconds=($times[-1] - $times[0]).TotalSeconds; mean_of_max_percent=$stats.Average; max_percent=$stats.Maximum}
    }
    if ($approved) { $gpu[$kind] = $perMode } else { $gpu[$kind] = 'unknown' }
}
$report.gpu_by_matched_engine_type = $gpu
$armA = $a.Warm.Stages
$armB = $b.Warm.Stages
$report.transfer_ratio = $armB.mf_transfer.Count / [double]$armA.mf_transfer.Count
$report.gpu_adoption_fraction = $armB.adopt.Count / [double]$armB.mf_transfer.Count
$report.frame_coverage_comparable = $report.transfer_ratio -ge 0.95 -and $report.transfer_ratio -le 1.05 -and
    $report.gpu_adoption_fraction -ge 0.95 -and $armB.adopt.Count -le ($armB.mf_transfer.Count + 2)
$report.app_cadence_comparable = $matched -and $report.frame_coverage_comparable
$report.buffering_observed = $a.BufferedViews -gt 0 -or $b.BufferedViews -gt 0 -or
    $a.Warm.BufferedAtStart -or $b.Warm.BufferedAtStart -or $a.Warm.BufferedAtEnd -or $b.Warm.BufferedAtEnd -or
    $armA.mf_buffering_started.Count -gt 0 -or $armB.mf_buffering_started.Count -gt 0 -or
    $armA.mf_buffering_ended.Count -gt 0 -or $armB.mf_buffering_ended.Count -gt 0
$report.baseline_hitch_reproduced = $Phase -eq 'warm' -and $armA.present_s_ok.Interval.AtLeast100MS -ge 5
$report | ConvertTo-Json -Depth 14
if (-not $report.app_cadence_comparable) { throw 'unknown: comparison conditions or frame coverage did not match.' }
