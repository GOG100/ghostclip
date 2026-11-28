@echo off
setlocal
cd /d "%~dp0"
where go >nul 2>&1 || (
  echo [!] Go not found. Install it from https://go.dev/dl/ and reopen this window.
  pause & exit /b 1
)
echo [*] Building GhostClip.exe ...
go build -trimpath -ldflags "-H windowsgui -s -w" -o GhostClip.exe .
if errorlevel 1 ( echo [x] Build failed. & pause & exit /b 1 )
echo [+] GhostClip.exe built.