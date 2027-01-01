# Builds dist\HotBoxTV.exe - a real native Windows program (compiled Go), no Node.js inside.
# The app window is the built-in WebView2 control hosted by HotBoxTV.exe itself (not an Edge window).
# Needs internet once. If the Go compiler isn't installed, a portable copy is downloaded to .\_build-tools.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location $root
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
# The tools folder starts with an underscore so Go ignores it (Go scans every normal folder in the project).
$old = Join-Path $root 'build-tools'
$bt = Join-Path $root '_build-tools'
if (Test-Path $old) {
  if (Test-Path $bt) { throw 'Please delete the old "build-tools" folder (the new one is "_build-tools"), then run this again.' }
  Rename-Item $old '_build-tools'
}

function Test-Go {
  if (-not (Get-Command go -ErrorAction SilentlyContinue)) { return $false }
  try { $v = (& go env GOVERSION) } catch { return $false }
  if ($v -match '^go1\.(\d+)') { return ([int]$Matches[1] -ge 21) }
  return $false
}

if (-not (Test-Go)) {
  $gdir = Join-Path $bt 'go'
  if (-not (Test-Path (Join-Path $gdir 'go\bin\go.exe'))) {
    Write-Host 'Go compiler not found - downloading it for the build (about 80 MB, one time)...'
    New-Item -ItemType Directory -Path $bt -Force | Out-Null
    $rel = Invoke-RestMethod 'https://go.dev/dl/?mode=json'
    $file = $null
    foreach ($r in $rel) {
      if ($r.stable) {
        $file = $r.files | Where-Object { $_.os -eq 'windows' -and $_.arch -eq $arch -and $_.kind -eq 'archive' } | Select-Object -First 1
        if ($file) { break }
      }
    }
    if (-not $file) { throw 'Could not find a Go download for this PC.' }
    $zip = Join-Path $bt $file.filename
    Invoke-WebRequest "https://go.dev/dl/$($file.filename)" -OutFile $zip -UseBasicParsing
    if ((Get-FileHash $zip -Algorithm SHA256).Hash.ToLower() -ne $file.sha256.ToLower()) { Remove-Item $zip -Force; throw 'The Go download failed its security check. Nothing was installed.' }
    Write-Host 'Unpacking Go (this can take a couple of minutes)...'
    Expand-Archive $zip -DestinationPath $gdir -Force
    Remove-Item $zip -Force
  }
  $env:GOROOT = Join-Path $gdir 'go'
  $env:PATH = (Join-Path $gdir 'go\bin') + ';' + $env:PATH
}

$env:GOPATH = Join-Path $bt 'gopath'
$env:GOCACHE = Join-Path $bt 'gocache'
$env:GOTOOLCHAIN = 'local'
$env:CGO_ENABLED = '0'
$env:GOOS = 'windows'
$env:GOARCH = $arch
$env:GOFLAGS = '-mod=mod'

Write-Host 'Fetching dependencies...'
go mod tidy
if ($LASTEXITCODE -ne 0) { throw 'Could not download the Go dependencies (internet needed).' }

# Embed the HotBox icon and the app manifest (sharp on high-DPI screens) into the exe.
# Best effort: if rsrc can't be fetched, the prebuilt rsrc_windows_amd64.syso in this folder is used (x64),
# and the build still works without either.
Get-ChildItem $root -Filter 'rsrc_windows_*.syso' -ErrorAction SilentlyContinue | Where-Object { $_.Name -ne "rsrc_windows_$arch.syso" } | Remove-Item -Force
$syso = Join-Path $root "rsrc_windows_$arch.syso"
$tmpSyso = Join-Path $bt "rsrc_windows_$arch.syso"
try {
  go install github.com/akavel/rsrc@v0.10.2
  if ($LASTEXITCODE -eq 0) {
    & (Join-Path $env:GOPATH 'bin\rsrc.exe') -manifest (Join-Path $root 'winres\HotBoxTV.manifest') -ico (Join-Path $root 'public\favicon.ico') -arch $arch -o $tmpSyso
    if ($LASTEXITCODE -eq 0 -and (Test-Path $tmpSyso) -and ((Get-Item $tmpSyso).Length -gt 0)) { Move-Item $tmpSyso $syso -Force }
  }
} catch { }
Remove-Item $tmpSyso -Force -ErrorAction SilentlyContinue
if ((Test-Path $syso) -and ((Get-Item $syso).Length -eq 0)) { Remove-Item $syso -Force }

New-Item -ItemType Directory -Path (Join-Path $root 'dist') -Force | Out-Null
$out = Join-Path $root 'dist\HotBoxTV.exe'
Remove-Item $out -Force -ErrorAction SilentlyContinue
Write-Host 'Compiling HotBoxTV.exe...'
go build -trimpath -ldflags '-s -w -H windowsgui' -o $out .
if (($LASTEXITCODE -ne 0) -and (Test-Path $syso)) {
  Write-Host 'Retrying without the icon...'
  $aside = Join-Path $bt 'icon-aside.syso'
  Move-Item $syso $aside -Force
  go build -trimpath -ldflags '-s -w -H windowsgui' -o $out .
  Move-Item $aside $syso -Force   # keep it for next time
}
if ($LASTEXITCODE -ne 0 -or -not (Test-Path $out)) { throw 'The build failed. See the messages above.' }
Write-Host ''
Write-Host 'Done: dist\HotBoxTV.exe' -ForegroundColor Green
