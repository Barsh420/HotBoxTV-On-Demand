// HotBoxTV On Demand - Windows desktop app (Electron).
// The window, tray icon and media playback all run in HotBoxTV.exe and its own helper processes (copies of
// HotBoxTV.exe), so Windows shows "HotBoxTV On Demand" in the volume mixer, taskbar and media controls.
// The server is the Go HotBoxTV.exe, bundled as resources\HotBoxTV-Server.exe and run hidden in the background.
'use strict';
const { app, BrowserWindow, Tray, Menu, shell, clipboard, dialog, nativeTheme, screen, session } = require('electron');
const path = require('path');
const fs = require('fs');
const os = require('os');
const http = require('http');
const { spawn } = require('child_process');

const APP_NAME = 'HotBoxTV On Demand';
const BG = '#0d0418'; // --bg in style.css
// HOME: the install folder (next to HotBoxTV.exe), where config.json and data\ live - same rules as the Go exe.
const HOME = app.isPackaged ? path.dirname(process.execPath) : path.join(__dirname, '..');
const USER_DIR = path.join(process.env.LOCALAPPDATA || app.getPath('appData'), APP_NAME);
const SERVER_EXE = app.isPackaged ? path.join(process.resourcesPath, 'HotBoxTV-Server.exe') : path.join(__dirname, '..', 'dist', 'HotBoxTV.exe');
const ICON = app.isPackaged ? path.join(process.resourcesPath, 'icon.ico') : path.join(__dirname, 'build', 'icon.ico');

// Browser storage (sign-in, caches) stays with the app, apart from any browser profile.
app.setPath('userData', path.join(USER_DIR, 'Electron'));
app.setAppUserModelId('com.hotboxtv.ondemand');
app.commandLine.appendSwitch('autoplay-policy', 'no-user-gesture-required'); // "auto-play next episode"
nativeTheme.themeSource = 'dark'; // dark title bar

function readPort() {
  let port = 7878;
  for (const d of [HOME, USER_DIR]) { // same order as the server: the user folder's config wins
    try { const c = JSON.parse(fs.readFileSync(path.join(d, 'config.json'), 'utf8')); if (+c.port > 0) port = +c.port; } catch { }
  }
  if (+process.env.PORT > 0) port = +process.env.PORT;
  return port;
}
const PORT = readPort();
const APP_URL = 'http://localhost:' + PORT;
const START_URL = APP_URL + '/?shell=win'; // tells the page it may use the HotBoxTV player (mpv)

let win = null, tray = null, server = null, quitting = false;

