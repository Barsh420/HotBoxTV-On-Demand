@echo off
cd /d "%~dp0"
powershell -NoProfile -Command "$s=(New-Object -ComObject WScript.Shell).CreateShortcut([Environment]::GetFolderPath('Desktop')+'\HotBoxTV OnDemand.lnk');$s.TargetPath='%~dp0Start HotBoxTV OnDemand.bat';$s.WorkingDirectory='%~dp0';$s.IconLocation='%~dp0public\favicon.ico';$s.WindowStyle=7;$s.Save()"
echo Desktop shortcut created.
pause
