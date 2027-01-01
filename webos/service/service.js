/* HotBoxTV On Demand - LG webOS background service.
   Starts the HotBoxTV server (main.go compiled for the TV's ARM processor) privately on the TV
   (127.0.0.1:7878), so the whole app runs on the TV and accounts are saved on the TV.
   Written in old-style JavaScript on purpose: older TVs run services on a very old Node.js. */
var Service = require('webos-service');
var child_process = require('child_process');
var fs = require('fs');
var path = require('path');
var net = require('net');
var os = require('os');
var http = require('http');

var SERVICE_ID = 'com.hotboxtv.ondemand.server';
var PORT = 7878;
var service = new Service(SERVICE_ID);
var starting = false;
var waiters = [];
// build of the server shipped with this version of the app (written by make_ipk.py)
var BUILD = '';
try { BUILD = fs.readFileSync(path.join(__dirname, 'build-id.txt'), 'utf8').replace(/\s+/g, ''); } catch (e) { }

function answers(cb) {
  var done = false;
  var s = net.connect(PORT, '127.0.0.1');
  function fin(ok) { if (done) return; done = true; try { s.destroy(); } catch (e) { } cb(ok); }
  s.on('connect', function () { fin(true); });
  s.on('error', function () { fin(false); });
  s.setTimeout(700, function () { fin(false); });
}

function mkdirp(d) {
  if (fs.existsSync(d)) return;
  mkdirp(path.dirname(d));
  fs.mkdirSync(d);
}

function writable(d) {
  try {
    mkdirp(d);
    var t = path.join(d, '.write-test');
    fs.writeFileSync(t, 'ok');
    fs.unlinkSync(t);
    return true;
  } catch (e) { return false; }
}

// Accounts must survive restarts and app updates: keep them next to (not inside) this service's folder,
// which the installer replaces. /tmp is only a last resort - the TV empties it when switched off.
function dataDir() {
  var candidates = [
    path.join(__dirname, '..', 'com.hotboxtv.ondemand.data'),
    path.join(__dirname, 'data'),
    process.env.HOME ? path.join(process.env.HOME, 'hotboxtv-data') : null,
    '/media/developer/temp/hotboxtv-data',
    '/media/developer/hotboxtv-data',
    path.join(os.tmpdir(), 'hotboxtv-data')
  ];
  for (var i = 0; i < candidates.length; i++) if (candidates[i] && writable(candidates[i])) return path.resolve(candidates[i]);
  throw new Error('No writable folder for HotBoxTV data on this TV');
}

function serverBinary() {
  var names = process.arch === 'arm64' ? ['hotbox-arm64', 'hotbox-arm'] : ['hotbox-arm', 'hotbox-arm64'];
  for (var i = 0; i < names.length; i++) {
    var p = path.join(__dirname, names[i]);
    if (fs.existsSync(p)) { try { fs.chmodSync(p, 493); } catch (e) { } return p; } // 493 = 0755
  }
  throw new Error('The HotBoxTV server file is missing from the app');
}

function certDirs() {
  var dirs = ['/etc/ssl/certs', '/usr/share/ca-certificates/mozilla', '/usr/share/ca-certificates', '/etc/pki/tls/certs'];
  var found = [];
  for (var i = 0; i < dirs.length; i++) if (fs.existsSync(dirs[i])) found.push(dirs[i]);
  return found.join(':');
}

function logTail(file) {
  try { var t = fs.readFileSync(file, 'utf8'); return t.slice(-400); } catch (e) { return ''; }
}

// which build is the running server? (older servers don't say: '')
function runningBuild(cb) {
  var done = false;
  var req = http.get({ host: '127.0.0.1', port: PORT, path: '/api/info', agent: false }, function (res) {
    var body = '';
    res.on('data', function (c) { body += c; });
    res.on('end', function () { if (done) return; done = true; var b = ''; try { b = JSON.parse(body).build || ''; } catch (e) { } cb(b); });
  });
  req.on('error', function () { if (!done) { done = true; cb(null); } });
  req.setTimeout(3000, function () { req.abort(); });
}

// stop HotBoxTV servers left running by an older install (found by their program path)
function stopOldServers(cb) {
  var killed = 0;
  try {
    fs.readdirSync('/proc').forEach(function (pid) {
      if (!/^\d+$/.test(pid) || +pid === process.pid) return;
      var cmd = '';
      try { cmd = fs.readFileSync('/proc/' + pid + '/cmdline', 'utf8'); } catch (e) { return; }
      if (/com\.hotboxtv\.ondemand\.[a-z]+\/hotbox-/.test(cmd)) { try { process.kill(+pid, 'SIGTERM'); killed++; } catch (e) { } }
    });
  } catch (e) { }
  var tries = 0;
  (function wait() {
    answers(function (ok) {
      if (!ok) return cb(killed);
      if (++tries >= 20) return cb(-1);
      setTimeout(wait, 250);
    });
  })();
}

function finish(result) {
  starting = false;
  var w = waiters; waiters = [];
  for (var i = 0; i < w.length; i++) w[i](result);
}

function start(cb) {
  waiters.push(cb);
  if (starting) return;
  starting = true;
  answers(function (ok) {
    if (!ok) return launch();
    runningBuild(function (b) {
      if (!BUILD || b === BUILD) return finish({ returnValue: true, running: true, build: b, serviceBuild: BUILD });
      // a server from an older version is still running: replace it
      stopOldServers(function (n) {
        if (n < 0) return finish({ returnValue: false, errorText: 'An older HotBoxTV server is still running and could not be stopped. Restart the TV and try again.' });
        launch(true);
      });
    });
  });
}

function launch(replaced) {
    var dd, log;
    try {
      dd = dataDir();
      log = path.join(dd, 'server.log');
      var env = {};
      for (var k in process.env) env[k] = process.env[k];
      env.DATA_DIR = dd;
      env.PORT = String(PORT);
      env.LISTEN_ADDR = '127.0.0.1';          // private to this TV
      env.HOME = dd;
      var cd = certDirs();
      if (cd) env.SSL_CERT_DIR = cd;
      var out = fs.openSync(log, 'w');
      var child = child_process.spawn(serverBinary(), [], { cwd: dd, env: env, detached: true, stdio: ['ignore', out, out] });
      child.on('error', function (e) { fs.appendFileSync(log, '\nspawn error: ' + e.message + '\n'); });
      child.unref();
    } catch (e) {
      return finish({ returnValue: false, errorText: String(e && e.message || e) });
    }
    var tries = 0;
    (function wait() {
      answers(function (ok2) {
        if (ok2) return finish({ returnValue: true, started: true, replacedOld: !!replaced, build: BUILD, serviceBuild: BUILD, dataDir: dd });
        if (++tries >= 60) return finish({ returnValue: false, errorText: 'The HotBoxTV server did not start. ' + logTail(log) });
        setTimeout(wait, 250);
      });
    })();
}

service.register('start', function (message) {
  start(function (result) { message.respond(result); });
});

// The start screen calls this when this service is older than the installed app: the TV then starts a fresh copy
// of the service (with the new code) on the next call. The server itself keeps running on its own.
service.register('restart', function (message) {
  message.respond({ returnValue: true, restarting: true, serviceBuild: BUILD });
  setTimeout(function () { process.exit(0); }, 300);
});

service.register('status', function (message) {
  answers(function (ok) { message.respond({ returnValue: true, running: ok }); });
});
