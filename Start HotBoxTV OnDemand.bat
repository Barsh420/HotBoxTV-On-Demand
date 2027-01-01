@echo off
title HotBoxTV On Demand
cd /d "%~dp0"
set "NODE=%~dp0runtime\node.exe"
if not exist "%NODE%" (
  powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0setup-runtime.ps1"
  if errorlevel 1 (
    where node >nul 2>nul
    if errorlevel 1 ( pause & exit /b 1 )
    set "NODE=node"
  )
)
rem Start the server in its own window (close that window to stop the app)
netstat -ano | findstr ":7878 " | findstr LISTENING >nul
if errorlevel 1 start "HotBoxTV On Demand server" /min cmd /c ""%NODE%" server.js"
timeout /t 2 /nobreak >nul
rem Open as a standalone app window (Edge, else Chrome, else default browser)
start "" msedge --app=http://localhost:7878 2>nul || start "" chrome --app=http://localhost:7878 2>nul || start http://localhost:7878
