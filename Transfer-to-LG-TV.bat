@echo off
setlocal EnableExtensions
title HotBoxTV - install an app on your LG webOS TV
cd /d "%~dp0"

rem  Installs a webOS .ipk on an LG TV in Developer Mode, then opens it and resets the Developer Mode timer.
rem  Uses only tools built into Windows 10/11 (ssh, ssh-keygen, curl) - no LG SDK needed.
rem  Use: put this file next to the .ipk and double-click it, or drag an .ipk onto it.
rem  It remembers your TV's address (tv-address.txt) and key (tv-key folder) for next time.

echo(
echo  ===================================================
echo    HotBoxTV - send an app to your LG webOS TV
echo  ===================================================
echo(
echo  On the TV, open the "Developer Mode" app and check that:
echo    - Dev Mode Status is ON
echo    - Key Server is ON   (needed the first time, and after the TV's key changes)
echo  The TV and this PC must be on the same network.
echo(

where ssh >nul 2>&1 || goto :nossh
where ssh-keygen >nul 2>&1 || goto :nossh
where curl >nul 2>&1 || goto :nocurl

rem ---------- which .ipk ----------
set "IPK=%~1"
if not defined IPK for %%f in ("%~dp0*.ipk") do if not defined IPK set "IPK=%%~ff"
if not defined IPK for %%f in ("%~dp0dist\*.ipk") do if not defined IPK set "IPK=%%~ff"
if not defined IPK goto :noipk
if not exist "%IPK%" goto :noipk
for %%f in ("%IPK%") do set "IPKNAME=%%~nxf"
for /f "delims=_" %%a in ("%IPKNAME%") do set "APPID=%%a"
echo  App file:   %IPKNAME%

rem ---------- TV address ----------
set "IPFILE=%~dp0tv-address.txt"
set "TVIP="
if exist "%IPFILE%" set /p TVIP=<"%IPFILE%"
:askip
if defined TVIP echo  TV address: %TVIP%    ^(press Enter to keep it, or type a new one^)
if not defined TVIP echo  Find the TV's IP address in the Developer Mode app, or TV Settings - Network.
set "NEWIP="
set /p "NEWIP=  TV IP address: "
if defined NEWIP set "TVIP=%NEWIP: =%"
if not defined TVIP goto :askip
>"%IPFILE%" echo %TVIP%

set "KDIR=%~dp0tv-key\%TVIP%"
set "KEY=%KDIR%\webos_key"
set "LOG=%KDIR%\last-install-log.txt"
set "SSH=ssh -i "%KEY%" -p 9922 -o StrictHostKeyChecking=no -o "UserKnownHostsFile=%KDIR%\known_hosts" -o HostKeyAlgorithms=+ssh-rsa -o PubkeyAcceptedKeyTypes=+ssh-rsa -o ConnectTimeout=10 -o BatchMode=yes prisoner@%TVIP%"
if exist "%KEY%" goto :connect

rem ---------- first time: fetch and unlock the TV's developer key ----------
:getkey
if not exist "%KDIR%" mkdir "%KDIR%"
echo(
echo  Getting the developer key from the TV (Key Server must be ON)...
curl -fsS --connect-timeout 8 -o "%KEY%.download" "http://%TVIP%:9991/webos_rsa"
if errorlevel 1 goto :nokey
:askpass
echo(
echo  Type the PASSPHRASE shown in the TV's Developer Mode app (6 characters, capitals matter).
set "PASS="
set /p "PASS=  Passphrase: "
if not defined PASS goto :askpass
copy /y "%KEY%.download" "%KEY%" >nul
icacls "%KEY%" /inheritance:r /grant:r "%USERNAME%:F" >nul 2>&1
ssh-keygen -p -P "%PASS%" -N "" -f "%KEY%" >nul 2>&1
if errorlevel 1 (
  del /q "%KEY%" >nul 2>&1
  echo  That passphrase did not unlock the key. Check it on the TV and try again.
  goto :askpass
)
del /q "%KEY%.download" >nul 2>&1
echo  Key saved. You won't be asked again for this TV.

rem ---------- connect ----------
:connect
echo(
echo  Connecting to the TV at %TVIP% ...
%SSH% "echo ok" >nul 2>"%KDIR%\ssh-error.txt"
if errorlevel 1 goto :noconnect

rem ---------- copy the app over ----------
echo  Sending %IPKNAME% to the TV ...
%SSH% "mkdir -p /media/developer/temp && cat > '/media/developer/temp/%IPKNAME%'" < "%IPK%"
if errorlevel 1 goto :failcopy

rem ---------- install (the TV-side script is at the bottom of this file) ----------
echo  Installing ...
set "RS=%TEMP%\hotbox-webos-install.sh"
powershell -NoProfile -ExecutionPolicy Bypass -Command "$l=[IO.File]::ReadAllLines('%~f0'); $i=[Array]::IndexOf($l,'::TV-SCRIPT::'); [IO.File]::WriteAllText('%RS%', (($l[($i+1)..($l.Length-1)]) -join [char]10) + [char]10)"
if not exist "%RS%" goto :failscript
%SSH% "sh -s -- '/media/developer/temp/%IPKNAME%' '%APPID%'" < "%RS%" > "%LOG%" 2>&1
del /q "%RS%" >nul 2>&1
findstr /c:"HB_OK" "%LOG%" >nul
if errorlevel 1 goto :failinstall

echo(
echo  ===================================================
echo    Installed! HotBoxTV is opening on the TV.
echo  ===================================================

rem ---------- reset the Developer Mode timer (otherwise LG removes dev apps after ~50 hours) ----------
set "TOKEN="
for /f "tokens=1,* delims==" %%a in ('findstr /b /c:"HB_TOKEN=" "%LOG%"') do set "TOKEN=%%b"
if not defined TOKEN goto :noextend
curl -fsS --connect-timeout 10 -o "%KDIR%\extend-result.txt" "https://developer.lge.com/secure/ResetDevModeSession.dev?sessionToken=%TOKEN%" >nul 2>&1
findstr /i "success" "%KDIR%\extend-result.txt" >nul 2>&1
if errorlevel 1 goto :noextend
echo  Developer Mode timer reset. Run this file again any time to reinstall the app
echo  and reset the timer again.
goto :done

:noextend
echo  Could not reset the Developer Mode timer automatically.
echo  Open the Developer Mode app on the TV and press "Extend" now and then.
goto :done

rem ---------- problems ----------
:nossh
echo  This PC doesn't have the Windows SSH client.
echo  Install it: Settings - System - Optional features - Add a feature - "OpenSSH Client".
goto :done
:nocurl
echo  curl.exe was not found. It comes with Windows 10 (April 2018 update) and newer.
goto :done
:noipk
echo  No .ipk file found. Put it in this folder or in "dist", or drag the .ipk onto this .bat.
goto :done
:nokey
echo(
echo  Could not get the key from the TV at %TVIP%.
echo   - Is the IP address right?
echo   - In the Developer Mode app: Dev Mode Status ON and Key Server ON?
echo   - Are the TV and PC on the same network?
goto :done
:noconnect
echo(
echo  Could not log in to the TV:
type "%KDIR%\ssh-error.txt"
echo(
echo   - Check Dev Mode Status is ON (it switches itself off after ~50 hours if not extended).
echo   - If Developer Mode was reinstalled or reset, the TV has a new key.
set "ANS="
set /p "ANS=  Get a fresh key from the TV now? (Y/N): "
if /i "%ANS%"=="Y" (
  del /q "%KEY%" "%KDIR%\known_hosts" >nul 2>&1
  goto :getkey
)
goto :done
:failcopy
echo  Copying the app to the TV failed. Is there enough free space on the TV?
goto :done
:failscript
echo  Could not prepare the install step (PowerShell is needed).
goto :done
:failinstall
echo(
echo  The TV did not confirm the install. What it said:
type "%LOG%"
echo(
goto :done

:done
echo(
pause
exit /b

rem ===== Everything below runs on the TV (sent over SSH). Do not edit the marker line. =====
::TV-SCRIPT::
IPK="$1"
APPID="$2"
LS=$(command -v luna-send-pub 2>/dev/null || echo /usr/bin/luna-send-pub)
OUT=/media/developer/temp/hb_install.log
rm -f "$OUT"
# stop the HotBoxTV server of the previous version (it keeps running in the background), so the update takes effect
pkill -f 'com.hotboxtv.ondemand.service/hotbox-arm' 2>/dev/null
sleep 1
"$LS" -i 'luna://com.webos.appInstallService/dev/install' "{\"id\":\"com.ares.defaultName\",\"ipkUrl\":\"$IPK\",\"subscribe\":true}" </dev/null >"$OUT" 2>&1 &
PID=$!
RESULT=TIMEOUT
n=0
while [ "$n" -lt 180 ]; do
  if grep -q 'installed"' "$OUT" 2>/dev/null; then RESULT=OK; break; fi
  if grep -qiE 'fail|"returnValue": ?false' "$OUT" 2>/dev/null; then RESULT=FAIL; break; fi
  if ! kill -0 "$PID" 2>/dev/null; then
    sleep 1
    if grep -q 'installed"' "$OUT" 2>/dev/null; then RESULT=OK; else RESULT=FAIL; fi
    break
  fi
  sleep 1
  n=$((n+1))
done
kill "$PID" 2>/dev/null
cat "$OUT"
rm -f "$IPK" "$OUT"
echo "HB_TOKEN=$(cat /var/luna/preferences/devmode_enabled 2>/dev/null)"
if [ "$RESULT" = OK ]; then
  if [ -n "$APPID" ]; then "$LS" -n 1 'luna://com.webos.applicationManager/launch' "{\"id\":\"$APPID\"}" </dev/null >/dev/null 2>&1; fi
  echo HB_OK
else
  echo "HB_$RESULT"
fi
