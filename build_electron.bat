@echo off
title Build HotBoxTV desktop app (Electron)
cd /d "%~dp0"
echo Building the HotBoxTV desktop app on its own web engine (Electron) and its installer.
echo Internet is required. The first build takes several minutes (about 250 MB of tools).
echo.
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0build-electron.ps1"
if errorlevel 1 (
  echo.
  echo Build failed or incomplete. Check the messages above, then run this again.
  pause
  exit /b 1
)
echo.
explorer "%~dp0dist"
pause
