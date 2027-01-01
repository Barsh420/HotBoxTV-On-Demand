# Builds dist\HotBoxTV-OnDemand.apk - the Android app (HotBoxTV running entirely on the phone) - on this Windows PC.
# Needs internet. The first run downloads the build tools into .\_build-tools (about 1.5 GB in total:
# Java 17, Google's Android SDK and Gradle) and takes 10-20 minutes; later builds take a minute or two.
# Run it through build_apk.bat.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
$android = Join-Path $root 'android'
$bt = Join-Path $root '_build-tools'
$sdk = Join-Path $bt 'android-sdk'
$jdkDir = Join-Path $bt 'jdk17'
New-Item -ItemType Directory -Path $bt -Force | Out-Null
if (-not (Test-Path (Join-Path $android 'gradlew.bat'))) { throw 'The "android" folder is missing next to this script.' }

# ---------- 1. the HotBoxTV server for phones (compiled from main.go) ----------
# The app already contains it (android\app\src\main\jniLibs). If Go is available it is rebuilt from main.go,
# so changes you make to main.go reach the phone app too.
Set-Location $root
$goExe = $null
$g = Get-Command go -ErrorAction SilentlyContinue
if ($g) { $goExe = $g.Source }
$localGo = Join-Path $bt 'go\go\bin\go.exe'
if (-not $goExe -and (Test-Path $localGo)) { $goExe = $localGo; $env:GOROOT = Join-Path $bt 'go\go' }
if ($goExe) {
  Write-Host 'Compiling the HotBoxTV server for phones from main.go...'
  $env:CGO_ENABLED = '0'; $env:GOTOOLCHAIN = 'local'; $env:GOARM = '7'
  $env:GOPATH = Join-Path $bt 'gopath'; $env:GOCACHE = Join-Path $bt 'gocache'
  $targets = @( @('android', 'arm64', 'arm64-v8a'), @('linux', 'arm', 'armeabi-v7a'), @('linux', 'amd64', 'x86_64') )
  $goOk = $true
  foreach ($t in $targets) {
    $env:GOOS = $t[0]; $env:GOARCH = $t[1]
    $outSo = Join-Path $android ('app\src\main\jniLibs\' + $t[2] + '\libhotbox.so')
    & $goExe build -trimpath '-ldflags=-s -w' -o $outSo .
    if ($LASTEXITCODE -ne 0) { $goOk = $false; break }
  }
  Remove-Item Env:GOOS, Env:GOARCH, Env:GOARM -ErrorAction SilentlyContinue
  if (-not $goOk) { Write-Host 'WARNING: compiling main.go failed - building the app with the server already included.' }
} else {
  Write-Host 'Using the HotBoxTV server already included in the app (Go not found; that is fine unless you changed main.go).'
}

# ---------- 2. Java 17 ----------
function Get-JavaMajor($javaExe) {
  try {
    $out = & cmd /c "`"$javaExe`" -version 2>&1"
    $m = [regex]::Match(($out -join ' '), 'version "(\d+)')
    if ($m.Success) { return [int]$m.Groups[1].Value }
  } catch { }
  return 0
}
$javaHome = $null
if ($env:JAVA_HOME -and (Test-Path (Join-Path $env:JAVA_HOME 'bin\java.exe'))) {
  $v = Get-JavaMajor (Join-Path $env:JAVA_HOME 'bin\java.exe')
  if ($v -ge 17 -and $v -le 21) { $javaHome = $env:JAVA_HOME }
}
if (-not $javaHome) {
  $found = Get-ChildItem $jdkDir -Directory -ErrorAction SilentlyContinue | Where-Object { Test-Path (Join-Path $_.FullName 'bin\java.exe') } | Select-Object -First 1
  if (-not $found) {
    Write-Host 'Downloading Java 17 for the build (about 190 MB, one time)...'
    $info = Invoke-RestMethod 'https://api.adoptium.net/v3/assets/latest/17/hotspot?architecture=x64&image_type=jdk&os=windows&vendor=eclipse'
    $pkg = $null
    foreach ($a in $info) { if ($a.binary.package.name -like '*.zip') { $pkg = $a.binary.package; break } }
    if (-not $pkg) { throw 'Could not find a Java 17 download.' }
    $zip = Join-Path $bt $pkg.name
    Invoke-WebRequest $pkg.link -OutFile $zip -UseBasicParsing
    if ((Get-FileHash $zip -Algorithm SHA256).Hash.ToLower() -ne $pkg.checksum.ToLower()) { Remove-Item $zip -Force; throw 'The Java download failed its security check. Nothing was installed.' }
    Write-Host 'Unpacking Java...'
    Expand-Archive $zip -DestinationPath $jdkDir -Force
    Remove-Item $zip -Force
    $found = Get-ChildItem $jdkDir -Directory | Where-Object { Test-Path (Join-Path $_.FullName 'bin\java.exe') } | Select-Object -First 1
  }
  $javaHome = $found.FullName
}
$env:JAVA_HOME = $javaHome
$env:PATH = (Join-Path $javaHome 'bin') + ';' + $env:PATH
Write-Host "Using Java: $javaHome"

# ---------- 3. Android SDK ----------
$sdkmanager = Join-Path $sdk 'cmdline-tools\latest\bin\sdkmanager.bat'
if (-not (Test-Path $sdkmanager)) {
  Write-Host 'Downloading Google''s Android command-line tools (about 150 MB, one time)...'
  [xml]$repo = (Invoke-WebRequest 'https://dl.google.com/android/repository/repository2-3.xml' -UseBasicParsing).Content
  $best = $null
  foreach ($p in $repo.SelectNodes("//*[local-name()='remotePackage']")) {
    $path = $p.GetAttribute('path')
    if (-not $path.StartsWith('cmdline-tools;')) { continue }
    $chan = $p.SelectSingleNode("*[local-name()='channelRef']")
    if ($chan -and $chan.GetAttribute('ref') -ne 'channel-0') { continue }   # stable releases only
    foreach ($a in $p.SelectNodes(".//*[local-name()='archive']")) {
      $os = $a.SelectSingleNode("*[local-name()='host-os']")
      if (-not $os -or $os.InnerText -ne 'windows') { continue }
      $u = $a.SelectSingleNode(".//*[local-name()='url']").InnerText
      $sha = $a.SelectSingleNode(".//*[local-name()='checksum']").InnerText
      $num = 0; $m = [regex]::Match($u, '(\d+)'); if ($m.Success) { $num = [long]$m.Groups[1].Value }
      if (-not $best -or $num -gt $best.num) { $best = @{ url = $u; sha = $sha; num = $num } }
    }
  }
  if (-not $best) { throw 'Could not find the Android command-line tools download.' }
  $zip = Join-Path $bt 'cmdline-tools.zip'
  Invoke-WebRequest ('https://dl.google.com/android/repository/' + $best.url) -OutFile $zip -UseBasicParsing
  if ((Get-FileHash $zip -Algorithm SHA1).Hash.ToLower() -ne $best.sha.ToLower()) { Remove-Item $zip -Force; throw 'The Android tools download failed its security check. Nothing was installed.' }
  $tmp = Join-Path $bt 'cmdline-tools-tmp'
  if (Test-Path $tmp) { Remove-Item $tmp -Recurse -Force }
  Expand-Archive $zip -DestinationPath $tmp -Force
  $dest = Join-Path $sdk 'cmdline-tools\latest'
  New-Item -ItemType Directory -Path (Split-Path $dest) -Force | Out-Null
  if (Test-Path $dest) { Remove-Item $dest -Recurse -Force }
  Move-Item (Join-Path $tmp 'cmdline-tools') $dest
  Remove-Item $tmp -Recurse -Force
  Remove-Item $zip -Force
}
$env:ANDROID_HOME = $sdk
$env:ANDROID_SDK_ROOT = $sdk

if (-not (Test-Path (Join-Path $sdk 'platforms\android-35'))) {
  Write-Host 'Accepting the Android SDK licences and installing the Android 15 SDK (about 400 MB, one time)...'
  Write-Host '(Google''s licence terms: https://developer.android.com/studio/terms)'
  $yes = ('y' + [Environment]::NewLine) * 40
  $yes | & $sdkmanager "--sdk_root=$sdk" --licenses | Out-Null
  & $sdkmanager "--sdk_root=$sdk" 'platforms;android-35' 'build-tools;35.0.0' 'platform-tools'
  if ($LASTEXITCODE -ne 0) { throw 'Installing the Android SDK failed (internet needed).' }
}
$sdkProp = 'sdk.dir=' + $sdk.Replace('\', '\\').Replace(':', '\:')
[IO.File]::WriteAllText((Join-Path $android 'local.properties'), $sdkProp + "`n")

# ---------- 4. build ----------
Write-Host ''
Write-Host 'Building the app (the first build downloads Gradle and takes several minutes)...'
$env:GRADLE_USER_HOME = Join-Path $bt 'gradle'
Push-Location $android
try {
  & .\gradlew.bat assembleRelease --no-daemon
  if ($LASTEXITCODE -ne 0) { throw 'The Android build failed. See the messages above.' }
} finally { Pop-Location }

$apk = Get-ChildItem (Join-Path $android 'app\build\outputs\apk\release') -Filter '*.apk' | Sort-Object LastWriteTime -Descending | Select-Object -First 1
if (-not $apk) { throw 'The build finished but no APK was found.' }
$dist = Join-Path $root 'dist'
New-Item -ItemType Directory -Path $dist -Force | Out-Null
$out = Join-Path $dist 'HotBoxTV-OnDemand.apk'
Copy-Item $apk.FullName $out -Force
Write-Host ''
Write-Host "APK ready: $out"

# ---------- 5. optional: install on a phone connected by USB ----------
$adb = Join-Path $sdk 'platform-tools\adb.exe'
if (Test-Path $adb) {
  $devices = @(& $adb devices | Select-String "`tdevice$")
  if ($devices.Count -gt 0) {
    $ans = Read-Host 'A phone is connected by USB. Install the app on it now? (Y/N)'
    if ($ans -match '^[Yy]') {
      & $adb install -r $out
      if ($LASTEXITCODE -eq 0) { Write-Host 'Installed on the phone.' } else { Write-Host 'Install failed. Copy the APK to the phone and open it instead.' }
    }
  }
}
