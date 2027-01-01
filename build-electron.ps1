# Builds the HotBoxTV desktop app on Electron (its own copy of Chromium, so Windows shows "HotBoxTV On Demand"
# in the volume mixer, not "Microsoft Edge WebView2"), then the installer dist\HotBoxTV-OnDemand-Setup.exe.
# Needs internet the first time: Go, Electron and rcedit are downloaded into .\_build-tools.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location $root
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'x64' }
$bt = Join-Path $root '_build-tools'
New-Item -ItemType Directory -Path $bt -Force | Out-Null

# 1. The server: the Go HotBoxTV.exe, which the app runs hidden in the background.
Write-Host '== 1/4  Building the HotBoxTV server ==' -ForegroundColor Cyan
& powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $root 'build-exe.ps1')
if ($LASTEXITCODE -ne 0 -or -not (Test-Path (Join-Path $root 'dist\HotBoxTV.exe'))) { throw 'Could not build the server (HotBoxTV.exe).' }

# 2. Electron (straight from Electron's GitHub releases, checked against its SHA-256 list) and rcedit
#    (from the npm registry, checked against its integrity hash). No Node.js or npm needed.
Write-Host '== 2/4  Getting Electron ==' -ForegroundColor Cyan
$ever = if ($env:HB_ELECTRON_VERSION) { $env:HB_ELECTRON_VERSION } else { (Invoke-RestMethod 'https://registry.npmjs.org/electron/latest').version }
if (-not $ever) { throw 'Could not find the latest Electron version (internet needed).' }
$ecache = Join-Path $bt 'electron'
New-Item -ItemType Directory -Path $ecache -Force | Out-Null
$ezipName = "electron-v$ever-win32-$arch.zip"
$ezip = Join-Path $ecache $ezipName
$rel = "https://github.com/electron/electron/releases/download/v$ever"
$sumFile = Join-Path $ecache "SHASUMS256-v$ever.txt"
if (-not (Test-Path $sumFile)) { Invoke-WebRequest "$rel/SHASUMS256.txt" -OutFile $sumFile -UseBasicParsing }
$line = Get-Content $sumFile | Where-Object { $_ -match ('[\s\*]' + [regex]::Escape($ezipName) + '\s*$') } | Select-Object -First 1
if (-not $line) { throw "Could not find the checksum for $ezipName." }
$want = ($line.Trim() -split '\s+')[0].ToLower()
if (-not (Test-Path $ezip) -or (Get-FileHash $ezip -Algorithm SHA256).Hash.ToLower() -ne $want) {
  Write-Host "Downloading Electron $ever (about 110 MB, one time)..."
  Invoke-WebRequest "$rel/$ezipName" -OutFile "$ezip.part" -UseBasicParsing
  Move-Item "$ezip.part" $ezip -Force
  if ((Get-FileHash $ezip -Algorithm SHA256).Hash.ToLower() -ne $want) { Remove-Item $ezip -Force; throw 'The Electron download failed its security check. Nothing was used.' }
}
Write-Host "Electron $ever"

$rdir = Join-Path $bt 'rcedit'
function Find-Rcedit { Get-ChildItem $rdir -Recurse -Filter 'rcedit*.exe' -ErrorAction SilentlyContinue | Sort-Object { $_.Name -ne 'rcedit-x64.exe' } | Select-Object -First 1 }
$rcedit = Find-Rcedit
if (-not $rcedit) {
  Write-Host 'Downloading rcedit (sets the HotBoxTV name and icon on the exe)...'
  $meta = Invoke-RestMethod 'https://registry.npmjs.org/rcedit/latest'
  $tgz = Join-Path $bt 'rcedit.tgz'
  Invoke-WebRequest $meta.dist.tarball -OutFile $tgz -UseBasicParsing
  $sha = [Security.Cryptography.SHA512]::Create().ComputeHash([IO.File]::ReadAllBytes($tgz))
  if ($meta.dist.integrity -ne ('sha512-' + [Convert]::ToBase64String($sha))) { Remove-Item $tgz -Force; throw 'The rcedit download failed its security check.' }
  New-Item -ItemType Directory -Path $rdir -Force | Out-Null
  & tar -xzf $tgz -C $rdir
  Remove-Item $tgz -Force
  $rcedit = Find-Rcedit
  if (-not $rcedit) { throw 'rcedit could not be unpacked.' }
}

