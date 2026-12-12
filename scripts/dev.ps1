# Run the app in development mode (Windows).   .\scripts\dev.ps1
$ErrorActionPreference = "Stop"
Set-Location (Join-Path $PSScriptRoot "..")
if (-not (Get-Command go -ErrorAction SilentlyContinue)) { throw "Go is not installed: https://go.dev/dl/" }
if (-not (Test-Path go.sum)) { go mod tidy }
go tool mygo dev @args
