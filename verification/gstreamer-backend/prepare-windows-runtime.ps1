param([Parameter(Mandatory = $true)][string] $Directory)

$ErrorActionPreference = 'Stop'
$directory = [System.IO.Path]::GetFullPath($Directory)
if (Test-Path -LiteralPath $directory) { throw 'Use a fresh temporary directory' }
$null = New-Item -ItemType Directory $directory
$wheels = Join-Path $directory 'wheels'
$unpacked = Join-Path $directory 'unpacked'
$runtime = Join-Path $directory 'gst'
python -m pip --isolated download --index-url https://pypi.org/simple --require-hashes --only-binary=:all: --no-deps --no-cache-dir --dest $wheels -r (Join-Path $PSScriptRoot 'windows-wheels.txt')
if ($LASTEXITCODE) { throw 'Cannot acquire pinned GStreamer wheels' }
$packages = @(Get-ChildItem -LiteralPath $wheels -File -Filter '*-win_amd64.whl')
if ($packages.Length -ne 6) { throw 'Expected six exact x64 runtime wheels' }
foreach ($package in $packages) {
    python -m zipfile -e $package.FullName $unpacked
    if ($LASTEXITCODE) { throw 'Could not unpack the verified runtime wheel' }
}
python (Join-Path $PSScriptRoot 'stage-runtime.py') $unpacked $runtime
if ($LASTEXITCODE) { throw 'GStreamer runtime layout or architecture mismatch' }

$archive = Join-Path $directory 'ffmpeg-8.0.1-essentials_build.zip'
Invoke-WebRequest -Uri 'https://github.com/GyanD/codexffmpeg/releases/download/8.0.1/ffmpeg-8.0.1-essentials_build.zip' -OutFile $archive
$ffmpegSHA = 'e2aaeaa0fdbc397d4794828086424d4aaa2102cef1fb6874f6ffd29c0b88b673'
if ((Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash.ToLowerInvariant() -ne $ffmpegSHA) { throw 'Fixture encoder checksum mismatch' }
$encoder = Join-Path $directory 'fixture-encoder'
Expand-Archive -LiteralPath $archive -DestinationPath $encoder
$matches = @(Get-ChildItem -LiteralPath $encoder -Recurse -File -Filter ffmpeg.exe)
if ($matches.Length -ne 1) { throw 'Expected one fixture encoder' }
$env:NICONICO_MYGO_GST_ROOT = $runtime
$env:NICONICO_MYGO_GST_TEST_FFMPEG = $matches[0].FullName
