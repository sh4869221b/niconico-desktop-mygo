param(
    [Parameter(Mandatory=$true)][ValidatePattern('^[0-9a-f]{40}$')][string]$ExpectedCommit,
    [Parameter(Mandatory=$true)][string]$OutDir
)
$ErrorActionPreference = 'Stop'
$repo = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../..'))
$out = [IO.Path]::GetFullPath($OutDir)
$separator = [IO.Path]::DirectorySeparatorChar
if ($out.Equals($repo, [StringComparison]::OrdinalIgnoreCase) -or $out.StartsWith($repo.TrimEnd($separator) + $separator, [StringComparison]::OrdinalIgnoreCase)) {
    throw 'Output must be outside the source worktree.'
}
if (Test-Path -LiteralPath $out) { throw 'Output must be a new, unused directory.' }
$old = @{}
foreach ($name in @('GOTOOLCHAIN','GOWORK','CGO_ENABLED','GOOS','GOARCH','GOCACHE','GOPATH')) {
    $old[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}
Push-Location $repo
try {
    $head = (& git rev-parse HEAD).Trim()
    if ($LASTEXITCODE -ne 0 -or $head -cne $ExpectedCommit) { throw 'Exact source commit mismatch.' }
    & git merge-base --is-ancestor 992d9b6baeba9bc6eb2e04b7d8fe576c9a3365ab HEAD
    if ($LASTEXITCODE -ne 0) { throw 'Wrong formal base.' }
    $dirty = & git status --porcelain
    if ($LASTEXITCODE -ne 0 -or $dirty) { throw 'Use a clean dedicated worktree.' }
    $env:GOTOOLCHAIN = 'local'
    $env:GOWORK = 'off'
    $version = & go version
    if ($LASTEXITCODE -ne 0 -or $version -notmatch '\bgo1\.27\.4\s') { throw 'Existing Go 1.27.4 required; this script does not install an SDK.' }
    $env:CGO_ENABLED = '0'; $env:GOOS = 'windows'; $env:GOARCH = 'amd64'
    $scratch = Join-Path ([IO.Path]::GetDirectoryName($out)) ('mygo-build-cache-' + [guid]::NewGuid().ToString('N'))
    $env:GOCACHE = Join-Path $scratch 'cache'; $env:GOPATH = Join-Path $scratch 'gopath'
    New-Item -ItemType Directory -Path $out | Out-Null
    & go build -mod=readonly -trimpath -buildvcs=false -ldflags '-H=windowsgui -s -w -X main.version=v0.4.3-private-mygo0111-native-qpc' -o (Join-Path $out 'MyGoComparison.exe') .
    if ($LASTEXITCODE -ne 0) { throw 'Build failed; no executable was launched.' }
    foreach ($name in @('compare.py','analyze.py','acquisition.py','activity_checks.py','natural_checks.py','bridge_tools.py','preflight.py','preflight_guard.py')) {
        Copy-Item -LiteralPath (Join-Path (Join-Path $PSScriptRoot 'runtime') $name) -Destination $out
    }
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'README.md') -Destination (Join-Path $out 'README.md')
    Copy-Item -LiteralPath (Join-Path $repo 'third_party') -Destination $out -Recurse
    $utf8 = New-Object System.Text.UTF8Encoding($false)
    $metadata = @{source_commit=$head; formal_base='992d9b6baeba9bc6eb2e04b7d8fe576c9a3365ab'; go='1.27.4'; windows_executed=$false; source_only_build=$true}
    [IO.File]::WriteAllText((Join-Path $out 'BUILD-SOURCE.json'), ($metadata | ConvertTo-Json), $utf8)
    $prefix = $out.TrimEnd($separator) + $separator
    $lines = @(Get-ChildItem -LiteralPath $out -File -Recurse | Sort-Object FullName | ForEach-Object {
        $relative = $_.FullName.Substring($prefix.Length).Replace('\','/')
        (Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash.ToLowerInvariant() + '  ' + $relative
    })
    [IO.File]::WriteAllText((Join-Path $out 'SHA256SUMS'), (($lines -join "`n") + "`n"), $utf8)
    Write-Output ('Built only; did not launch: ' + $ExpectedCommit)
    Get-FileHash -LiteralPath (Join-Path $out 'MyGoComparison.exe') -Algorithm SHA256
    Write-Output ('Task-local build cache: ' + $scratch)
} finally {
    Pop-Location
    foreach ($name in $old.Keys) { [Environment]::SetEnvironmentVariable($name, $old[$name], 'Process') }
}
