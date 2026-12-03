param([Parameter(Mandatory=$true)][string]$TestExe, [ValidateSet('off','show')][string]$Danmaku = 'off')
$ErrorActionPreference = 'Stop'
$test = (Resolve-Path $TestExe).Path
$temp = Join-Path ([IO.Path]::GetTempPath()) ('mygo-gpu-1080p-' + [guid]::NewGuid())
$null = New-Item -ItemType Directory -Path $temp
$report = @{}
$windowSamples = @{}
$previousDanmaku = $env:MYGO_MF_GPU_DANMAKU
$env:MYGO_MF_GPU_DANMAKU = $Danmaku
$previousMode = $env:MYGO_MF_GPU_1080P
try {
    foreach ($mode in 'baseline','gpu') {
        $env:MYGO_MF_GPU_1080P = $mode
        $out = Join-Path $temp "$mode.txt"
        $err = Join-Path $temp "$mode.err.txt"
        $p = Start-Process -FilePath $test -ArgumentList @('-test.run','^TestMFGPU1080p$','-test.v','-test.timeout=100s') -PassThru -RedirectStandardOutput $out -RedirectStandardError $err
        $samples = @()
        $hasGpuProvider = $true
        while (-not $p.HasExited -and $samples.Count -lt 105) {
            $p.Refresh()
            try {
                $cpu = $p.TotalProcessorTime.TotalSeconds
                $rss = $p.WorkingSet64
            } catch [InvalidOperationException] { break }
            $at = [DateTimeOffset]::UtcNow
            $engines = @{}
            if ($hasGpuProvider) {
                try {
                    $rows = Get-CimInstance -ClassName Win32_PerfFormattedData_GPUPerformanceCounters_GPUEngine `
                        -Filter "Name LIKE 'pid_$($p.Id)_%'" -OperationTimeoutSec 2
                    foreach ($row in $rows) {
                        if ($null -ne $row.UtilizationPercentage -and $row.Name -match "^pid_$($p.Id)_(luid_.*_phys_[0-9]+_eng_[0-9]+_engtype_[^_]+)$") {
                            $engines[$Matches[1]] = [double]$row.UtilizationPercentage
                        }
                    }
                } catch { $hasGpuProvider = $false }
            }
            $samples += [pscustomobject]@{At=$at; SampleEnd=[DateTimeOffset]::UtcNow; CPU=$cpu; RSS=$rss; GPU=$engines}
            $spent = ([DateTimeOffset]::UtcNow - $at).TotalMilliseconds
            $null = $p.WaitForExit([int][Math]::Max(25, 1000 - $spent))
        }
        if (-not $p.WaitForExit(3000)) { throw "unknown: $mode did not finish within the bounded trial" }
        $line = Get-Content $out | Where-Object { $_.StartsWith('MYGO_GPU_1080P ') }
        if (@($line).Count -ne 1) { throw "unknown: $mode did not produce one result (exit $($p.ExitCode))" }
        $run = $line.Substring('MYGO_GPU_1080P '.Length) | ConvertFrom-Json
        if ($p.ExitCode -ne 0) {
            $run | ConvertTo-Json -Depth 10
            throw "unknown: $mode did not pass the native measurement gates"
        }
        $from = [DateTimeOffset]::FromUnixTimeMilliseconds($run.warm_start_unix_ms).AddMilliseconds(1)
        $to = [DateTimeOffset]::FromUnixTimeMilliseconds($run.warm_end_unix_ms)
        $inWindow = @($samples | Where-Object { $_.At -ge $from -and $_.SampleEnd -le $to })
        $windowSamples[$mode] = $inWindow
        $resources = @{sample_count=$inWindow.Count; cpu_and_rss='unknown'}
        if ($inWindow.Count -ge 10) {
            $seconds = ($inWindow[-1].At - $inWindow[0].At).TotalSeconds
            if ($seconds -ge 15) {
                $resources.cpu_and_rss = 'sampled'
                $resources.cpu_cores = ($inWindow[-1].CPU - $inWindow[0].CPU) / $seconds
                $resources.sample_span_sec = $seconds
                $resources.rss_max_mib = ($inWindow | Measure-Object -Property RSS -Maximum).Maximum / 1MB
            }
        }
        $report[$mode] = @{run=$run; resources=$resources}
    }
    $a, $b = $report.baseline.run, $report.gpu.run
    $equal = $true
    foreach ($field in 'fixture_sha256','requested_quality','decoded_width','decoded_height','danmaku','client_dip','video_viewport_dip','video_picture_dip','reduced_motion','generated_comments') {
        if (($a.$field | ConvertTo-Json -Compress) -ne ($b.$field | ConvertTo-Json -Compress)) { $equal = $false }
    }
    if ($a.warm.FramebufferWidth -ne $b.warm.FramebufferWidth -or $a.warm.FramebufferHeight -ne $b.warm.FramebufferHeight) { $equal = $false }
    # Compare only identical physical engine populations and sample coverage.
    # Neither a PID nor the physical identities are included in the receipt.
    $gpu = @{}
    foreach ($kind in '3D','Copy','VideoDecode','VideoProcessing') {
        $reportByMode = @{}
        $approved = $equal
        $identities = $null
        foreach ($mode in 'baseline','gpu') {
            $samples = $windowSamples[$mode]
            $keys = @($samples | ForEach-Object { $_.GPU.Keys } | Where-Object { $_.EndsWith("_engtype_$kind") } | Sort-Object -Unique)
            if ($keys.Count -eq 0 -or ($null -ne $identities -and ($keys -join ',') -ne $identities)) { $approved = $false; break }
            $identities = $keys -join ','
            $values = @()
            $times = @()
            foreach ($entry in $samples) {
                $set = @($keys | Where-Object { $entry.GPU.ContainsKey($_) })
                if ($set.Count -ne $keys.Count) { continue }
                $maximum = ($keys | ForEach-Object { $entry.GPU[$_] } | Measure-Object -Maximum).Maximum
                $values += $maximum
                $times += $entry.At
            }
            if ($values.Count -lt 10 -or ($times[-1] - $times[0]).TotalSeconds -lt 15) { $approved = $false; break }
            $stats = $values | Measure-Object -Average -Maximum
            $reportByMode[$mode] = @{samples=$values.Count; mean_of_max_percent=$stats.Average; max_percent=$stats.Maximum}
        }
        if ($approved) { $gpu[$kind] = $reportByMode } else { $gpu[$kind] = 'unknown' }
    }
    $report.gpu_by_matched_engine_type = $gpu
    $report.geometry_and_fixture_match = $equal
    $reference = $a.warm.Stages.mf_transfer.Count
    $report.gpu_adopt_fraction_of_baseline = $b.warm.Stages.adopt.Count / [double]$reference
    $report.app_cadence_comparable = $equal -and $report.gpu_adopt_fraction_of_baseline -ge 0.95
    $report.empty_damage_path_observed = $b.warm.Stages.empty_damage_submission.Count -gt 0
    $report | ConvertTo-Json -Depth 12
    if (-not $equal) { throw 'unknown: generated asset or actual geometry did not match' }
} finally {
    $env:MYGO_MF_GPU_1080P = $previousMode
    $env:MYGO_MF_GPU_DANMAKU = $previousDanmaku
    Remove-Item -LiteralPath $temp -Recurse -Force -ErrorAction SilentlyContinue
}
