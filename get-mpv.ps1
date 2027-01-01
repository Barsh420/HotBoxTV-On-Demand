# Downloads the HotBoxTV player (mpv, the engine Stremio's desktop app uses) for bundling with the app:
#   powershell -File get-mpv.ps1 -Dest <folder>
# mpv's official Windows build (shinchiro) and 7-Zip's 7zr.exe to unpack it, both from their GitHub releases and
# checked against the SHA-256 digests GitHub publishes. Used by build-installer.ps1 and build-electron.ps1.
param([Parameter(Mandatory = $true)][string]$Dest)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
$bt = Join-Path $root '_build-tools\mpv-dl'
New-Item -ItemType Directory -Path $bt -Force | Out-Null
$hdr = @{ 'User-Agent' = 'HotBoxTV-build'; 'Accept' = 'application/vnd.github+json' }
function Get-Release($repo) { Invoke-RestMethod "https://api.github.com/repos/$repo/releases/latest" -Headers $hdr }
function Get-Verified($asset, $out) {
  $want = ([string]$asset.digest -replace '^sha256:', '').ToLower()
  if ($want.Length -ne 64) { throw "No checksum is published for $($asset.name), so it wasn't used." }
  if ((Test-Path $out) -and (Get-FileHash $out -Algorithm SHA256).Hash.ToLower() -eq $want) { return }
  Write-Host "Downloading $($asset.name) ($([math]::Round($asset.size / 1MB, 1)) MB)..."
  Invoke-WebRequest $asset.browser_download_url -OutFile "$out.part" -UseBasicParsing -Headers @{ 'User-Agent' = 'HotBoxTV-build' }
  if ((Get-FileHash "$out.part" -Algorithm SHA256).Hash.ToLower() -ne $want) { Remove-Item "$out.part" -Force; throw "$($asset.name) failed its security check. Nothing was used." }
  Move-Item "$out.part" $out -Force
}
$sz = Join-Path $bt '7zr.exe'
$a7 = (Get-Release 'ip7z/7zip').assets | Where-Object { $_.name -eq '7zr.exe' } | Select-Object -First 1
if (-not $a7) { throw "7-Zip's 7zr.exe wasn't found in its latest release." }
Get-Verified $a7 $sz
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'aarch64' } else { 'x86_64' }
$rel = Get-Release 'shinchiro/mpv-winbuild-cmake'
$am = $rel.assets | Where-Object { $_.name -match "^mpv-$arch-\d{8}-git-[0-9a-f]+\.7z$" } | Select-Object -First 1
if (-not $am) { throw "No Windows ($arch) build of mpv was found in its latest release." }
$arc = Join-Path $bt $am.name
Get-Verified $am $arc
$tmp = Join-Path $bt 'unpacked'
if (Test-Path $tmp) { Remove-Item $tmp -Recurse -Force }
& $sz x -y "-o$tmp" $arc | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'Unpacking mpv failed.' }
$exe = Get-ChildItem $tmp -Recurse -Filter 'mpv.exe' | Select-Object -First 1
if (-not $exe) { throw 'mpv.exe was not in the download.' }
if (Test-Path $Dest) { Remove-Item $Dest -Recurse -Force }
New-Item -ItemType Directory -Path (Split-Path -Parent $Dest) -Force | Out-Null
Move-Item $exe.Directory.FullName $Dest
if (Test-Path $tmp) { Remove-Item $tmp -Recurse -Force -ErrorAction SilentlyContinue }
Write-Host "HotBoxTV player: mpv $($rel.tag_name) -> $Dest"
