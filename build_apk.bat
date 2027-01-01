@echo off
title Build HotBoxTV Android app (APK)
cd /d "%~dp0"
echo Building the HotBoxTV Android app (APK) on this PC.
echo Internet is required. The first build downloads the tools (about 1.5 GB) into the
echo "_build-tools" folder and takes 10-20 minutes. Later builds take a minute or two.
echo.
echo Tip: to install it straight onto your phone, turn on USB debugging on the phone
echo (Settings - About phone - tap Build number 7 times, then Developer options - USB debugging)
echo and plug it in before the build finishes.
echo.
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0build-apk.ps1"
if errorlevel 1 (
  echo.
  echo Build failed. Check the messages above, then run this again.
  pause
  exit /b 1
)
echo.
echo Your app is: %~dp0dist\HotBoxTV-OnDemand.apk
echo Copy it to your phone and open it to install (allow "Install unknown apps" when asked).
explorer "%~dp0dist"
pause
