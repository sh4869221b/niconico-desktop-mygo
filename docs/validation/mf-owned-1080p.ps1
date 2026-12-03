param([Parameter(Mandatory=$true)][string]$TestExe)
$ErrorActionPreference = 'Stop'
$test = (Resolve-Path $TestExe).Path
$temp = Join-Path ([IO.Path]::GetTempPath()) ('mygo-owned-1080p-' + [guid]::NewGuid())
$null = New-Item -ItemType Directory -Path $temp
$report = @{}
$previousMode = $env:MYGO_MF_OWNED_1080P
try {
    foreach ($mode in 'baseline','owner') {
        $env:MYGO_MF_OWNED_1080P = $mode
        $out = Join-Path $temp "$mode.txt"
        $err = Join-Path $temp "$mode.err.txt"
        $p = Start-Process -FilePath $test -ArgumentList @('-test.run','^TestFrameServerOwned1080p$','-test.v','-test.timeout=100s') -PassThru -RedirectStandardOutput $out -RedirectStandardError $err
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
                        if ($row.Name -match "^pid_$($p.Id)_luid_.*_engtype_([^_]+)$") {
                            $key = $Matches[1]
                            $engines[$key] = [Math]::Max([double]$engines[$key], [double]$row.UtilizationPercentage)
                        }
                    }
                } catch { $hasGpuProvider = $false }
            }
            $samples += [pscustomobject]@{At=$at; SampleEnd=[DateTimeOffset]::UtcNow; CPU=$cpu; RSS=$rss; GPU=$engines}
            $null = $p.WaitForExit(1000)
        }
        if (-not $p.WaitForExit(3000)) { throw "unknown: $mode did not finish within the bounded trial" }
        $line = Get-Content $out | Where-Object { $_.StartsWith('MYGO_OWNED_1080P ') }
        if (@($line).Count -ne 1) { throw "unknown: $mode did not produce one result (exit $($p.ExitCode))" }
        $run = $line.Substring('MYGO_OWNED_1080P '.Length) | ConvertFrom-Json
        if ($p.ExitCode -ne 0) {
            $run | ConvertTo-Json -Depth 10
            throw "unknown: $mode did not pass the native measurement gates"
        }
        $from = [DateTimeOffset]::FromUnixTimeMilliseconds($run.warm_start_unix_ms).AddMilliseconds(1)
        $to = [DateTimeOffset]::FromUnixTimeMilliseconds($run.warm_end_unix_ms)
        $inWindow = @($samples | Where-Object { $_.At -ge $from -and $_.SampleEnd -le $to })
        $gpu = @{}
        foreach ($key in ($inWindow | ForEach-Object { $_.GPU.Keys } | Sort-Object -Unique)) {
            $values = @($inWindow | Where-Object { $_.GPU.ContainsKey($key) } | ForEach-Object { $_.GPU[$key] })
            if ($values.Count -ge 10) {
                $stats = $values | Measure-Object -Average -Maximum
                $gpu[$key] = @{samples=$values.Count; mean_of_max_percent=$stats.Average; max_percent=$stats.Maximum}
            }
        }
        $resources = @{sample_count=$inWindow.Count; gpu_by_engine_type=$gpu; cpu_and_rss='unknown'; gpu='unknown'}
        if ($gpu.Count) { $resources.gpu = 'sampled'; }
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
    $a, $b = $report.baseline.run, $report.owner.run
    $equal = $true
    foreach ($field in 'fixture_sha256','client_dip','video_viewport_dip','video_picture_dip','reduced_motion','generated_comments') {
        if (($a.$field | ConvertTo-Json -Compress) -ne ($b.$field | ConvertTo-Json -Compress)) { $equal = $false }
    }
    if ($a.warm.FramebufferWidth -ne $b.warm.FramebufferWidth -or $a.warm.FramebufferHeight -ne $b.warm.FramebufferHeight) { $equal = $false }
    $report.geometry_and_fixture_match = $equal
    $report | ConvertTo-Json -Depth 12
    if (-not $equal) { throw 'unknown: generated asset or actual geometry did not match' }
} finally {
    $env:MYGO_MF_OWNED_1080P = $previousMode
    Remove-Item -LiteralPath $temp -Recurse -Force -ErrorAction SilentlyContinue
}
