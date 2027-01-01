"""Builds the LG webOS package (.ipk) from webos/app, webos/service and webos/build (server binaries).
Same layout as LG's ares-package. Run: python make_ipk.py  (the server binaries are made with, using the same ID as in webos/build/build-id.txt:
GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.buildID=ID" -o webos/build/hotbox-arm .
GOOS=linux GOARCH=arm64       CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.buildID=ID" -o webos/build/hotbox-arm64 .)"""
import io, json, os, tarfile, time
from PIL import Image

HERE = os.path.dirname(os.path.abspath(__file__))
APP_ID, SVC_ID, VER, TITLE, VENDOR = 'com.hotboxtv.ondemand', 'com.hotboxtv.ondemand.server', '1.0.0', 'HotBoxTV On Demand', 'HotBoxTV'
ASSETS = os.path.join(HERE, '..', 'public', 'assets')

BUILD_ID = open(os.path.join(HERE, 'build', 'build-id.txt')).read().strip()
app_files = {}
for f in ['index.html', 'wordmark.png']:
    app_files[f] = open(os.path.join(HERE, 'app', f), 'rb').read()
# the start screen knows which build it belongs to, to spot an outdated background service
app_files['index.html'] = app_files['index.html'].replace(b'__BUILD__', BUILD_ID.encode())
icon = Image.open(os.path.join(ASSETS, 'icon-1024.png')).convert('RGBA')
def png(im):
    b = io.BytesIO(); im.save(b, 'PNG', optimize=True); return b.getvalue()
app_files['icon.png'] = png(icon.resize((80, 80), Image.LANCZOS))
app_files['largeIcon.png'] = png(icon.resize((130, 130), Image.LANCZOS))
sp = Image.new('RGB', (1920, 1080), (13, 4, 24))
wm = Image.open(os.path.join(ASSETS, 'wordmark.png')).convert('RGBA'); wm.thumbnail((1100, 620))
sp.paste(wm, ((1920 - wm.width) // 2, (1080 - wm.height) // 2), wm)
app_files['splash.png'] = png(sp)
app_files['appinfo.json'] = json.dumps({
    "id": APP_ID, "version": VER, "vendor": VENDOR, "type": "web", "main": "index.html", "title": TITLE,
    "icon": "icon.png", "largeIcon": "largeIcon.png", "splashBackground": "splash.png",
    "bgColor": "#0d0418", "iconColor": "#0d0418", "resolution": "1920x1080", "disableBackHistoryAPI": False
}, indent=2).encode()

svc_files = {}
for f in ['service.js', 'package.json', 'services.json']:
    svc_files[f] = (open(os.path.join(HERE, 'service', f), 'rb').read(), 0o644)
for f in ['hotbox-arm', 'hotbox-arm64']:
    svc_files[f] = (open(os.path.join(HERE, 'build', f), 'rb').read(), 0o755)
# build-id.txt: the build the binaries were made with (-X main.buildID=...), so the service can replace older servers
svc_files['build-id.txt'] = (open(os.path.join(HERE, 'build', 'build-id.txt'), 'rb').read(), 0o644)

now = int(time.time())
def tgz(entries):
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode='w:gz', format=tarfile.GNU_FORMAT) as t:
        for name, data, mode in entries:
            ti = tarfile.TarInfo(name); ti.mtime = now; ti.uid = ti.gid = 0; ti.uname = ti.gname = 'root'
            if data is None: ti.type = tarfile.DIRTYPE; ti.mode = 0o755; t.addfile(ti)
            else: ti.size = len(data); ti.mode = mode; t.addfile(ti, io.BytesIO(data))
    return buf.getvalue()

a, s, p = './usr/palm/applications/' + APP_ID, './usr/palm/services/' + SVC_ID, './usr/palm/packages/' + APP_ID
entries = [(d, None, 0) for d in ['./', './usr/', './usr/palm/', './usr/palm/applications/', a + '/']]
entries += [(a + '/' + f, d, 0o644) for f, d in sorted(app_files.items())]
entries += [('./usr/palm/services/', None, 0), (s + '/', None, 0)]
entries += [(s + '/' + f, d, m) for f, (d, m) in sorted(svc_files.items())]
pkginfo = json.dumps({"app": APP_ID, "id": APP_ID, "loc_name": TITLE, "package_format_version": 2,
                      "services": [SVC_ID], "vendor": VENDOR, "version": VER}, indent=2).encode()
entries += [('./usr/palm/packages/', None, 0), (p + '/', None, 0), (p + '/packageinfo.json', pkginfo, 0o644)]
size_kb = (sum(len(d) for _, d, _ in entries if d) + 1023) // 1024
control = (f"Package: {APP_ID}\nVersion: {VER}\nSection: misc\nPriority: optional\nArchitecture: all\n"
           f"Installed-Size: {size_kb}\nMaintainer: {VENDOR} <noreply@hotboxtv.local>\nDescription: {TITLE}\n"
           f"webOS-Package-Format-Version: 2\nwebOS-Packager-Version: 1.0.0\n").encode()
members = [('debian-binary', b'2.0\n'), ('control.tar.gz', tgz([('./', None, 0), ('./control', control, 0o644)])), ('data.tar.gz', tgz(entries))]
ar = io.BytesIO(); ar.write(b'!<arch>\n')
for name, data in members:
    hdr = f"{name:<16}{now:<12}{0:<6}{0:<6}{'100644':<8}{len(data):<10}`\n".encode()
    assert len(hdr) == 60; ar.write(hdr); ar.write(data)
    if len(data) % 2: ar.write(b'\n')
out = os.path.join(HERE, '..', 'dist', f'{APP_ID}_{VER}_all.ipk')
os.makedirs(os.path.dirname(out), exist_ok=True)
open(out, 'wb').write(ar.getvalue())
print('wrote', os.path.normpath(out), len(ar.getvalue()) // 1024, 'KB')