function writable(dir) {
  try { const f = path.join(dir, '.wtest-' + process.pid); fs.writeFileSync(f, ''); fs.unlinkSync(f); return true; } catch { return false; }
}
function dataDir() { // where the server keeps accounts (mirrors main.go)
  if (process.env.DATA_DIR) return process.env.DATA_DIR;
  return writable(HOME) ? path.join(HOME, 'data') : path.join(USER_DIR, 'data');
}
function lanUrl() {
  for (const list of Object.values(os.networkInterfaces())) {
    for (const i of list || []) if (i.family === 'IPv4' && !i.internal) return 'http://' + i.address + ':' + PORT;
  }
  return '';
}
function isAppUrl(u) {
  if (u === 'about:blank') return true;
  try { const x = new URL(u); return x.protocol === 'http:' && (x.hostname === 'localhost' || x.hostname === '127.0.0.1') && x.port === String(PORT); } catch { return false; }
}
function openExternal(u) { if (/^https?:\/\//i.test(u)) shell.openExternal(u); }

function request(method, p) {
  return new Promise(resolve => {
    const req = http.request({ host: '127.0.0.1', port: PORT, path: p, method, timeout: 1500 }, res => {
      let body = ''; res.setEncoding('utf8'); res.on('data', d => body += d); res.on('end', () => resolve({ status: res.statusCode, body }));
    });
    req.on('error', () => resolve(null));
    req.on('timeout', () => { req.destroy(); resolve(null); });
    req.end();
  });
}
const sleep = ms => new Promise(r => setTimeout(r, ms));

// ---------- the server ----------

async function startServer() {
  if (await request('GET', '/api/info')) return; // a HotBoxTV server is already running on this port: use it
  if (!fs.existsSync(SERVER_EXE)) throw new Error('The HotBoxTV server is missing:\n' + SERVER_EXE + '\n\nPlease reinstall HotBoxTV.');
  let errText = '';
  server = spawn(SERVER_EXE, [], {
    env: { ...process.env, HOTBOX_HEADLESS: '1', HOTBOX_PARENT_PID: String(process.pid), HOTBOX_HOME: HOME, PORT: String(PORT) },
    windowsHide: true,
    stdio: ['ignore', 'ignore', 'pipe'],
  });
  server.stderr.on('data', d => { errText = (errText + d).slice(-2000); });
  let started = false, exitCode = null;
  server.on('error', e => { errText += e.message; if (exitCode === null) exitCode = -1; });
  server.on('exit', code => {
    server = null;
    exitCode = code === null ? -1 : code;
    if (!started || quitting) return; // startup problems are reported below
    dialog.showErrorBox(APP_NAME, 'The HotBoxTV server stopped unexpectedly.' + (errText.trim() ? '\n\n' + errText.trim() : ''));
    quitting = true;
    app.quit();
  });
  for (let i = 0; i < 100; i++) { // up to ~20 s
    if (await request('GET', '/api/info')) { started = true; return; }
    // exit code 3: another HotBoxTV server holds the port (maybe still starting) - keep waiting for it
    if (exitCode !== null && exitCode !== 3) throw new Error('The HotBoxTV server could not start.' + (errText.trim() ? '\n\n' + errText.trim() : ''));
    await sleep(200);
  }
  throw new Error('The HotBoxTV server did not respond on port ' + PORT + '.');
}

// ---------- the window ----------

function showWindow() {
  if (win) {
    if (win.isMinimized()) win.restore();
    win.show();
    win.focus();
    return;
  }
  const wa = screen.getPrimaryDisplay().workAreaSize;
  win = new BrowserWindow({
    width: Math.round(wa.width * 0.8), height: Math.round(wa.height * 5 / 6), minWidth: 640, minHeight: 400, center: true,
    title: APP_NAME, icon: ICON, backgroundColor: BG, autoHideMenuBar: true, show: false,
    webPreferences: { contextIsolation: true, sandbox: true, nodeIntegration: false, spellcheck: false },
  });
  win.removeMenu();
  win.once('ready-to-show', () => win && win.show());
  setTimeout(() => win && !win.isVisible() && win.show(), 3000); // show even if the page is slow
  win.on('page-title-updated', e => e.preventDefault());
  win.on('closed', () => { win = null; }); // closing stops playback; the server and tray keep running

  const wc = win.webContents;
  wc.setWindowOpenHandler(({ url }) => { // links that open a new window: app pages stay here, the rest go to the browser
    if (isAppUrl(url)) win.loadURL(url); else openExternal(url);
    return { action: 'deny' };
  });
  wc.on('will-navigate', (e, url) => { if (!isAppUrl(url)) { e.preventDefault(); openExternal(url); } });
  wc.on('did-fail-load', (e, code, desc, url, isMain) => { // e.g. the server was restarting: try again
    if (isMain && code !== -3) setTimeout(() => win && win.loadURL(START_URL), 1500);
  });
  wc.on('render-process-gone', () => setTimeout(() => win && win.loadURL(START_URL), 500));
  win.loadURL(START_URL);
}

async function showImportCode() {
  const r = await request('POST', '/api/pair/code');
  let j = {}; try { j = JSON.parse(r && r.body); } catch { }
  if (!j.code) return dialog.showMessageBox({ type: 'info', title: 'HotBoxTV', message: "Couldn't get an import code right now." });
  const addr = j.address || lanUrl();
  dialog.showMessageBox({
    type: 'info', title: 'HotBoxTV - Import code', message: j.code,
    detail: 'On your TV or phone, open HotBoxTV, choose "Import from PC", then enter this code.\n\n' +
      (addr ? 'This PC:  ' + addr.replace(/^http:\/\//, '') + '\n' : '') + 'The code works for about 10 minutes.',
  });
}

function makeTray() {
  tray = new Tray(ICON);
  tray.setToolTip(APP_NAME);
  const lan = lanUrl();
  tray.setContextMenu(Menu.buildFromTemplate([
    { label: 'Open HotBoxTV', click: showWindow },
    ...(lan ? [{ label: 'Copy address for TV / phone', click: () => clipboard.writeText(lan) }] : []),
    { label: 'Show import code for TV / phone', click: showImportCode },
    { label: 'Open data folder', click: () => shell.openPath(dataDir()) },
    { type: 'separator' },
    { label: 'Quit HotBoxTV', click: () => { quitting = true; app.quit(); } },
  ]));
  tray.on('double-click', showWindow);
}

// ---------- start ----------

if (!app.requestSingleInstanceLock()) {
  app.quit(); // HotBoxTV is already open: the running copy shows its window (second-instance below)
} else {
  app.on('second-instance', () => showWindow());
  app.on('window-all-closed', () => { }); // keep running in the tray
  app.on('before-quit', () => { quitting = true; if (server) server.kill(); });
  app.whenReady().then(async () => {
    Menu.setApplicationMenu(null);
    // Pages may only use permissions (clipboard, fullscreen, ...) when they are the HotBoxTV app itself.
    session.defaultSession.setPermissionRequestHandler((wc, perm, cb, details) => cb(isAppUrl((details && details.requestingUrl) || wc.getURL())));
    session.defaultSession.setPermissionCheckHandler((wc, perm, origin) => isAppUrl(origin));
    try {
      await startServer();
    } catch (e) {
      dialog.showErrorBox(APP_NAME, e.message);
      quitting = true;
      app.quit();
      return;
    }
    makeTray();
    showWindow();
  });
}
