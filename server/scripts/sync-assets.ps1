# Copies the shared stylesheets from the PC web app into the VPS binary's assets.
# The VPS pages must look the same as the PC pages, so these two files are
# copies, not links. Run this after changing tokens.css or base.css on the PC:
#   pwsh server/scripts/sync-assets.ps1
$ErrorActionPreference = 'Stop'
$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$source = Join-Path $repoRoot 'src/ParentalControl.Service/wwwroot/css'
$target = Join-Path $repoRoot 'server/internal/web/assets/css'

foreach ($name in 'tokens.css', 'base.css') {
    $from = Join-Path $source $name
    if (-not (Test-Path -LiteralPath $from)) { throw "missing source file: $from" }
    Copy-Item -LiteralPath $from -Destination (Join-Path $target $name) -Force
    Write-Host "copied $name"
}
Write-Host 'Done. Run the Go tests in server/ to confirm: go test ./internal/web/'
