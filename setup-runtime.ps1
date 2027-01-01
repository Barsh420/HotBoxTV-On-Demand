# Downloads a portable Node.js into .\runtime (one time) so nothing has to be installed.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
$rt = Join-Path $root 'runtime'
if (Test-Path (Join-Path $rt 'node.exe')) { exit 0 }
$ver = 'v22.12.0'
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'x64' }
$name = "node-$ver-win-$arch"
$base = "https://nodejs.org/dist/$ver"
$tmp = Join-Path $env:TEMP "hotboxtv-node-$([guid]::NewGuid().ToString('N'))"
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
  Write-Host 'First run: downloading the Node.js runtime (about 30 MB)...'
  $zip = Join-Path $tmp "$name.zip"
  Invoke-WebRequest "$base/$name.zip" -OutFile $zip -UseBasicParsing
  $sums = (Invoke-WebRequest "$base/SHASUMS256.txt" -UseBasicParsing).Content -split "`n"
  $line = $sums | Where-Object { $_ -match [regex]::Escape("$name.zip") } | Select-Object -First 1
  if (-not $line) { throw 'Could not find the checksum for the download.' }
  $want = ($line.Trim() -split '\s+')[0].ToLower()
  $got = (Get-FileHash $zip -Algorithm SHA256).Hash.ToLower()
  if ($got -ne $want) { throw 'Download failed its security check (SHA-256 mismatch). Nothing was installed.' }
  Expand-Archive $zip -DestinationPath $tmp -Force
  New-Item -ItemType Directory -Path $rt -Force | Out-Null
  Copy-Item (Join-Path $tmp "$name\node.exe") (Join-Path $rt 'node.exe') -Force
  Write-Host 'Runtime ready.'
} catch {
  Write-Host ''
  Write-Host ('Could not set up the runtime: ' + $_.Exception.Message) -ForegroundColor Red
  Write-Host 'Check your internet connection and run this again.'
  exit 1
} finally {
  Remove-Item $tmp -Recurse -Force -ErrorAction SilentlyContinue
}
