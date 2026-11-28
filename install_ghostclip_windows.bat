@echo off
setlocal EnableExtensions
title GhostClip - Windows setup
set "HERE=%~dp0"
set "EXE=%HERE%GhostClip.exe"
set "CONFIG=%HERE%config.json"
set "EXAMPLE=%HERE%config.example.json"

echo ============================================================
echo  GhostClip - Windows setup
echo ============================================================
echo.

if not exist "%EXE%" (
    echo [x] GhostClip.exe was not found next to this installer.
    echo     Run build.bat first, then run this again.
    goto :fail
)
if not exist "%CONFIG%" (
    if exist "%EXAMPLE%" (
        copy /Y "%EXAMPLE%" "%CONFIG%" >nul
        echo [+] Created config.json from config.example.json.
    ) else (
        echo [x] config.json was not found next to this installer.
        goto :fail
    )
)

if not "%GHOSTCLIP_API_KEY%"=="" goto :config_ok

set "NEEDS_KEY=0"
findstr /C:"\"api_key\": \"\"" "%CONFIG%" >nul 2>&1 && set "NEEDS_KEY=1"
findstr /C:"YOUR_GEMINI_API_KEY" "%CONFIG%" >nul 2>&1 && set "NEEDS_KEY=1"
if "%NEEDS_KEY%"=="0" goto :config_ok

echo [!] No API key configured in config.json or GHOSTCLIP_API_KEY.
echo     Opening GhostClip's API key dialog...
"%EXE%" --set-key

set "STILL_EMPTY=0"
findstr /C:"\"api_key\": \"\"" "%CONFIG%" >nul 2>&1 && set "STILL_EMPTY=1"
findstr /C:"YOUR_GEMINI_API_KEY" "%CONFIG%" >nul 2>&1 && set "STILL_EMPTY=1"
if "%STILL_EMPTY%"=="1" (
    echo [x] API key was not saved. Re-run this installer or set GHOSTCLIP_API_KEY.
    goto :fail
)
:config_ok
echo [+] config.json looks ready.
echo.

choice /c YN /n /m "Start GhostClip automatically when you sign in? [Y/N] "
if errorlevel 2 goto :launch
reg add "HKCU\Software\Microsoft\Windows\CurrentVersion\Run" /v GhostClip /t REG_SZ /d "\"%EXE%\"" /f >nul
if errorlevel 1 (echo [!] Could not write the startup entry.) else (echo [+] Will start at sign-in.)

:launch
echo.
echo [*] Starting GhostClip...
start "" "%EXE%"
timeout /t 2 /nobreak >nul

echo.
echo ============================================================
echo  GhostClip is running in the background (no window).
echo.
echo    Select text in any app, then press:
echo      Ctrl+Alt+A   answer / solve
echo      Ctrl+Alt+T   translate Hebrew ^<-^> English
echo      Ctrl+Alt+B   shell command / code
echo      Shift+Alt+P  show / hide the answer popup
echo      Ctrl+Alt+K   update API key
echo.
echo    The answer is also copied to the clipboard (Ctrl+V).
echo    Log:   %HERE%ghostclip.log
echo    Stop:  GhostClip.exe --stop
echo ============================================================
echo.
pause
exit /b 0

:fail
echo.
pause
exit /b 1
