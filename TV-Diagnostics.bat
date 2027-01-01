@echo off
setlocal EnableExtensions
title HotBoxTV - check the app on your LG TV
cd /d "%~dp0"

rem  Collects information from the LG TV about the HotBoxTV app (TV model, webOS version, whether the server runs,
rem  its log) and saves it to tv-diagnostics.txt. Uses the address and key saved by Transfer-to-LG-TV.bat.
rem  It only reads information; the one thing it starts is a short test run of the HotBoxTV server (stopped after a few seconds).

where ssh >nul 2>&1 || (echo  This PC doesn't have the Windows SSH client. & pause & exit /b)
set "TVIP="
if exist "%~dp0tv-address.txt" set /p TVIP=<"%~dp0tv-address.txt"
if not defined TVIP (echo  Run Transfer-to-LG-TV.bat first, so the TV's address and key are known. & pause & exit /b)
set "KDIR=%~dp0tv-key\%TVIP%"
set "KEY=%KDIR%\webos_key"
if not exist "%KEY%" (echo  Run Transfer-to-LG-TV.bat first, so the TV's key is known. & pause & exit /b)
set "SSH=ssh -i "%KEY%" -p 9922 -o StrictHostKeyChecking=no -o "UserKnownHostsFile=%KDIR%\known_hosts" -o HostKeyAlgorithms=+ssh-rsa -o PubkeyAcceptedKeyTypes=+ssh-rsa -o ConnectTimeout=10 -o BatchMode=yes prisoner@%TVIP%"
set "OUT=%~dp0tv-diagnostics.txt"

echo(
echo  Checking HotBoxTV on the TV at %TVIP% (about 15 seconds)...
echo  Tip: open HotBoxTV on the TV first, so its state is captured.
set "RS=%TEMP%\hotbox-webos-diag.sh"
powershell -NoProfile -ExecutionPolicy Bypass -Command "$l=[IO.File]::ReadAllLines('%~f0'); $i=[Array]::IndexOf($l,'::TV-SCRIPT::'); [IO.File]::WriteAllText('%RS%', (($l[($i+1)..($l.Length-1)]) -join [char]10) + [char]10)"
%SSH% "sh -s" < "%RS%" > "%OUT%" 2>&1
if errorlevel 1 echo  The TV connection reported a problem - details are in the file.
del /q "%RS%" >nul 2>&1
echo(
echo  Saved to: %OUT%
echo  Opening it now. Copy everything in it and paste it into the chat.
start "" notepad "%OUT%"
echo(
pause
exit /b

rem ===== Everything below runs on the TV (sent over SSH). Do not edit the marker line. =====
::TV-SCRIPT::
S=/media/developer/apps/usr/palm/services/com.hotboxtv.ondemand.server
OLD=/media/developer/apps/usr/palm/services/com.hotboxtv.ondemand.service
A=/media/developer/apps/usr/palm/applications/com.hotboxtv.ondemand
get() { (wget -qO- -T 3 "$1" 2>&1 || curl -s -m 3 "$1" 2>&1) | head -c 600; echo; }
echo "===== HotBoxTV diagnostics $(date) ====="
echo "--- TV"
luna-send-pub -n 1 'luna://com.webos.service.tv.systemproperty/getSystemInfo' '{"keys":["modelName","firmwareVersion","sdkVersion","boardType"]}' 2>&1 | head -c 600; echo
cat /var/run/nyx/os_info.json 2>/dev/null | head -c 800; echo
uname -a 2>&1
echo "--- installed files"
ls -la "$S" 2>&1
echo "build of installed app: $(cat "$S/build-id.txt" 2>/dev/null)"
[ -d "$OLD" ] && { echo "(older service folder still present:)"; ls -la "$OLD" 2>&1; }
echo "--- background services running"
(ps -ef 2>/dev/null || ps 2>/dev/null) | grep -i "com.hotboxtv" | grep -v grep
ls -la "$A" 2>&1
echo "--- server running?"
(ps -ef 2>/dev/null || ps 2>/dev/null) | grep -i hotbox | grep -v grep
echo "--- server answers on 7878?"
get http://127.0.0.1:7878/api/info
echo "--- data and server log"
for d in /media/developer/apps/usr/palm/services/com.hotboxtv.ondemand.data /media/developer/hotboxtv-data "$S/data" /media/developer/temp/hotboxtv-data /tmp/hotboxtv-data; do
  if [ -d "$d" ]; then echo "[$d]"; ls -la "$d" 2>&1; echo "[server.log]"; tail -n 30 "$d/server.log" 2>&1; fi
done
echo "--- test run of the server (port 7891, a few seconds)"
mkdir -p /tmp/hbdiag
for b in hotbox-arm hotbox-arm64; do
  echo "[$b]"
  if [ ! -f "$S/$b" ]; then echo "missing"; continue; fi
  DATA_DIR=/tmp/hbdiag PORT=7891 LISTEN_ADDR=127.0.0.1 HOME=/tmp/hbdiag "$S/$b" </dev/null >/tmp/hbdiag/out.txt 2>&1 &
  P=$!
  sleep 3
  get http://127.0.0.1:7891/api/info
  kill $P 2>/dev/null
  sleep 1
  echo "[its output]"; head -c 800 /tmp/hbdiag/out.txt; echo
done
rm -rf /tmp/hbdiag
echo "--- system log mentions"
for f in /var/log/messages /var/log/legacy-log; do [ -r "$f" ] && grep -i -E "hotbox|com.hotboxtv" "$f" 2>/dev/null | tail -n 25; done
echo "===== end ====="
