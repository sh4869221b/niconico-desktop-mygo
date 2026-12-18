$ErrorActionPreference = 'Stop'
$env:GOWORK = 'off'
$shared = 'github.com/sh4869221b/niconico-mygo-shared'
$expected = go list -mod=readonly -m -json $shared | ConvertFrom-Json
if ($LASTEXITCODE -or $expected.Replace -or !$expected.Sum) { throw 'Expected a pinned shared module with a checksum.' }

$tag = $env:RELEASE_TAG
if ($env:GITHUB_REF_TYPE -eq 'tag') { $tag = $env:GITHUB_REF_NAME }
if ($tag -and $tag -cnotmatch '\Av[0-9]+\.[0-9]+\.[0-9]+\z') { throw 'Expected vMAJOR.MINOR.PATCH.' }
if ($env:GITHUB_SHA -cnotmatch '\A[0-9a-f]{40}\z') { throw 'Expected a full commit SHA.' }
$version = if ($tag) { $tag } else { 'dev' }
$link = "-H=windowsgui -X=main.version=$version -buildid=MyGo-$env:GITHUB_SHA-$version"
$work = Join-Path $env:RUNNER_TEMP 'mygo-package'
$debugDir = Join-Path $work 'debug'
$distDir = Join-Path $work 'distribution'
New-Item -ItemType Directory -Force -Path $debugDir,$distDir | Out-Null
$debug = Join-Path $debugDir 'NiconicoDesktopMyGo-debug.exe'
$dist = Join-Path $distDir 'NiconicoDesktopMyGo.exe'

go build -mod=readonly -trimpath "-ldflags=$link" -o $debug .
if ($LASTEXITCODE) { throw 'Debug build failed.' }
go build -mod=readonly -trimpath "-ldflags=$link -s -w" -o $dist .
if ($LASTEXITCODE) { throw 'Distribution build failed.' }
go run -mod=readonly ./tools/releasecheck $dist $debug
if ($LASTEXITCODE) { throw 'The debug build does not match the distribution.' }

foreach ($binary in $dist, $debug) {
  $info = go version -m -json $binary | ConvertFrom-Json
  if ($LASTEXITCODE) { throw "Cannot inspect $binary." }
  foreach ($dep in $info.Deps) {
    if ($dep.Replace -or $dep.Path -ceq 'github.com/egoist/mygo') {
      throw "Unexpected module or replacement in $binary for $($dep.Path)."
    }
  }
  $dependency = @($info.Deps | Where-Object { $_.Path -ceq $shared })
  if ($dependency.Count -ne 1) { throw "Expected exactly one $shared dependency in $binary." }
  Write-Output "$(Split-Path $binary -Leaf) uses $shared $($dependency[0].Version) $($dependency[0].Sum)"
  if ($dependency[0].Version -cne $expected.Version -or $dependency[0].Sum -cne $expected.Sum) {
    throw "Expected $shared $($expected.Version) $($expected.Sum)."
  }
}

$distributionZip = 'NiconicoDesktopMyGo-win-x64.zip'
$debugZip = 'NiconicoDesktopMyGo-debug-win-x64.zip'
Compress-Archive -Path $dist,README.md,third_party -DestinationPath $distributionZip
$distHash = (Get-FileHash $dist -Algorithm SHA256).Hash.ToLowerInvariant()
$debugHash = (Get-FileHash $debug -Algorithm SHA256).Hash.ToLowerInvariant()
$archiveHash = (Get-FileHash $distributionZip -Algorithm SHA256).Hash.ToLowerInvariant()
"$archiveHash  $distributionZip" | Set-Content SHA256SUMS.txt -Encoding ascii
@(
  "commit  $env:GITHUB_SHA"
  "version  $version"
  "$archiveHash  $distributionZip"
  "$distHash  NiconicoDesktopMyGo.exe"
  "$debugHash  NiconicoDesktopMyGo-debug.exe"
) | Set-Content (Join-Path $debugDir 'BUILD-MATCH.txt') -Encoding ascii
Compress-Archive -Path "$debugDir/*" -DestinationPath $debugZip
$debugArchiveHash = (Get-FileHash $debugZip -Algorithm SHA256).Hash.ToLowerInvariant()
"$debugArchiveHash  $debugZip" | Set-Content DEBUG-SHA256SUMS.txt -Encoding ascii

if ($env:VERIFY_PACKAGE -eq 'true') {
  # Compare packages made with the same Windows archiver and file names.
  $baseline = Join-Path $debugDir 'NiconicoDesktopMyGo.exe'
  $baselineZip = Join-Path $work 'baseline.zip'
  Copy-Item $debug $baseline
  Compress-Archive -Path $baseline,README.md,third_party -DestinationPath $baselineZip
  foreach ($archive in @($baselineZip, $distributionZip)) {
    $expanded = Join-Path $work 'unpacked'
    $elapsed = Measure-Command { Expand-Archive -Path $archive -DestinationPath $expanded -Force }
    Write-Output "$(Split-Path $archive -Leaf) $((Get-Item $archive).Length) bytes, expand $([int]$elapsed.TotalMilliseconds) ms"
    if ($archive -eq $distributionZip) {
      $exe = Join-Path $expanded 'NiconicoDesktopMyGo.exe'
      if ((Get-FileHash $exe -Algorithm SHA256).Hash.ToLowerInvariant() -cne $distHash) { throw 'Extracted EXE does not match.' }
      & "$PSScriptRoot/smoke.ps1" $exe "Niconico Desktop MyGo $version"
    }
    Remove-Item $expanded -Recurse
  }
  Expand-Archive $debugZip -DestinationPath $expanded
  $unpackedDebug = Join-Path $expanded 'NiconicoDesktopMyGo-debug.exe'
  if ((Get-FileHash $unpackedDebug -Algorithm SHA256).Hash.ToLowerInvariant() -cne $debugHash -or
      (Get-Content (Join-Path $expanded 'BUILD-MATCH.txt') -Raw) -cne (Get-Content (Join-Path $debugDir 'BUILD-MATCH.txt') -Raw)) {
    throw 'The extracted debug package does not match the validated build pair.'
  }
  go run -mod=readonly ./tools/releasecheck $dist $unpackedDebug
  if ($LASTEXITCODE) { throw 'The packaged debug executable could not symbolicate the distribution.' }
  Write-Output 'Verified the packaged debug executable and build-match manifest.'
}
