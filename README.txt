HOTBOXTV ON DEMAND 1.0
======================

RUNNING ON WINDOWS (no console window)
--------------------------------------
HotBoxTV.exe runs quietly in the background - no command window appears. Double-click it (or your
desktop shortcut) and the app opens in its own window. The server keeps running in the background so
your logins, Real-Debrid/debrid link and addons keep working, even after you close the app window.

THE APP WINDOW (single-exe version: WebView2, not Edge)
HotBoxTV.exe draws its own window and shows the app inside it with Microsoft's WebView2 control, the same
way Teams, Outlook and many other Windows programs do. It is not an Edge window: HotBoxTV has its own
taskbar button and icon, no address bar or browser tabs, and its own storage (in
%LOCALAPPDATA%\HotBoxTV On Demand\WebView2), separate from your Edge/Chrome profile.
  - The first time you open the new window, sign in once (your account itself is on the server, nothing is lost).
  - Fullscreen video fills the whole screen. Outside links (Real-Debrid key page, Trakt, addon setup pages,
    trailers) open in your normal web browser.
  - Closing the window stops playback and frees its memory; the server and tray icon keep running.
  - WebView2 Runtime comes with Windows 10 and 11. If a PC doesn't have it, HotBoxTV opens in your browser
    instead and offers Microsoft's free download (https://go.microsoft.com/fwlink/p/?LinkId=2124703).
  - Sound from this version shows as "Microsoft Edge WebView2" in the Windows volume mixer, because WebView2
    plays it. Use the Electron version (below) if you want it to show as HotBoxTV.
