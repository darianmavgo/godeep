# Hot reload of the Windows hosted (Gio) build: rebuild and restart
# godeep-hosted.exe whenever a .go/.s file changes. cmd/godev does it (no air).
#   powershell -ExecutionPolicy Bypass -File .\tools\hot-windows.ps1
Set-Location (Join-Path $PSScriptRoot "..")
go run ./cmd/godev hot-hosted
exit $LASTEXITCODE