# 3. Put the app together: dist\electron\HotBoxTV
Write-Host '== 3/4  Assembling the app ==' -ForegroundColor Cyan
$out = Join-Path $root 'dist\electron\HotBoxTV'
if (Test-Path $out) {
  try { Remove-Item $out -Recurse -Force } catch { throw 'Could not replace dist\electron\HotBoxTV - quit HotBoxTV (tray icon -> Quit) and run this again.' }
}
New-Item -ItemType Directory -Path $out -Force | Out-Null
Add-Type -AssemblyName System.IO.Compression.FileSystem
[IO.Compression.ZipFile]::ExtractToDirectory($ezip, $out)
Rename-Item (Join-Path $out 'electron.exe') 'HotBoxTV.exe'
Remove-Item (Join-Path $out 'resources\default_app.asar') -Force -ErrorAction SilentlyContinue
$res = Join-Path $out 'resources'
$appDir = Join-Path $res 'app'
New-Item -ItemType Directory -Path $appDir -Force | Out-Null
Copy-Item (Join-Path $root 'electron\main.js') $appDir
Copy-Item (Join-Path $root 'electron\package.json') $appDir
Copy-Item (Join-Path $root 'dist\HotBoxTV.exe') (Join-Path $res 'HotBoxTV-Server.exe')
$ico = Join-Path $root 'electron\build\icon.ico'
Copy-Item $ico (Join-Path $res 'icon.ico')
$ver = (Get-Content (Join-Path $root 'electron\package.json') -Raw | ConvertFrom-Json).version
$appExe = Join-Path $out 'HotBoxTV.exe'
# The name Windows shows in the volume mixer and Task Manager comes from FileDescription.
& $rcedit.FullName $appExe --set-icon $ico `
  --set-version-string FileDescription 'HotBoxTV On Demand' `
  --set-version-string ProductName 'HotBoxTV On Demand' `
  --set-version-string CompanyName 'HotBoxTV' `
  --set-version-string LegalCopyright 'HotBoxTV' `
  --set-version-string InternalName 'HotBoxTV' `
  --set-version-string OriginalFilename 'HotBoxTV.exe' `
  --set-file-version $ver --set-product-version $ver
if ($LASTEXITCODE -ne 0) { throw 'rcedit could not set the HotBoxTV name and icon.' }
if (-not (Test-Path $appExe)) { throw 'dist\electron\HotBoxTV\HotBoxTV.exe was not created.' }
# The HotBoxTV player (mpv) next to the app, so Dolby/DTS/HEVC/MKV play on first use
& powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $root 'get-mpv.ps1') -Dest (Join-Path $out 'mpv')
if ($LASTEXITCODE -ne 0) { Write-Host 'Could not bundle the HotBoxTV player; the app will offer to download it on first use.' -ForegroundColor Yellow }
Write-Host 'App ready: dist\electron\HotBoxTV\HotBoxTV.exe'

# 4. Installer (Inno Setup)
Write-Host '== 4/4  Building the installer ==' -ForegroundColor Cyan
& powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $root 'build-installer.ps1') -Electron
if ($LASTEXITCODE -ne 0) {
  Write-Host 'The installer was not built, but the app is ready to run from dist\electron\HotBoxTV\HotBoxTV.exe' -ForegroundColor Yellow
  exit 1
}
Write-Host ''
Write-Host 'Done:' -ForegroundColor Green
Write-Host '  App (run without installing): dist\electron\HotBoxTV\HotBoxTV.exe'
Write-Host '  Installer:                    dist\HotBoxTV-OnDemand-Setup.exe'
