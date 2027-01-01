@echo off
title Build HotBoxTV installer
cd /d "%~dp0"
echo Building the Windows installer (HotBoxTV-OnDemand-Setup.exe). Internet is needed the first time.
echo.
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0build-installer.ps1"
if errorlevel 1 (
  echo.
  echo Build failed. Check the messages above, then run this again.
  pause
  exit /b 1
)
echo.
echo Your installer is: %~dp0dist\HotBoxTV-OnDemand-Setup.exe
explorer "%~dp0dist"
pause
