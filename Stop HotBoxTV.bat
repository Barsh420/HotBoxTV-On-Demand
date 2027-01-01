@echo off
title Stop HotBoxTV On Demand
taskkill /IM HotBoxTV.exe /F >nul 2>&1
if errorlevel 1 (echo HotBoxTV was not running.) else (echo HotBoxTV has been stopped.)
timeout /t 2 /nobreak >nul
