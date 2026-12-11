# Builds the Linux binary for the VPS into server/dist/pcserver.
# Usage (on the PC, from the repository root):
#   pwsh server/scripts/build.ps1
#   pwsh server/scripts/build.ps1 -Version 1.2.0
# The binary is about 15 to 20 MB; the script fails if it is over 25 MB.
param(
    [string]$Version = ''
)

$ErrorActionPreference = 'Stop'
$serverDir = Split-Path -Parent $PSScriptRoot
$maxBytes = 25MB

if (-not $Version) {
    Push-Location $serverDir
    try {
        $Version = (git describe --tags --always --dirty 2>$null)
    } finally {
        Pop-Location
    }
    if (-not $Version) { $Version = 'dev' }
}

$dist = Join-Path $serverDir 'dist'
New-Item -ItemType Directory -Force -Path $dist | Out-Null
$out = Join-Path $dist 'pcserver'

Push-Location $serverDir
try {
    $env:GOOS = 'linux'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    go build -trimpath -ldflags "-s -w -X main.version=$Version" -o $out ./cmd/pcserver
    if ($LASTEXITCODE -ne 0) { throw "go build failed with exit code $LASTEXITCODE" }
} finally {
    Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue
    Pop-Location
}

$size = (Get-Item $out).Length
if ($size -gt $maxBytes) {
    throw "pcserver is $size bytes, over the 25 MB limit"
}
Write-Host ("Wrote {0} ({1:N1} MB), version {2}" -f $out, ($size / 1MB), $Version)