A HotBoxTV icon sits in the system tray (bottom-right, near the clock). Right-click it for:
   - Open HotBoxTV
   - Copy address for TV / phone  (copies this PC's address, e.g. http://192.168.1.50:7878)
   - Show import code for TV / phone  (lets another device copy your logins + addons)
   - Open data folder
   - Quit HotBoxTV
Double-click the tray icon to open the app. Opening HotBoxTV.exe again just re-opens the window
(it won't start a second copy). You can also stop it with "Stop HotBoxTV.bat" or Task Manager.
If something goes wrong at startup, a small error dialog appears (instead of a hidden console).


DESKTOP APP ON ITS OWN WEB ENGINE (Electron) - recommended
-----------------------------------------------------------
Double-click "build_electron.bat" (internet needed; the first build downloads about 250 MB of tools and
takes several minutes). It makes:
   dist\electron\HotBoxTV\HotBoxTV.exe      the app, runs straight from that folder
   dist\HotBoxTV-OnDemand-Setup.exe          installer (needs Inno Setup; installed with winget if missing)
This version carries its own copy of the Chromium engine (Electron) instead of using Microsoft's shared
WebView2, so everything that plays sound is HotBoxTV.exe: the Windows volume mixer, Task Manager and the
media controls show "HotBoxTV On Demand" with the HotBoxTV icon, not "Microsoft Edge WebView2".
  - It works like the single-exe version: own window, tray icon with the same menu, the server keeps
    running after you close the window, links to other sites open in your normal browser.
  - The server is the same Go HotBoxTV.exe, inside the app as resources\HotBoxTV-Server.exe, running hidden.
    It stops when you quit HotBoxTV from the tray.
  - Accounts stay where they were: "data" next to HotBoxTV.exe (or %LOCALAPPDATA%\HotBoxTV On Demand\data
    if that folder isn't writable), and config.json still goes next to HotBoxTV.exe.
  - The installer uses the same app ID as before, so it upgrades an existing install in place and keeps
    your accounts. Sign in once in the new window (its browser storage is new).
  - Trade-off: about 250 MB installed instead of one 9 MB exe. Rebuild now and then to get Chromium security
    fixes (build_electron.bat always fetches the newest Electron).

ANDROID APP: double-click build_apk.bat, see ANDROID-APP.txt.
LG TV (webOS) APP: ready in dist\, install with Transfer-to-LG-TV.bat, see LG-TV-APP.txt.

A Stremio-style player: browse movies/series, pull streams from addons (Torrentio + Real-Debrid),
and play inside the app. Accounts and profiles save your Real-Debrid link, addons, library and
watch progress, so signing in on another device gives you the same setup.

WINDOWS (this PC)
1. Extract this folder, double-click "Start HotBoxTV OnDemand.bat". The app opens in its own window.
   Nothing to install: on the very first run it downloads a small portable Node.js runtime
   (about 30 MB, checked against nodejs.org's SHA-256 list) into the "runtime" folder, so you need
   internet once. If Node.js is already installed it is used as a fallback if that download fails.
   (Docker users need no Node.js either: docker compose up -d --build)
2. Optional: double-click "Create Desktop Shortcut.bat" for a desktop icon.
3. Create your account. You can paste your Real-Debrid API key right on the sign-up form
   (https://real-debrid.com/apitoken), or later under Addons -> Connect Real-Debrid.

REAL-DEBRID + TORRENTIO (tied to your login)
Your Real-Debrid key is checked with Real-Debrid and saved to YOUR HotBoxTV account. Torrentio is then
installed automatically on every profile and on every device you sign in on. Update or Disconnect it
any time from the Addons page (Disconnect removes Torrentio from all profiles).
Any other Stremio addon can be installed from its manifest link on the same page.

NATIVE .EXE (real Windows program, no Node.js)
Double-click "build_exe.bat" (needs internet; a few minutes the first time). It compiles main.go - a Go
version of the server with the web app built in - into dist\HotBoxTV.exe. Copy that one file anywhere and
double-click it: it starts the server and opens the HotBoxTV window (WebView2, see above). Accounts live in a "data" folder created
next to the exe, in the same format as the Node version (copy an old data folder next to it to keep your
accounts). Optional settings go in a config.json next to the exe, e.g. {"port":7878,"allowRegister":false}.
Quit from the tray icon to stop the app. If the Go compiler isn't installed, a portable copy is
downloaded into "_build-tools" (safe to delete afterwards). Windows may ask once to allow it through the
firewall - allow private networks if you want to use it from other devices.
NOTE: server.js (Node) and main.go (Go) do the same job; if you change one, change the other.

ANDROID / OTHER DEVICES
The server holds your accounts, so other devices just open its address and sign in.
- Same Wi-Fi as the PC: open http://<PC-address>:7878 (the address is printed in the server window).
  The PC must be on. In Chrome: menu -> Add to Home screen.
- Better: run the server 24/7 on your home server (ZimaOS / Docker):
      docker compose up -d --build
  then use http://<server-ip>:7878 from any device on your network.
- Away from home or for a full "installed app" experience on Android you need HTTPS
  (Tailscale, Cloudflare Tunnel, or a reverse proxy). Chrome only offers true "Install app" over HTTPS.
- Once you've made your account(s) set ALLOW_REGISTER=0 so nobody else can sign up.

TRAKT LOGIN (optional)
Profile menu -> "Log in with Trakt": you get a short code, approve it on trakt.tv, done. While you watch,
HotBoxTV reports start/pause/stop to Trakt (scrobbling) so progress and watched history stay updated there
(about 80% counts as watched). The login is saved per account and follows you to other devices.
Trakt itself requires an app Client ID + Secret for every login, so the person running the server sets
ONE app once and nobody else ever sees or types keys:
  - config.json next to the exe / server.js:
        {"traktClientId":"...","traktClientSecret":"..."}
    or environment variables TRAKT_CLIENT_ID and TRAKT_CLIENT_SECRET.
  - Create the app at https://trakt.tv/oauth/applications (Redirect URI: urn:ietf:wg:oauth:2.0:oob).
The secret stays on the server and is never sent to browsers. If no app is set, the Trakt window lets a user
paste their own app's keys instead.

MY MEDIA, LINKS AND MAGNETS
"My Media" tab:
  - Play from a link: paste a direct video link (http/https: .mp4, .webm, .m3u8) and press Play.
  - Magnet links: paste a magnet: link. It is sent to YOUR Real-Debrid account (connect it on the Addons page
    first), HotBoxTV waits until Real-Debrid has the files, then plays the video. If the torrent has several
    videos you pick one. Cancel removes it from Real-Debrid again if it hasn't finished.
  - Your files: "Manage folders" adds folders on the PC that runs HotBoxTV (folders can only be added from that
    PC, not from other devices). Video/audio files inside show up and play in the app. Browsers play MP4 and WebM
    best; MKV/AVI files may not play (use another file or a player such as VLC).
  Links, magnets and local files don't save "continue watching" progress. Use content you have the right to watch.

SETTINGS AND THEMES
The gear button in the top bar opens Settings: Appearance, Player, Streaming cache, My media folders, and
shortcuts to Real-Debrid/addons, Trakt and "Clear local data". Appearance has preset themes (HotBox, Ocean,
Crimson, Sunset, Forest, Mono) plus a custom accent colour, background tint and intensity. Saved to your account.

WINDOWS INSTALLER
Double-click "build_installer.bat". It builds dist\HotBoxTV.exe if needed, then uses Inno Setup (free; installed
for you with winget if missing, or get it from https://jrsoftware.org/isdl.php) to create
dist\HotBoxTV-OnDemand-Setup.exe: a normal Windows installer with Start Menu / desktop shortcuts, an uninstaller
in "Apps & features", and the HotBox branding. It installs for the current user by default (no admin needed);
accounts and settings are kept in the install folder's "data" folder, or in
%LOCALAPPDATA%\HotBoxTV On Demand when the install folder isn't writable (for example Program Files).
Uninstalling asks whether to also delete your accounts and cache.

PLAYBACK AND CACHE SETTINGS
Gear button (top bar) or Profile menu -> "Settings".
  - Esc exits fullscreen: on/off. When off, Esc does nothing in fullscreen; press F (or the Fullscreen button)
    to leave. Works in the HotBoxTV window and Chrome/Edge; holding Esc for a couple of seconds can still exit (browser rule).
  - Left/right arrow keys skip 10 seconds: on/off.
  - Auto-play the next episode: on/off. It picks a stream from the same addon at the same quality when it can.
  - "Up next" notification: on/off, shown for 5-60 seconds before the episode ends (with Play now / Dismiss).
  These are saved to your account.
  - Streaming cache: on/off, size limit 1 / 2 / 5 / 10 GB, and which drive stores it (C:, D:, ... or the app
    folder). Video is then served through the server and kept on disk in 4 MB pieces, oldest removed first
    once the limit is reached. Changing the drive clears the old cache. This is a setting of the PC running
    the server, not of one account. If a stream can't be cached it plays directly instead.

CATEGORIES AND ADDON BROWSER
Discover has one Categories dropdown: popular genres (Action, Comedy, Romance, Rom-Com, ...), more genres
offered by your addons, and each addon's own catalogs. Addons page -> "Browse official & community addons"
lists Stremio's official collection, its community addon catalog and an archived community list from GitHub
(which includes addons Stremio leaves out) with one-click Add (addons that need setup open
their configure page). 18+ addons are hidden until you tick "Show 18+ addons (adults only)" in that window;
the choice is saved to your account.

CLEAR LOCAL DATA
Profile menu -> "Clear local data" wipes everything this app stored in the browser (saved sign-in, caches)
and signs you out on that device. Your account data on the server is not touched.

HOW SYNC WORKS
Each account has profiles; each profile keeps its own addons, library and "continue watching".
The Real-Debrid key belongs to the account. Everything is stored on YOUR server (data/users.json),
including the Real-Debrid key inside the Torrentio link. Keep the data folder private and don't
expose the server to the internet without HTTPS.

PLAYBACK NOTES
- THE HOTBOXTV PLAYER (Windows app, both the single exe and the Electron version): videos play in mpv, the
  same engine Stremio's desktop app uses, drawn inside the HotBoxTV window in HotBoxTV colours. It plays
  everything Stremio plays: Dolby Digital / DTS / TrueHD sound (in surround), 4K HEVC, HDR, 10-bit, MKV and
  built-in subtitles, plus subtitles from your subtitle addons (OpenSubtitles etc.). Resume, progress, Trakt,
  "Up next" and auto-play of the next episode work as before.
    Keys: Esc = back (or leave fullscreen) - F or double-click = fullscreen - Space or click = pause -
    Left/Right = 10 s - Up/Down or mouse wheel = volume - S = subtitles - A = audio track - N = next episode.
    Move the mouse for the Back / Next episode buttons and mpv's bar (seek, tracks, volume).
  The installers include it (build_installer.bat / build_electron.bat fetch mpv's official Windows build with
  get-mpv.ps1, checked against GitHub's published SHA-256). The plain HotBoxTV.exe offers a one-time download
  (about 35 MB) on first play, into %LOCALAPPDATA%\HotBoxTV On Demand\tools. Settings > Player has
  "Use the basic built-in player" to switch back. Phones, TVs and browsers use the built-in player.
- The built-in player plays what the browser can: MP4/H.264 is safest. Some MKV / HEVC files won't play;
  pick another stream, or use "Copy link" and paste it in VLC.
- NO SOUND (greyed-out speaker) in the basic built-in player (browsers, phones on the PC server, or the Windows
  app with the HotBoxTV player switched off): the video's sound is Dolby Digital (AC3/E-AC3), DTS or TrueHD,
  which the browser engine can't decode. The player notices after a couple of seconds and plays the sound converted
  by FFmpeg instead (AAC stereo, in sync, seeking works). A small volume control appears in the top bar.
    - Windows: the first time, the player offers a one-time download of FFmpeg's official build (about
      100 MB, checked against its published SHA-256 list) into %LOCALAPPDATA%\HotBoxTV On Demand\tools.
      Or put ffmpeg.exe next to HotBoxTV.exe yourself.
    - Docker/Linux: install ffmpeg (e.g. "apk add ffmpeg" / "apt install ffmpeg") or set HOTBOX_FFMPEG.
    - Android app / LG TV: their own players usually decode Dolby; if not, pick a stream labelled AAC.
    - Uses some extra bandwidth when the streaming cache is off (the sound is read from the same link);
      with the cache on, it reads the cached copy.
- Raw torrents (no debrid link) can't play; that's why Torrentio needs the Real-Debrid key.
- Addon requests go through the server, so no browser security flags are needed.
- Use content you have the right to watch.

SETTINGS (environment variables)
PORT=7878   DATA_DIR=./data   ALLOW_REGISTER=1   ALLOW_PRIVATE=0 (1 = allow addons on your LAN)

IMPORT FROM PC / ANOTHER DEVICE (no cloud)
Set up once on your PC, then copy everything to your phone or TV over your home Wi-Fi:
  1. On the PC, right-click the tray icon -> "Show import code for TV / phone" (a 6-digit code appears).
     (Or inside the app on any device: on the sign-in screen tap "Allow another device".)
  2. On the phone/TV, open HotBoxTV, and on the sign-in screen tap "Import from PC".
     It finds the PC on your network automatically - pick it (or type the PC address shown),
     enter the 6-digit code, and tap Import.
  3. Your logins, Real-Debrid link, Torrentio settings and addons copy straight over.
     After that the phone/TV keep working even when the PC is off.
Nothing leaves your home network, and the code only works for about 10 minutes.
