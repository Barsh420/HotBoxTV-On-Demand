@echo off
title Build HotBoxTV.exe
cd /d "%~dp0"
echo Building HotBoxTV.exe - a real native Windows program (no Node.js).
echo Internet is required for the build. The first build takes a few minutes.
echo.
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0build-exe.ps1"
if errorlevel 1 (
  echo.
  echo Build failed. Check the messages above, then run this again.
  pause
  exit /b 1
)
echo.
echo Your app is: %~dp0dist\HotBoxTV.exe
explorer "%~dp0dist"
pause
