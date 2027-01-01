# Builds dist\HotBoxTV-OnDemand-Setup.exe (a standard Windows installer) with Inno Setup.
# -Electron: package the Electron app from dist\electron\HotBoxTV (build-electron.ps1 calls it this way).
param([switch]$Electron)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location $root

if ($Electron) {
  if (-not (Test-Path (Join-Path $root 'dist\electron\HotBoxTV\HotBoxTV.exe'))) { throw 'dist\electron\HotBoxTV\HotBoxTV.exe not found - run build_electron.bat.' }
} elseif (-not (Test-Path (Join-Path $root 'dist\HotBoxTV.exe'))) {
  Write-Host 'dist\HotBoxTV.exe not found - building it first...'
  & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $root 'build-exe.ps1')
  if ($LASTEXITCODE -ne 0 -or -not (Test-Path (Join-Path $root 'dist\HotBoxTV.exe'))) { throw 'Could not build HotBoxTV.exe.' }
}

function Find-Iscc {
  $c = @("${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe", "$env:ProgramFiles\Inno Setup 6\ISCC.exe", "$env:LOCALAPPDATA\Programs\Inno Setup 6\ISCC.exe")
  foreach ($p in $c) { if ($p -and (Test-Path $p)) { return $p } }
  $g = Get-Command ISCC.exe -ErrorAction SilentlyContinue
  if ($g) { return $g.Source }
  return $null
}

$iscc = Find-Iscc
if (-not $iscc -and (Get-Command winget -ErrorAction SilentlyContinue)) {
  Write-Host 'Inno Setup (the free installer builder) was not found - installing it with winget...'
  winget install -e --id JRSoftware.InnoSetup --silent --accept-package-agreements --accept-source-agreements
  $iscc = Find-Iscc
}
if (-not $iscc) { throw 'Inno Setup was not found. Install it from https://jrsoftware.org/isdl.php (free), then run this again.' }

Write-Host "Using $iscc"
# Bundle the HotBoxTV player (mpv) so it works on first use. Best effort: without it the app offers the download.
$mpvDest = if ($Electron) { Join-Path $root 'dist\electron\HotBoxTV\mpv' } else { Join-Path $root 'dist\mpv' }
if (-not (Test-Path (Join-Path $mpvDest 'mpv.exe'))) {
  & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $root 'get-mpv.ps1') -Dest $mpvDest
  if ($LASTEXITCODE -ne 0) { Write-Host 'Could not bundle the HotBoxTV player; the app will offer to download it on first use.' -ForegroundColor Yellow }
}
if ($Electron) { & $iscc '/DElectron' (Join-Path $root 'installer\HotBoxTV.iss') } else { & $iscc (Join-Path $root 'installer\HotBoxTV.iss') }
if ($LASTEXITCODE -ne 0) { throw 'The installer build failed. See the messages above.' }
Write-Host ''
Write-Host 'Done: dist\HotBoxTV-OnDemand-Setup.exe' -ForegroundColor Green
