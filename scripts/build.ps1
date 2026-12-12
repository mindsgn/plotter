# Build a release (Windows).   .\scripts\build.ps1 [-Platform windows/amd64]
param([string]$Platform = "")
$ErrorActionPreference = "Stop"
Set-Location (Join-Path $PSScriptRoot "..")
if (-not (Test-Path go.sum)) { go mod tidy }
go vet -composites=false ./...
if ($Platform) { go tool mygo build -platform $Platform } else { go tool mygo build }
Write-Host "Release files are in $(Get-Location)\out"
