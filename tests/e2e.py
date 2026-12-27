#!/usr/bin/env python3
"""Server and payload together, on Linux: made-up packages, pairing, the three download
routes, a connection that keeps dropping, and the doors that must stay shut.
The console's installer is played by a script that reads the URL in ranges."""
import hashlib, http.cookiejar, json, os, re, shutil, signal, socket, ssl, struct, subprocess, sys, tempfile, threading, time, urllib.error, urllib.parse, urllib.request, xmlrpc.client

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
W = tempfile.mkdtemp(prefix="delosps-")
SP, FP, PP = 26490, 26499, 9777
procs, fails = [], []

def check(name, ok, extra=""):
    print(("ok   " if ok else "FAIL ") + name + (f"  {extra}" if extra and not ok else ""))
    if not ok: fails.append(name)

# ---- packages -------------------------------------------------------------
def sfo(d):
    keys, data, idx = b"", b"", b""
    for k, v in sorted(d.items()):
        v = v.encode() + b"\0"
        idx += struct.pack("<HHIII", len(keys), 0x0204, len(v), len(v), len(data))
        keys += k.encode() + b"\0"; data += v
    ko = 20 + len(idx)
    return b"\0PSF" + struct.pack("<IIII", 0x101, ko, ko + len(keys), len(d)) + idx + keys + data

PNG, PIC0, PIC1 = (b"\x89PNG\r\n\x1a\n" + os.urandom(n) for n in (500, 700, 900))
def cnt(cid, ctype, flags, entries, total=0):
    h = bytearray(0x2000); h[:4] = b"\x7fCNT"
    struct.pack_into(">I", h, 0x10, len(entries)); struct.pack_into(">I", h, 0x18, 0x1000)
    h[0x40:0x40 + len(cid)] = cid.encode(); struct.pack_into(">II", h, 0x74, ctype, flags); struct.pack_into(">Q", h, 0x430, total)
    body = b""
    for i, (eid, b) in enumerate(entries):
        struct.pack_into(">IIIIII", h, 0x1000 + i * 32, eid, 0, 0, 0, 0x2000 + len(body), len(b)); body += b
    return bytes(h) + body

games = f"{W}/games"; os.makedirs(games + "/sub")
pad = os.urandom(24_000_000)
def ps4(name, cid, title, cat, ver, ctype=0x1a, flags=0, cut=0):
    e = [(0x1000, sfo({"TITLE": title, "TITLE_ID": cid[7:16], "CATEGORY": cat, "APP_VER": ver, "CONTENT_ID": cid})), (0x1006, PIC1), (0x1200, PNG), (0x1220, PIC0)]
    size = len(cnt(cid, ctype, flags, e)) + len(pad)
    b = cnt(cid, ctype, flags, e, size) + pad
    open(f"{games}/{name}", "wb").write(b[:len(b) - cut])
ps4("game.pkg", "UP0000-CUSA00001_00-TESTGAME00000000", 'Test <b>Game</b> "One"', "gd", "01.00")
ps4("sub/patch.PKG", "UP0000-CUSA00001_00-TESTGAME00000000", 'Test Game', "gp", "01.05", flags=0x60000000)
ps4("cut.pkg", "UP0000-CUSA00002_00-TESTGAME00000000", 'Cut Game', "gd", "01.00", cut=1000)
j = json.dumps({"titleId": "PPSA00003", "contentVersion": "01.000.000", "localizedParameters": {"defaultLanguage": "ja-JP", "ja-JP": {"titleName": "ゲーム"}, "en-US": {"titleName": "Five Game"}}}).encode()
c = cnt("UP0000-PPSA00003_00-TESTGAME00000000", 0x20, 0, [(0x1006, PIC1), (0x2000, j), (0x1200, PNG), (0x1220, PIC0)])
f = bytearray(0x10000); f[:4] = b"\x7fFIH"; struct.pack_into("<Q", f, 0x58, 0x10000 + len(pad))
open(f"{games}/five.pkg", "wb").write(bytes(f) + pad + c)
open(f"{games}/junk.pkg", "wb").write(b"\0" * 5000)
with open(f"{games}/sparse.pkg", "wb") as fh:
    fh.write(cnt("UP0000-CUSA00004_00-TESTGAME00000000", 0x1a, 0, [(0x1000, sfo({"TITLE": "Sparse", "CATEGORY": "gd"}))])); fh.truncate(50_000_000)

brew = f"{W}/brew"; appd = f"{brew}/apps/My App"; os.makedirs(appd + "/sce_sys"); os.makedirs(appd + "/data/ไทย")
ELF = b"\x7fELF\x02\x01\x01" + b"\0" * 11 + struct.pack("<H", 62) + os.urandom(900_000)
open(brew + "/tool.elf", "wb").write(ELF); open(brew + "/same.bin", "wb").write(ELF); open(brew + "/firmware.bin", "wb").write(b"\1" * 900); open(games + "/stray.elf", "wb").write(ELF)
app = {"eboot.elf": ELF, "sce_sys/icon0.png": PNG, "data/big.dat": os.urandom(9_000_000), "data/ไทย/a b&c%.txt": b"hello", "data/empty": b""}
for n, b in app.items(): open(f"{appd}/{n}", "wb").write(b)
os.symlink("/etc/passwd", appd + "/data/link")
shutil.copy(games + "/five.pkg", brew + "/home.pkg")

# ---- a certificate authority of our own -----------------------------------
def sh(*a, **k): subprocess.run(a, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, **k)
sh("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-keyout", f"{W}/ca.key", "-out", f"{W}/ca.pem", "-days", "30", "-subj", "/CN=Test CA", "-addext", "basicConstraints=critical,CA:TRUE", "-addext", "keyUsage=critical,keyCertSign,cRLSign")
sh("openssl", "req", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-keyout", f"{W}/s.key", "-out", f"{W}/s.csr", "-subj", "/CN=localhost")
open(f"{W}/x", "w").write("subjectAltName=DNS:localhost\nauthorityKeyIdentifier=keyid\nsubjectKeyIdentifier=hash\n")
sh("openssl", "x509", "-req", "-in", f"{W}/s.csr", "-CA", f"{W}/ca.pem", "-CAkey", f"{W}/ca.key", "-CAcreateserial", "-days", "30", "-extfile", f"{W}/x", "-out", f"{W}/s.crt")

# ---- build and start ------------------------------------------------------
subprocess.run(["go", "build", "-o", f"{W}/server", "."], cwd=ROOT + "/server", check=True)
def payload(ca, out):
    san = "-fsanitize=address,undefined -fno-sanitize-recover=undefined"
    subprocess.run(["make", "-s", "-W", "main.c", "host", "CA=" + ca, "HOST_FLAGS=" + san], cwd=ROOT + "/payload", check=True)
    shutil.move(ROOT + "/payload/delos-ps-host", out)
payload(f"{W}/ca.pem", f"{W}/ps")

# ---- ROMs, and stand-ins for IGDB, Twitch and the box art site ---
roms = f"{W}/roms"
JPG = b"\xff\xd8\xff" + os.urandom(3000); BOX = b"\x89PNG\r\n\x1a\n" + os.urandom(2000)
romfiles = {"snes/Moon Hopper, The (USA) (Rev 1).sfc": os.urandom(5000), "psx/Night Rails 2 (Europe).cue": b'FILE "Night Rails 2 (Europe) (Track 1).bin" BINARY\r\n  TRACK 01 MODE2/2352\r\nFILE "Night Rails 2 (Europe) (Track 2).bin" BINARY\r\n',
    "psx/Night Rails 2 (Europe) (Track 1).bin": os.urandom(3_000_000), "psx/Night Rails 2 (Europe) (Track 2).bin": os.urandom(700_000),
    "psx/Twin Discs.m3u": b"Twin Discs (Disc 1).chd\nTwin Discs (Disc 2).chd\n", "psx/Twin Discs (Disc 1).chd": os.urandom(9000), "psx/Twin Discs (Disc 2).chd": os.urandom(9000),
    "psx/Broken.cue": b'FILE "gone.bin" BINARY\n', "psx/Sneaky.cue": b'FILE "../snes/x.bin" BINARY\n', "loose/Tiny Cave.nes": os.urandom(400), "loose/what.iso": b"x" * 99, "snes/readme.txt": b"hi"}
for n, b in romfiles.items(): os.makedirs(os.path.dirname(f"{roms}/{n}"), exist_ok=True); open(f"{roms}/{n}", "wb").write(b)
import http.server
asked = {"token": 0, "q": [], "art": [], "ok": True}
class Sites(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def out(self, b, c=200): self.send_response(c); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
    def do_POST(self):
        b = self.rfile.read(int(self.headers["Content-Length"])).decode()
        if self.path == "/token":
            asked["token"] += 1
            return self.out(json.dumps({"access_token": "tok", "expires_in": 5000000}).encode()) if "client_secret=s3cret-value" in b else self.out(b"{}", 403)
        if self.headers.get("Authorization") != "Bearer tok" or self.headers.get("Client-ID") != "cid": return self.out(b"{}", 401)
        asked["q"].append(b)
        hop = {"id": 11, "name": "The Moon Hopper", "summary": "Hop <b>far</b>.", "url": "https://www.igdb.com/games/moon-hopper", "first_release_date": 662688000, "total_rating": 81.6, "cover": {"image_id": "co1"}, "screenshots": [{"image_id": "sc1"}], "genres": [{"name": "Platform"}], "involved_companies": [{"developer": True, "company": {"name": "Maker"}}]}
        rails = [{"id": 21, "name": "Night Rails"}, {"id": 23, "name": "Night Rails 3"}]
        self.out(json.dumps([hop] if "Moon Hopper" in b or "id = 11" in b else rails if "Night Rails" in b else [{"id": 5, "name": "Five Game", "cover": {"image_id": "../../x"}}] if "Five Game" in b else []).encode())
    def do_GET(self):
        p = urllib.parse.unquote(self.path)
        if p.startswith("/img/"): return self.out(JPG)
        asked["art"].append(p)
        if p.endswith("/Night Rails 2 (Europe).png"): return self.out(b"Night Rails 2 (World).png")
        self.out(BOX if p.endswith("/Night Rails 2 (World).png") else b"no", 200 if p.endswith("/Night Rails 2 (World).png") else 404)
import urllib.parse
threading.Thread(target=http.server.ThreadingHTTPServer(("127.0.0.1", 9923), Sites).serve_forever, daemon=True).start()
env = dict(os.environ, DELOSPS_IGDB_URL="http://127.0.0.1:9923", DELOSPS_TWITCH_URL="http://127.0.0.1:9923/token", DELOSPS_IGDB_IMG_URL="http://127.0.0.1:9923/img", DELOSPS_ART_URL="http://127.0.0.1:9923/art", DELOSPS_UPDATE_URL="http://127.0.0.1:1/", DELOSPS_RTORRENT="scgi://127.0.0.1:1", DELOSPS_DOWNLOAD_LAN="1", DELOSPS_NOTIFY_ANY="1", DELOSPS_TELEGRAM_URL="http://127.0.0.1:9928")
def server():
    p = subprocess.Popen([f"{W}/server", "-root", games, "-data", f"{W}/data", "-pass", "secret123", "-listen", f":{SP}", "-tls-cert", f"{W}/s.crt", "-tls-key", f"{W}/s.key"], env=env, stderr=open(f"{W}/server.log", "a"), stdout=subprocess.DEVNULL)
    procs.append(p); return p
srv = server()

# a flaky line in front of the server: every connection dies after a while
flaky = {"after": 3_000_000, "drops": 0}
def pump(a, b, n):
    left = n
    try:
        while (d := a.recv(65536)):
            b.sendall(d)
            if left is not None:
                left -= len(d)
                if left <= 0: flaky["drops"] += 1; break
    except OSError: pass
    for s in (a, b):
        try: s.shutdown(2)
        except OSError: pass
def flaky_loop():
    l = socket.create_server(("127.0.0.1", FP))
    while True:
        a, _ = l.accept(); b = socket.create_connection(("127.0.0.1", SP))
        threading.Thread(target=pump, args=(a, b, None), daemon=True).start()
        threading.Thread(target=pump, args=(b, a, flaky["after"]), daemon=True).start()
threading.Thread(target=flaky_loop, daemon=True).start()

# a server far away: 160 ms there and back, and no connection gets past 2 MB/s, as with the console's buffers
def far_pump(a, b, back):
    q, more = [], threading.Condition()
    def out():
        free = 0
        while True:
            with more:
                while not q: more.wait()
                t, d = q.pop(0)
            t = max(t, free); time.sleep(max(0, t - time.time()))
            if not d: break
            if back: free = t + len(d) / 2e6
            try: b.sendall(d)
            except OSError: break
        for s in (a, b):
            try: s.shutdown(2)
            except OSError: pass
    threading.Thread(target=out, daemon=True).start()
    while True:
        try: d = a.recv(65536)
        except OSError: d = b""
        with more: q.append((time.time() + .08, d)); more.notify()
        if not d: return
        while len(q) > 6: time.sleep(.005)
def far_loop():
    l = socket.create_server(("127.0.0.1", 9927))
    while True:
        a, _ = l.accept(); b = socket.create_connection(("127.0.0.1", SP))
        threading.Thread(target=far_pump, args=(a, b, False), daemon=True).start(); threading.Thread(target=far_pump, args=(b, a, True), daemon=True).start()
threading.Thread(target=far_loop, daemon=True).start()

hook = f"{W}/hook.py"
open(hook, "w").write(f'''#!/usr/bin/env python3
import hashlib, re, ssl, sys, urllib.request
u = sys.argv[1]; ctx = ssl.create_default_context(cafile="{W}/ca.pem")
def get(r, m="GET"):
    q = urllib.request.Request(u, method=m, headers={{"Range": r}} if r else {{}})
    return urllib.request.urlopen(q, timeout=60, context=ctx if u.startswith("https") else None)
n = int(get(None, "HEAD").headers["Content-Length"]); h = hashlib.sha256(); step = 9_000_000
first = get("bytes=0-65535").read()
for a in range(0, n, step):
    r = get(f"bytes={{a}}-{{min(a+step,n)-1}}"); assert r.status == 206, r.status; h.update(r.read())
open("{W}/got", "w").write(u.split("//")[0] + " " + str(n) + " " + h.hexdigest())
''')
os.chmod(hook, 0o755)
for d in ("host", "data", "usb"): shutil.rmtree(f"/tmp/delos-ps-{d}", ignore_errors=True)
for d in ("data", "usb"): os.makedirs(f"/tmp/delos-ps-{d}")
def on_console(tid, meta, body):
    os.makedirs(f"/tmp/delos-ps-data/app/{tid}"); os.makedirs(f"/tmp/delos-ps-data/appmeta/{tid}")
    open(f"/tmp/delos-ps-data/app/{tid}/app.pkg", "w").close(); open(f"/tmp/delos-ps-data/appmeta/{tid}/{meta}", "wb").write(body)
on_console("CUSA00001", "param.sfo", sfo({"APP_VER": "01.00", "TITLE": "x", "VERSION": "01.02"})); on_console("PPSA00009", "param.json", b'{"titleId":"PPSA00009", "contentVersion" : "01.002.003<script>"}')
os.makedirs("/tmp/delos-ps-data/app/CUSA99999"); on_console("CUSA00077", "param.sfo", b"\0PSF" + b"\xff" * 60)
loaded = []
def loader():
    l = socket.create_server(("127.0.0.1", 9921))
    while True:
        c, _ = l.accept(); d = b""
        while (x := c.recv(65536)): d += x
        loaded.append(d); c.sendall(b"hello from the payload\n"); c.close()
threading.Thread(target=loader, daemon=True).start()
psenv = dict(os.environ, ELF_PORT="9921", INSTALL_HOOK=hook, ASAN_OPTIONS="detect_leaks=0")
def start_ps():
    p = subprocess.Popen([f"{W}/ps"], env=psenv, stdout=open(f"{W}/ps.log", "a"), stderr=subprocess.STDOUT); procs.append(p); return p
ps = start_ps()

# ---- helpers --------------------------------------------------------------
jar = http.cookiejar.CookieJar(); web = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
def req(op, url, body=None, method=None, headers={}):
    q = urllib.request.Request(url, data=body.encode() if isinstance(body, str) else body, method=method, headers=headers)
    try: r = op.open(q, timeout=60); return r.status, r.read(), r.headers
    except urllib.error.HTTPError as e: return e.code, e.read(), e.headers
def S(path, body=None, method=None, op=web, headers={}):
    c, b, _ = req(op, f"http://127.0.0.1:{SP}{path}", None if body is None else json.dumps(body), method, headers)
    return c, (json.loads(b) if b[:1] in b"{[" and b else b)
plain = urllib.request.build_opener()
def P(path, body=None, headers={"X-Delos": "1"}):
    c, b, _ = req(plain, f"http://127.0.0.1:{PP}{path}", body, headers=headers if body is not None else {})
    return c, b.decode()
for _ in range(100):
    try: P("/api/state"); S("/api/me"); break
    except OSError: time.sleep(.1)
time.sleep(1)

try:
    # ---- server ---
    check("library needs a sign-in", S("/api/library")[0] == 401)
    check("wrong password", S("/api/login", {"username": "admin", "password": "no"})[0] == 401)
    check("sign in", S("/api/login", {"username": "admin", "password": "secret123"})[0] == 200)
    lib = S("/api/library")[1]; it = {i["file"]: i for i in lib["items"]}
    g, p5 = it["game.pkg"], it["five.pkg"]
    check("PS4 game read", (g["title"], g["title_id"], g["kind"], g["platform"], g["version"]) == ('Test <b>Game</b> "One"', "CUSA00001", "game", "PS4", "01.00"), g)
    check("PS4 update read", it["sub/patch.PKG"]["kind"] == "patch" and it["sub/patch.PKG"]["version"] == "01.05")
    check("PS5 game read", (p5["title"], p5["title_id"], p5["platform"]) == ("Five Game", "PPSA00003", "PS5"), p5)
    check("half files are flagged", it["cut.pkg"].get("warning") == "incomplete" and it["sparse.pkg"].get("warning") == "sparse")
    check("junk is skipped, with a reason", S("/api/admin/libraries")[1]["skipped"][0]["file"] == "junk.pkg")
    check("cover", req(web, f"http://127.0.0.1:{SP}/api/icon/{p5['id']}")[1] == PNG)
    pic = lambda i, op=web: req(op, f"http://127.0.0.1:{SP}/api/pic/{i['id']}")
    check("backgrounds: PS4 pic1, PS5 pic0, or none", pic(g)[1] == PIC1 and pic(p5)[1] == PIC0 and pic(it["sparse.pkg"])[0] == 404 and g["has_pic"] and not it["sparse.pkg"]["has_pic"])
    S("/api/admin/settings", {"backgrounds": False}); check("backgrounds can be switched off", not any(i["has_pic"] for i in S("/api/library")[1]["items"])); S("/api/admin/settings", {"backgrounds": True})
    check("https on the same port", urllib.request.urlopen(f"https://localhost:{SP}/", context=ssl.create_default_context(cafile=f"{W}/ca.pem")).status == 200)

    # ---- pairing ---
    check("payload refuses a post without its header", P("/api/config", "server=http://x", {})[0] == 403)
    check("payload refuses other host names", req(plain, f"http://127.0.0.1:{PP}/api/state", headers={"Host": "evil.example"})[0] == 403)
    check("payload refuses a bad address", P("/api/config", "server=ftp://x")[0] == 400)
    P("/api/config", f"server=https://localhost:{SP}&tls_verify=1")
    c, code = P("/api/pair/start", "name=Living+room")
    check("pairing code over checked https", c == 200 and re.fullmatch(r"\d{6}", code), code)
    check("waiting", P("/api/pair/poll", "")[0] == 202)
    check("wrong code", S("/api/devices", {"code": "000000" if code != "000000" else "111111"})[0] == 400)
    check("right code", S("/api/devices", {"code": code})[1].get("name") == "Living room")
    check("paired", P("/api/pair/poll", "")[0] == 200)
    check("a code works once", S("/api/devices", {"code": code})[0] == 400)
    check("library through the payload", len(json.loads(P("/api/library")[1])["items"]) == len(lib["items"]))
    st = P("/api/state")[1]; key = re.search("key=(ps_.*)", open("/tmp/delos-ps-host/config.txt").read())[1]
    check("the key is not shown", key not in st and json.loads(st)["has_key"])
    check("the key file is private", os.stat("/tmp/delos-ps-host/config.txt").st_mode & 0o77 == 0)
    B = {"Authorization": "Bearer " + key}
    check("a console is no admin", S("/api/admin/users", op=plain, headers=B)[0] == 401 and S("/api/torrents", op=plain, headers=B)[0] == 401)

    # ---- installing ---
    want = hashlib.sha256(open(f"{games}/game.pkg", "rb").read()).hexdigest()
    def install(route, item=g, wait=90):
        if os.path.exists(f"{W}/got"): os.remove(f"{W}/got")
        c, b = P("/api/install", f"id={item['id']}&route={route}")
        for _ in range(wait * 10):
            if c != 200 or os.path.exists(f"{W}/got") and os.path.getsize(f"{W}/got"): break
            time.sleep(.1)
        return c, b, open(f"{W}/got").read().split() if os.path.exists(f"{W}/got") else None
    for route, scheme in (("http", "http:"), ("https", "https:"), ("proxy", "http:")):
        c, b, got = install(route)
        check(f"install by {route}: every byte right", got and got[0] == scheme and got[2] == want, (c, b, got))
    t = S("/api/transfers")[1]["transfers"]
    check("progress is complete", len(t) == 3 and all(x["got"] == x["size"] for x in t), t)
    time.sleep(.3); h = S("/api/history")[1]["history"]
    check("history", len(h) == 3 and all(x["finished"] and x["console"] == "Living room" for x in h), h)
    P("/api/config", f"server=https://localhost:{FP}"); flaky["after"] = 400_000
    c, b, got = install("proxy")
    check("proxy survives a dropping line", got and got[2] == want and flaky["drops"] >= 4, (c, b, got, flaky))
    P("/api/config", f"server=https://localhost:{SP}")

    took = {}
    for scheme in ("http", "https"):
        P("/api/config", f"server={scheme}://localhost:9927")
        for n in (1, 8, 32):
            P("/api/config", f"lines={n}"); t0 = time.time(); c, b, got = install("proxy"); took[scheme, n] = round(time.time() - t0, 1)
            check(f"far away, {scheme}, {n} connections: every byte right", got and got[2] == want, (c, b, got))
        check(f"far away, {scheme}: more connections, more speed", took[scheme, 8] * 2 < took[scheme, 1] and took[scheme, 32] < took[scheme, 8] + 1, took)
    print("     seconds for 24 MB from far away:", took)
    check("the number of connections is checked", P("/api/config", "lines=99")[0] == 400 and json.loads(P("/api/state")[1])["lines"] == 32)
    P("/api/config", f"server=https://localhost:{SP}&lines=16")

    # ---- cancelling ---
    lk = req(plain, f"http://127.0.0.1:{SP}/api/link", f"id={g['id']}&route=http", headers={**B, "Content-Type": "application/x-www-form-urlencoded"})[1].decode().split("\n")[0]
    cs = socket.create_connection(("127.0.0.1", SP)); cs.sendall(f"GET {lk} HTTP/1.0\r\n\r\n".encode()); n = len(cs.recv(65536)); time.sleep(.5)
    kx = next(x["key"] for x in json.loads(P("/api/transfers")[1])["transfers"] if x["open"])
    check("cancel from the console's page", P("/api/cancel", f"key={kx}")[0] == 200 and P("/api/cancel", "key=00")[0] == 404)
    cs.settimeout(10)
    try:
        while (d := cs.recv(1 << 20)): n += len(d)
    except ConnectionError: pass
    check("a cancelled download stops, its link is dead, it leaves the list", n < g["size"] and req(plain, f"http://127.0.0.1:{SP}{lk}")[0] == 410 and kx not in P("/api/transfers")[1], n)
    check("the history says so", S("/api/history")[1]["history"][0].get("cancelled") is True)

    # ---- homebrew ---
    check("payloads outside a homebrew library are left alone", not any(i["file"] == "stray.elf" for i in S("/api/library")[1]["items"]))
    S("/api/admin/libraries", {"name": "Homebrew", "path": brew})
    check("not even listed before it is marked", [i["file"] for i in S("/api/library")[1]["items"] if i["library"] != g["library"]] == ["home.pkg"])
    hid = next(l["id"] for l in S("/api/admin/libraries")[1]["libraries"] if l["name"] == "Homebrew"); S("/api/admin/libraries/" + hid, {"type": "homebrew"})
    hb = {i["file"]: i for i in S("/api/library")[1]["items"] if i.get("homebrew")}
    check("homebrew is found", {k: v["kind"] for k, v in hb.items()} == {"home.pkg": "game", "tool.elf": "payload", "same.bin": "payload", "apps/My App": "app"}, hb)
    a = hb["apps/My App"]
    check("an app folder has its size and icon", a["size"] == sum(map(len, app.values())) and req(web, f"http://127.0.0.1:{SP}/api/icon/{a['id']}")[1] == PNG, a)
    check("a .bin that is no payload is skipped", any(x["file"] == "firmware.bin" for x in S("/api/admin/libraries")[1]["skipped"]))
    c, b = P("/api/run", f"id={hb['tool.elf']['id']}"); time.sleep(.5)
    check("a payload reaches the ELF loader whole", c == 200 and loaded == [ELF], b)
    check("what it prints is in the log", "hello from the payload" in P("/api/log")[1])
    check("a game can't be run, a payload can't be installed", P("/api/run", f"id={g['id']}")[0] == 502 and P("/api/install", f"id={hb['tool.elf']['id']}&route=proxy")[0] == 502 and len(loaded) == 1)
    dest = "/tmp/delos-ps-data/homebrew/My App"; os.makedirs(dest); open(dest + "/save.dat", "w").write("mine")
    def copy(i, n=600):
        r = P("/api/copy", f"id={i}")
        for _ in range(n):
            j = json.loads(P("/api/copy")[1])
            if not j["busy"]: break
            time.sleep(.1)
        return r, j
    P("/api/config", f"server=https://localhost:{FP}"); d0 = flaky["drops"]; flaky["after"] = 700_000
    r, j = copy(a["id"]); P("/api/config", f"server=https://localhost:{SP}")
    got = {n: open(f"{dest}/{n}", "rb").read() if os.path.exists(f"{dest}/{n}") else None for n in app}
    check("an app folder is copied whole, over a dropping line", got == app and j["error"] == "" and flaky["drops"] > d0, (r, j))
    check("links are not copied, other files stay", not os.path.lexists(dest + "/data/link") and open(dest + "/save.dat").read() == "mine" and not [f for _, _, fs in os.walk(dest) for f in fs if f.endswith(".part")])
    x = next(x for x in S("/api/history")[1]["history"] if x["kind"] == "app"); check("the copy is in the history as finished", x["finished"] > 0)
    open(appd + "/data/empty", "w").write("new"); S("/api/admin/rescan", {}); before = os.stat(dest + "/data/big.dat").st_ino
    r, j = copy(a["id"]); check("copying again only fetches what changed", open(dest + "/data/empty").read() == "new" and os.stat(dest + "/data/big.dat").st_ino == before and j["done"] == j["total"], j)
    kd = f"http://127.0.0.1:{SP}"; lk = req(plain, kd + "/api/link", f"id={a['id']}&route=copy", headers={**B, "Content-Type": "application/x-www-form-urlencoded"})[1].decode().split("\n")[0].rsplit("/", 1)[0]
    check("only listed files are served", all(req(plain, f"{kd}{lk}/file?p={p}")[0] == 404 for p in ("data/link", "../tool.elf", "/etc/passwd", "data")))

    # a hostile server's file list
    class Evil(http.server.BaseHTTPRequestHandler):
        def log_message(self, *a): pass
        def out(self, b): self.send_response(200); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
        def do_POST(self): self.out(b"/dl/x/files\nMy App\nMy App\n")
        def do_GET(self): self.out(b"3 1 ok.txt\n4 1 ../../evil.txt\n" if self.path.endswith("files") else b"evil")
    ev = http.server.ThreadingHTTPServer(("127.0.0.1", 9922), Evil); threading.Thread(target=ev.serve_forever, daemon=True).start()
    P("/api/config", "server=http://127.0.0.1:9922"); r, j = copy(a["id"]); P("/api/config", f"server=https://localhost:{SP}")
    check("a path out of the folder is refused before anything is written", "won't write" in j["error"] and not os.path.exists("/tmp/delos-ps-data/evil.txt") and not os.path.exists(dest + "/ok.txt"), j)

    # ---- ROMs ---
    S("/api/admin/libraries", {"name": "Retro", "path": roms, "type": "roms"})
    rl = lambda: {i["file"]: i for i in S("/api/library")[1]["items"] if i["kind"] == "rom"}
    R = rl(); hop, rails, twin = R["snes/Moon Hopper, The (USA) (Rev 1).sfc"], R["psx/Night Rails 2 (Europe).cue"], R["psx/Twin Discs.m3u"]
    check("ROMs are found, tracks and discs with their game", len(R) == 4 and R["loose/Tiny Cave.nes"]["platform"] == "NES", list(R))
    check("names are tidied", (hop["title"], hop["version"], hop["platform"]) == ("The Moon Hopper", "USA, Rev 1", "SNES"), hop)
    sk = {x["file"]: x["reason"] for x in S("/api/admin/libraries")[1]["skipped"]}
    check("what can't be used says why", "missing" in sk["psx/Broken.cue"] and "another folder" in sk["psx/Sneaky.cue"] and "which system" in sk["loose/what.iso"], sk)
    def settle():
        time.sleep(.5)
        for _ in range(100):
            if not S("/api/admin/meta")[1]["left"]: return
            time.sleep(.1)
    settle(); R = rl()
    check("box art without a key, following the site's pointers", R[rails["file"]]["has_icon"] and req(web, f"http://127.0.0.1:{SP}/api/icon/{rails['id']}")[1] == BOX and not R[hop["file"]]["has_icon"])
    S("/api/admin/settings", {"igdbId": "cid", "igdbSecret": "wrong"}); settle()
    check("a wrong key is said plainly", "check the Client ID" in S("/api/admin/meta")[1]["error"], S("/api/admin/meta")[1])
    r = S("/api/admin/settings", {"igdbSecret": "s3cret-value"})[1]; settle()
    check("the secret never comes back", "s3cret" not in json.dumps(r) + json.dumps(S("/api/admin/settings")[1]) and r["igdbSet"])
    m1 = S("/api/meta/" + hop["id"])[1]; R = rl()
    check("IGDB fills a game in", (m1["name"], m1["year"], m1["genres"], m1["maker"], m1["score"]) == ("The Moon Hopper", 1991, ["Platform"], "Maker", 82) and R[hop["file"]]["year"] == 1991, m1)
    check("its cover and background", all(req(web, f"http://127.0.0.1:{SP}/api/{x}/{hop['id']}")[1] == JPG for x in ("icon", "pic")))
    check("part 2 is not taken for part 1 or 3", S("/api/meta/" + rails["id"])[1]["igdb"] == 0)
    check("a package keeps its own cover, a strange picture name is not asked for", S("/api/meta/" + p5["id"])[1]["igdb"] == 5 and req(web, f"http://127.0.0.1:{SP}/api/icon/{p5['id']}")[1] == PNG)
    check("searched on the right system", any("platforms = (19,58)" in q for q in asked["q"]))
    n = len(asked["q"]); S("/api/admin/rescan", {}); settle(); check("nothing is asked for twice", len(asked["q"]) == n)
    check("an admin can correct a match", S("/api/admin/meta/" + rails["id"], {"igdb": 11})[0] == 200 and S("/api/meta/" + rails["id"])[1]["fixed"])
    check("a console can't", S("/api/admin/meta/" + rails["id"], {"igdb": 0}, op=plain, headers=B)[0] == 401)

    def wait_copy(n=600):
        for _ in range(n):
            j = json.loads(P("/api/copy")[1])
            if not j["busy"]: return j
            time.sleep(.1)
    D = "/tmp/delos-ps-data"
    fo = lambda p: P("/api/folders", "p=" + urllib.parse.quote(p))
    check("folders can be looked through", json.loads(fo("")[1])["folders"] == [D, "/tmp/delos-ps-usb"] and "homebrew" in json.loads(fo(D)[1])["folders"])
    check("but only on the drives", all(fo(p)[0] == 400 for p in ("/etc", D + "/../x", "/", "/tmp/delos-ps-database", "/tmp/delos-ps-host")))
    f0 = json.loads(P("/api/copy")[1])["finished"]
    for i, d in ((hop, D + "/roms/snes"), (rails, "/tmp/delos-ps-usb/my games/psx"), (twin, D + "/roms/psx")): P("/api/copy", f"id={i['id']}&dir=" + urllib.parse.quote(d))
    j = wait_copy()
    same = lambda src, dst: open(f"{roms}/{src}", "rb").read() == open(dst, "rb").read() if os.path.exists(dst) else False
    check("three ROMs queue up and land where they were sent", j["finished"] == f0 + 3 and j["error"] == "" and same(hop["file"], D + "/roms/" + hop["file"]) and same("psx/Night Rails 2 (Europe) (Track 2).bin", "/tmp/delos-ps-usb/my games/psx/Night Rails 2 (Europe) (Track 2).bin") and sorted(os.listdir(D + "/roms/psx")) == ["Twin Discs (Disc 1).chd", "Twin Discs (Disc 2).chd", "Twin Discs.m3u"], j)
    check("a folder off the drives is refused", P("/api/copy", f"id={hop['id']}&dir=/etc/x")[0] == 400 and P("/api/copy", f"id={hop['id']}")[0] == 400)
    open(D + "/roms/" + hop["file"], "wb").write(b"mine")
    P("/api/copy", f"id={hop['id']}&dir={D}/roms/snes"); j = wait_copy()
    check("a different file there is not overwritten unasked", "already there" in j["error"] and open(D + "/roms/" + hop["file"], "rb").read() == b"mine", j)
    P("/api/copy", f"id={hop['id']}&dir={D}/roms/snes&replace=1"); j = wait_copy()
    check("but is when told to", j["error"] == "" and same(hop["file"], D + "/roms/" + hop["file"]))

    # the server restarts in the middle of an install
    tok = req(plain, f"http://127.0.0.1:{SP}/api/link", f"id={g['id']}&route=proxy", headers={**B, "Content-Type": "application/x-www-form-urlencoded"})[1].decode().split("\n")[0]
    srv.send_signal(signal.SIGTERM); srv.wait(); srv = server()
    for _ in range(50):
        try: S("/api/me"); break
        except OSError: time.sleep(.1)
    time.sleep(1)
    check("links outlive a restart", req(plain, f"http://127.0.0.1:{SP}{tok}", headers={"Range": "bytes=5-9"})[0] == 206)
    check("a changed link is refused", req(plain, f"http://127.0.0.1:{SP}{tok.replace('.proxy.', '.http.')}")[0] == 403)
    check("the proxy is not open", P("/p/" + "0" * 32 + tok)[0] == 403)

    # ---- downloads over http, and browsers that send them ---
    big = os.urandom(6_000_000); seen = {"cookie": [], "ref": [], "ua": [], "ranges": [], "cuts": 2, "etag": '"one"', "rt": []}
    slow = threading.Event(); extra = {}
    class Files(http.server.BaseHTTPRequestHandler):
        def log_message(self, *a): pass
        def do_GET(self):
            p = self.path.split("?")[0]; h = self.headers; seen["ranges"].append((p, h.get("Range"), h.get("If-Range")))
            def out(b, c=200, **k):
                self.send_response(c)
                for a, v in k.items(): self.send_header(a.replace("_", "-"), v)
                self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
            if p == "/login": return out(b"<html>sign in</html>", Content_Type="text/html")
            if p == "/gone": return out(b"", 404)
            if p == "/hop": return out(b"", 302, Location="http://localhost:9924/get")
            if p == "/get":
                seen["cookie"].append(h.get("Cookie")); seen["ref"].append(h.get("Referer")); seen["ua"].append(h.get("User-Agent"))
                return out(b"R" * 500, Content_Disposition="attachment; filename=\"../../Tiny: Cave 2 (World).nes\"")
            if p == "/t.torrent": return out(b"d4:infod4:name1:aee", Content_Type="application/x-bittorrent")
            if p == "/plain.zip": return out(b"Z" * 1000)
            if p in extra: return out(extra[p])
            start = int(h["Range"][6:-1]) if h.get("Range") and h.get("If-Range", seen["etag"]) == seen["etag"] else 0
            self.send_response(206 if start else 200); self.send_header("ETag", seen["etag"])
            if start: self.send_header("Content-Range", f"bytes {start}-{len(big) - 1}/{len(big)}")
            self.send_header("Content-Length", str(len(big) - start)); self.end_headers()
            if p == "/slow.pkg":
                self.wfile.write(big[start:start + 1_000_000]); self.wfile.flush(); slow.wait(20); 
                try: self.wfile.write(big[start + 1_000_000:])
                except OSError: pass
                return
            if seen["cuts"] and p == "/big.pkg": seen["cuts"] -= 1; self.wfile.write(big[start:start + 2_000_000]); self.connection.shutdown(2); return
            self.wfile.write(big[start:])
    threading.Thread(target=http.server.ThreadingHTTPServer(("127.0.0.1", 9924), Files).serve_forever, daemon=True).start()
    F = "http://127.0.0.1:9924"; dl = f"{W}/dl"; os.makedirs(dl + "/Famicom")
    S("/api/admin/libraries", {"name": "In", "path": dl, "type": "roms"}); ls = {l["name"]: l["id"] for l in S("/api/library")[1]["libraries"]}
    def D(url, op=web, headers={}, **k): return S("/api/downloads", dict(url=url, **k), op=op, headers=headers)
    def one(id): return next((x for x in S("/api/downloads")[1]["downloads"] if x["id"] == id), {})
    def until(id, *st, secs=30):
        for _ in range(secs * 10):
            x = one(id)
            if x.get("state") in st: return x
            time.sleep(.1)
        return x
    c, a = D(F + "/big.pkg?key=secret", library=ls["In"], folder="snes/Hacks"); x = until(a["id"], "done", "failed")
    check("downloads: a file that keeps breaking off is resumed", x["state"] == "done" and open(dl + "/snes/Hacks/big.pkg", "rb").read() == big and ("/big.pkg", "bytes=2000000-", '"one"') in seen["ranges"], (x, seen["ranges"]))
    check("downloads: the list has no whole links and no leftovers", "secret" not in json.dumps(S("/api/downloads")[1]) and os.listdir(dl + "/snes/Hacks") == ["big.pkg"])
    ck = [{"name": "sid", "value": "42", "domain": "localhost", "hostOnly": True, "path": "/"}, {"name": "other", "value": "9", "domain": "example.com", "path": "/"}]
    c, a = D(F + "/hop", library=ls["In"], folder="nes", page="https://site.example/x", agent="Test/1", cookies=ck); x = until(a["id"], "done", "failed")
    check("downloads: cookies go to their own site only, with page and browser", (seen["cookie"], seen["ref"], seen["ua"]) == (["sid=42"], ["https://site.example/x"], ["Test/1"]), seen["cookie"])
    check("downloads: the site's name is made safe", x["name"] == "Tiny_ Cave 2 (World).nes" and os.path.isfile(dl + "/nes/Tiny_ Cave 2 (World).nes"), x)
    check("downloads: cookies are forgotten afterwards", "sid" not in open(f"{W}/data/downloads.json").read())
    for _ in range(50):
        r = [i for i in S("/api/library")[1]["items"] if i["library"] == ls["In"]]
        if r: break
        time.sleep(.1)
    check("downloads: what came in is in the library", [i["title"] for i in r if i["platform"] == "NES"] == ["Tiny_ Cave 2"], r)
    for u, w in (("/login", "web page"), ("/gone", "404")):
        c, a = D(F + u, library=ls["In"]); x = until(a["id"], "failed", "done"); check(f"downloads: {w} is a plain failure", x["state"] == "failed" and w in x["note"], x)
    S("/api/downloads/" + a["id"], {"action": "resume", "url": F + "/plain.zip"}); check("downloads: a new link takes over", until(a["id"], "done", "failed")["state"] == "done")
    c, a = D(F + "/plain.zip", library=ls["In"]); check("downloads: the same file isn't fetched twice", "already" in until(a["id"], "done", "failed")["note"])
    open(dl + "/plain.zip", "wb").write(b"mine"); c, a = D(F + "/plain.zip", library=ls["In"]); x = until(a["id"], "done", "failed"); check("downloads: nothing is written over", x["name"] == "plain (2).zip" and open(dl + "/plain.zip").read() == "mine", x)
    check("downloads: bad asks", [D(u, library=l, folder=f)[0] for u, l, f in ((F + "/a", ls["In"], "../x"), ("file:///etc/passwd", ls["In"], ""), ("ftp://a/b", ls["In"], ""), (F + "/a", "nope", ""), (F + "/what.zip", "", ""))] == [400] * 5)
    c, a = D(F + "/Some%20Game.nes"); check("downloads: the library is found by the name", c == 200 and (a["library"], a["folder"]) in (("In", "Famicom"), ("In", "nes"), ("Retro", "nes")), a); S("/api/downloads/" + a["id"], {"action": "remove"})
    c, a = D(F + "/slow.pkg", library=ls["In"], folder="s")
    for _ in range(100):
        if one(a["id"])["done"] >= 1_000_000: break
        time.sleep(.1)
    S("/api/downloads/" + a["id"], {"action": "pause"}); time.sleep(.5); x = one(a["id"]); part = [f for f in os.listdir(dl + "/s") if f.endswith(".part")]
    check("downloads: pause keeps the part", x["state"] == "paused" and len(part) == 1 and os.path.getsize(f"{dl}/s/{part[0]}") == 1_000_000, x)
    seen["etag"] = '"two"'; slow.set(); S("/api/downloads/" + a["id"], {"action": "resume"}); x = until(a["id"], "done", "failed")
    check("downloads: a file that changed meanwhile starts over", x["state"] == "done" and open(dl + "/s/slow.pkg", "rb").read() == big, x)
    slow.clear(); c, a = D(F + "/slow.pkg", library=ls["In"], folder="r"); time.sleep(1.5); S("/api/downloads/" + a["id"], {"action": "remove"}); time.sleep(.5); check("downloads: remove takes the part along", os.listdir(dl + "/r") == [] and not one(a["id"]))
    def rtd():
        k = socket.socket(); k.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); k.bind(("127.0.0.1", 9926)); k.listen()
        while True:
            c, _ = k.accept(); c.settimeout(1); b = b""
            try:
                while b"</methodCall>" not in b: b += c.recv(65536)
            except OSError: pass
            seen["rt"].append(b); r = xmlrpc.client.dumps((seen.get("tor", []) if b"d.multicall2" in b else 0,), methodresponse=True).encode()
            c.sendall(b"Status: 200 OK\r\nContent-Type: text/xml\r\nContent-Length: " + str(len(r)).encode() + b"\r\n\r\n" + r); c.close()
    threading.Thread(target=rtd, daemon=True).start(); S("/api/admin/settings", {"rtorrent": "scgi://127.0.0.1:9926"})
    c, a = D(F + "/t.torrent", library=ls["In"], folder="tt"); x = until(a["id"], "done", "failed")
    check("downloads: a .torrent goes to rtorrent", x["note"] == "handed to rtorrent" and any(b"load.raw_start" in b and f"{dl}/tt".encode() in b for b in seen["rt"]), (x, seen["rt"]))
    c, a = D("magnet:?xt=urn:btih:" + "a" * 40, library=ls["In"]); check("downloads: so does a magnet link", c == 200 and a["torrent"] and any(b"magnet:?xt" in b for b in seen["rt"]), a); S("/api/admin/settings", {"rtorrent": ""})
    # A browser pairs like a console, for the downloads alone.
    pf = lambda p, b: req(plain, f"http://127.0.0.1:{SP}{p}", b, headers={"Content-Type": "application/x-www-form-urlencoded"})
    sec, code = pf("/api/pair/start", "kind=browser&name=Chrome")[1].decode().split()
    check("browser: a console's form doesn't take its code", S("/api/devices", {"code": code})[0] == 400 and S("/api/devices", {"code": code, "kind": "browser"})[0] == 200)
    bk = pf("/api/pair/poll", "secret=" + sec)[1].decode().strip(); BH = {"Authorization": "Bearer " + bk}
    t = S("/api/downloads/targets", op=plain, headers=BH); check("browser: sees where it can send", t[0] == 200 and "pkg" in t[1]["auto"] and hid not in [l["id"] for l in t[1]["libraries"]], t)
    check("browser: its key opens nothing else", [S(p, op=plain, headers=BH)[0] for p in ("/api/library", "/api/devices", "/api/torrents", "/api/admin/settings", "/api/history")] == [401] * 5 and S("/api/devices", {"code": "1"}, op=plain, headers=BH)[0] == 401)
    check("browser: a console's key can't add downloads", S("/api/downloads", op=plain, headers=B)[0] == 401)
    check("browser: a changed prefix is no key", S("/api/library", op=plain, headers={"Authorization": "Bearer ps_" + bk[3:]})[0] == 401)
    check("browser: not into homebrew", D(F + "/x.elf", op=plain, headers=BH, library=hid)[0] == 403)
    c, a = D(F + "/plain.zip", op=plain, headers=BH, library=ls["In"], folder="b"); check("browser: sends a link", until(a["id"], "done", "failed")["state"] == "done")
    c, b, h = req(plain, f"http://127.0.0.1:{SP}/delos-ps.user.js"); check("userscript: has the server's address, and no key", f"'http://127.0.0.1:{SP}'".encode() in b and b"__" not in b.replace(b"__proto__", b"") and "javascript" in h["Content-Type"])
    check("userscript: a made-up host is refused", req(plain, f"http://127.0.0.1:{SP}/delos-ps.user.js", headers={"Host": "a';alert(1)//"})[0] in (400, 404))

    # ---- archives, the bin, checks, messages ---
    import base64, binascii, io, zipfile
    msgs = []
    class Chat(http.server.BaseHTTPRequestHandler):
        def log_message(self, *a): pass
        def do_POST(self):
            msgs.append((self.path, json.loads(self.rfile.read(int(self.headers["Content-Length"]))))); self.send_response(204 if "hook" in self.path else 200); self.send_header("Content-Length", "0"); self.end_headers()
    threading.Thread(target=http.server.ThreadingHTTPServer(("127.0.0.1", 9928), Chat).serve_forever, daemon=True).start()
    def said(t, secs=10):
        for _ in range(secs * 10):
            if any(t in json.dumps(m[1], ensure_ascii=False) for m in msgs): return True
            time.sleep(.1)
        return False
    check("notify: nothing set up is said plainly", S("/api/admin/notify/test", {})[0] == 400)
    bot = "123456:" + "A" * 35
    c, v = S("/api/admin/settings", {"discordHook": "http://127.0.0.1:9928/hook/key9", "telegramToken": bot, "telegramChat": "-1001"})
    check("notify: the keys never come back", c == 200 and v["discordSet"] and v["telegramSet"] and "key9" not in json.dumps(v) + json.dumps(S("/api/admin/settings")[1]) and bot not in json.dumps(v), v)
    check("notify: a test reaches both", S("/api/admin/notify/test", {})[0] == 200 and {m[0] for m in msgs} == {"/hook/key9", f"/bot{bot}/sendMessage"} and msgs[0][1]["allowed_mentions"] == {"parse": []}, msgs)
    check("notify: bad keys are refused", S("/api/admin/settings", {"telegramToken": "nope"})[0] == 400 and S("/api/admin/settings", {"trashDays": 999})[0] == 400)
    S("/api/admin/settings", {"rtorrent": "off"}); ud = f"{W}/un"; os.makedirs(ud); S("/api/admin/libraries", {"name": "Un", "path": ud, "type": ""}); U = next(l["id"] for l in S("/api/library")[1]["libraries"] if l["name"] == "Un")
    def sealed(image, bad=False):
        cid = "UP0000-CUSA00055_00-TESTGAME00000000"; b = bytearray(cnt(cid, 0x1a, 0, [(0x1000, sfo({"TITLE": "Sealed", "TITLE_ID": "CUSA00055", "CATEGORY": "gd", "APP_VER": "01.00"}))]))
        struct.pack_into(">QQ", b, 0x20, 0x2000, len(b) - 0x2000); b[0x160:0x180] = hashlib.sha256(b[0x2000:]).digest()
        struct.pack_into(">QQ", b, 0x410, len(b), len(image)); struct.pack_into(">Q", b, 0x430, len(b) + len(image)); b[0x440:0x460] = hashlib.sha256(image).digest()
        return bytes(b) + (image[:-1] + bytes([image[-1] ^ 1]) if bad else image)
    good, bad = sealed(os.urandom(900_000)), sealed(os.urandom(900_000), True)
    def zipped(files, damage=False):
        z = io.BytesIO()
        with zipfile.ZipFile(z, "w") as f:
            for n, b in files: f.writestr(n, b)
        b = bytearray(z.getvalue())
        if damage: b[len(b) // 2] ^= 255
        return bytes(b)
    def jobs(name, secs=15):
        for _ in range(secs * 10):
            j = [x for x in S("/api/admin/unpack")[1]["jobs"] if x["name"] == name and x["state"] in ("done", "failed")]
            if j: return j[0]
            time.sleep(.1)
        return S("/api/admin/unpack")[1]
    extra["/one.zip"] = zipped([("good.pkg", good)]); extra["/many.zip"] = zipped([("Game/good.pkg", good), ("read:me.txt", b"hi")]); extra["/slip.zip"] = zipped([("../../out.pkg", good)]); extra["/torn.zip"] = zipped([("t.pkg", good)], True)
    for n in ("one", "many", "slip", "torn"): D(F + f"/{n}.zip", library=U, folder=n)
    j = {n: jobs(n + ".zip") for n in ("one", "many", "slip", "torn")}
    check("unpack: one file goes beside its archive", j["one"]["state"] == "done" and sorted(os.listdir(ud + "/one")) == ["good.pkg", "one.zip"] and open(ud + "/one/good.pkg", "rb").read() == good, j["one"])
    check("unpack: several get a folder", sorted(os.listdir(ud + "/many")) == ["many", "many.zip"] and sorted(os.listdir(ud + "/many/many")) == ["Game", "read_me.txt"], j["many"])
    check("unpack: a path that leads out is refused", j["slip"]["state"] == "failed" and os.listdir(ud + "/slip") == ["slip.zip"] and not os.path.exists(W + "/out.pkg"), j["slip"])
    check("unpack: a damaged archive leaves nothing", j["torn"]["state"] == "failed" and "damaged" in j["torn"]["note"] and os.listdir(ud + "/torn") == ["torn.zip"], j["torn"])
    check("notify: done and failed", said("“one.zip” is unpacked") and said("“torn.zip” could not be unpacked") and said("“one.zip” is downloaded"), msgs)
    def rar(vol, more, name, data, whole, before, after):  # RAR 4, stored, one file split over parts
        def block(t, flags, body, tail=b""):
            h = struct.pack("<BHH", t, flags, 7 + len(body)) + body; return struct.pack("<H", binascii.crc32(h) & 0xffff) + h + tail
        f = struct.pack("<IIBIIBBHI", len(data), len(whole), 3, binascii.crc32(data if after else whole), 0x5a210000, 20, 0x30, len(name), 0x20) + name
        return b"Rar!\x1a\x07\0" + block(0x73, 0x0011 | (0x0100 if vol == 0 else 0), b"\0" * 6) + block(0x74, 0x8000 | (1 if before else 0) | (2 if after else 0), f, data) + block(0x7b, 0x4000 | (1 if more else 0), b"")
    extra["/g.part1.rar"] = rar(0, True, b"fromrar.pkg", good[:500_000], good, False, True); extra["/g.part2.rar"] = rar(1, False, b"fromrar.pkg", good[500_000:], good, True, False)
    c, a = D(F + "/g.part2.rar", library=U, folder="r"); until(a["id"], "done"); time.sleep(.5); check("unpack: waits for the first part", not any(x["name"].startswith("g.") for x in S("/api/admin/unpack")[1]["jobs"]))
    S("/api/admin/settings", {"unpackDelete": True}); D(F + "/g.part1.rar", library=U, folder="r"); j = jobs("g.part1.rar")
    check("unpack: .rar in parts, and the archive goes to the bin after", j["state"] == "done" and os.listdir(ud + "/r") == ["fromrar.pkg"] and open(ud + "/r/fromrar.pkg", "rb").read() == good and {x["name"] for x in S("/api/admin/trash")[1]["items"]} == {"g.part1.rar", "g.part2.rar"}, (j, os.listdir(ud + "/r")))
    S("/api/admin/settings", {"unpackDelete": False}); check("unpack: only archives", S("/api/admin/unpack", {"paths": [U + "/r/fromrar.pkg"]})[0] == 400)
    check("bin: is not in the library", not any(".delos" in i["file"] for i in S("/api/library")[1]["items"]) and not any(e["name"].startswith(".") for e in S("/api/admin/files?dir=" + U)[1]["entries"]))
    open(ud + "/r/g.part1.rar", "w").write("new"); S("/api/admin/trash", {"action": "restore"}); check("bin: put back beside what is there now", sorted(os.listdir(ud + "/r")) == ["fromrar.pkg", "g.part1 (2).rar", "g.part1.rar", "g.part2.rar"] and S("/api/admin/trash")[1]["items"] == [] and not os.path.exists(ud + "/.delos-trash"), os.listdir(ud + "/r"))
    S("/api/admin/files/delete", {"paths": [U + "/r"]}); b1 = S("/api/admin/trash")[1]; S("/api/admin/trash", {"action": "delete"}); check("bin: emptied", len(b1["items"]) == 1 and b1["items"][0]["from"] == "Un" and b1["size"] > 900_000 and not os.path.exists(ud + "/.delos-trash"), b1)
    S("/api/admin/files/delete", {"paths": [U + "/slip"], "forever": True}); S("/api/admin/settings", {"trashDays": 0}); S("/api/admin/files/delete", {"paths": [U + "/torn"]}); check("bin: past it, or without one", S("/api/admin/trash")[1]["items"] == [] and not os.path.exists(ud + "/slip") and not os.path.exists(ud + "/torn")); S("/api/admin/settings", {"trashDays": 7})
    extra["/bad.pkg"] = bad; c, a = D(F + "/bad.pkg", library=U); until(a["id"], "done")
    check("check: a damaged package is noticed after downloading", said("“bad.pkg” is damaged"))
    S("/api/admin/rescan", {}); time.sleep(.5); it2 = {i["file"]: i for i in S("/api/library")[1]["items"] if i["library"] == U}; check("check: and marked", it2["bad.pkg"].get("warning") == "broken" and "warning" not in it2["one/good.pkg"], it2)
    def verdict(id):
        S("/api/admin/check", {"ids": [id]})
        for _ in range(100):
            d = S("/api/admin/check?id=" + id)[1]
            if "now" not in d and not d["waiting"]: return d.get("result", {})
            time.sleep(.1)
    check("check: a good PS4 package", verdict(it2["one/good.pkg"]["id"]).get("state") == "ok"); x = verdict(p5["id"]); check("check: a PS5 package is not called good", x.get("state") == "unsure", x)
    check("check: a cut one is bad", verdict(it["cut.pkg"]["id"]).get("state") == "bad"); S("/api/admin/settings", {"rtorrent": ""})
    S("/api/admin/settings", {"discordHook": "-", "telegramToken": "-"}); check("notify: switched off", not S("/api/admin/settings")[1]["discordSet"] and S("/api/admin/notify/test", {})[0] == 400)
    S("/api/admin/libraries/" + U, method="DELETE")

    # ---- the console, from the server's page ---
    def console(want=lambda s: s and s["online"], secs=30):
        for _ in range(secs * 10):
            d = [x for x in S("/api/devices")[1]["devices"] if not x.get("kind")][0]
            if want(d["state"]): return d
            time.sleep(.1)
        return d
    d = console(); check("console: tells what it has", d["state"]["have"] == {"CUSA00001": "01.00", "PPSA00009": "01.002.003", "CUSA00077": ""} and d["state"]["free"] > 0, d)
    check("console: and tells its own page", sorted(P("/api/installed", "")[1].split(",")) == ["CUSA00001:01.00", "CUSA00077:", "PPSA00009:01.002.003"], P("/api/installed", ""))
    P("/api/config", f"server=https://localhost:{SP}")
    if os.path.exists(f"{W}/got"): os.remove(f"{W}/got")
    I = f"/api/devices/{d['id']}/install"; t0 = time.time(); c, b = S(I, {"item": g["id"], "route": "proxy"})
    for _ in range(300):
        if os.path.exists(f"{W}/got") and os.path.getsize(f"{W}/got"): break
        time.sleep(.1)
    d = console(lambda s: s["orders"] and s["orders"][0]["state"] == "done"); check("console: installs when told to", c == 200 and open(f"{W}/got").read().split()[2] == want and d["state"]["orders"][0]["state"] == "done", (c, b, d))
    check("console: only packages, and only its own user", S(I, {"item": hb["tool.elf"]["id"], "route": "send"})[0] == 400 and S(I, {"item": "00", "route": "http"})[0] == 404 and S(I, {"item": g["id"], "route": "http"}, op=plain, headers=B)[0] == 401)
    check("console: a browser's key can't play console", req(plain, f"http://127.0.0.1:{SP}/api/console/poll", "v=1", headers={**BH, "Content-Type": "application/x-www-form-urlencoded"})[0] == 401 and req(web, f"http://127.0.0.1:{SP}/api/console/poll", "v=1", headers={"Content-Type": "application/x-www-form-urlencoded"})[0] == 403)
    P("/api/config", "remote=0"); d = console(lambda s: not s["remote"], 45); check("console: can say no", S(I, {"item": g["id"], "route": "proxy"})[0] == 409, d); P("/api/config", "remote=1")

    # ---- rtorrent: is there one, and one of our own ---
    x = S("/api/admin/rtorrent")[1]; check("rtorrent: a silent one is said", x["state"] == "silent" and not x["own"], x)
    renv = {k: v for k, v in env.items() if k != "DELOSPS_RTORRENT"}; renv.update(HOME=W, DELOSPS_RTORRENT_URL="http://127.0.0.1:9924"); os.makedirs(f"{W}/rl")
    rtbin = os.environ.get("RTORRENT_BIN", ""); arch = {"x86_64": "amd64", "aarch64": "arm64"}.get(os.uname().machine)
    extra[f"/rtorrent-linux-{arch}"] = b"#!/bin/sh\necho no\n"
    def rserver(): return subprocess.Popen([f"{W}/server", "-root", f"{W}/rl", "-data", f"{W}/rd", "-pass", "secret123", "-listen", f":{SP + 2}"], env=renv, stderr=open(f"{W}/rserver.log", "a"), stdout=subprocess.DEVNULL)
    rp = rserver(); time.sleep(1.5); rj = urllib.request.build_opener(urllib.request.HTTPCookieProcessor())
    def R(p, d=None):
        c, b, _ = req(rj, f"http://127.0.0.1:{SP + 2}{p}", d if d is None else json.dumps(d), headers={"Content-Type": "application/json"}); return c, json.loads(b or b"{}")
    R("/api/login", {"username": "admin", "password": "secret123"}); x = R("/api/admin/rtorrent")[1]; check("rtorrent: none is said", x["state"] == "missing" and x["cannot"] == "", x)
    c, x = R("/api/admin/rtorrent", {"action": "setup"}); check("rtorrent: another file than the known one is refused", c == 400 and "checksum" in x["error"] and not os.path.exists(f"{W}/rd/rtorrent/rtorrent"), x)
    if rtbin:
        extra[f"/rtorrent-linux-{arch}"] = open(rtbin, "rb").read(); c, x = R("/api/admin/rtorrent", {"action": "setup"}); y = R("/api/admin/rtorrent")[1]
        check("rtorrent: set up and running", c == 200 and y["state"] == "ok" and y["ownRunning"] and y["torrents"] == 0, (x, y))
        l = json.loads(req(rj, f"http://127.0.0.1:{SP + 2}/api/library")[1])["libraries"][0]["id"]; c, _ = R("/api/downloads", {"library": l, "url": "magnet:?xt=urn:btih:" + "b" * 40}); y = R("/api/torrents")[1]; check("rtorrent: takes a magnet", c == 200 and len(y["torrents"]) == 1, y)
        rp.kill(); rp.wait(); rp = rserver(); time.sleep(1.5); R("/api/login", {"username": "admin", "password": "secret123"}); y = R("/api/admin/rtorrent")[1]; check("rtorrent: goes on without the server", y["state"] == "ok" and y["torrents"] == 1, y)
        R("/api/admin/rtorrent", {"action": "stop"}); y = R("/api/admin/rtorrent")[1]; c, _ = R("/api/admin/rtorrent", {"action": "start"}); z = R("/api/admin/rtorrent")[1]; check("rtorrent: stop and start keep its list", y["own"] and not y["ownRunning"] and c == 200 and z["torrents"] == 1, (y, z))
        c, _ = R("/api/admin/rtorrent", {"action": "remove"}); y = R("/api/admin/rtorrent")[1]; check("rtorrent: removed", c == 200 and not y["own"] and y["state"] == "missing", y)
    rp.kill()

    # ---- files, for admins ---
    fd = f"{W}/fm"; f2 = f"{W}/fm2"; os.makedirs(fd + "/snes/sub"); os.makedirs(f2); os.symlink("/etc", fd + "/etc")
    for n in ("a.sfc", "b.sfc", "sub/c.sfc"): open(f"{fd}/snes/{n}", "wb").write(n.encode() * 50)
    for n, p in (("Fm", fd), ("Fm2", f2)): S("/api/admin/libraries", {"name": n, "path": p, "type": "roms"})
    fl = {l["name"]: l["id"] for l in S("/api/library")[1]["libraries"]}; A, A2 = fl["Fm"], fl["Fm2"]
    def FM(what, **k): return S("/api/admin/files/" + what, k)
    def FL(d): return S("/api/admin/files?dir=" + urllib.parse.quote(d))
    def settle():
        for _ in range(100):
            j = FL(A)[1]["job"]
            if not j["running"]: return j
            time.sleep(.05)
    S("/api/admin/settings", {"rtorrent": "off"})
    e = FL(A + "/snes")[1]; check("files: listed, folders first, with titles", [(x["name"], x["dir"], x.get("title")) for x in e["entries"]] == [("sub", True, None), ("a.sfc", False, "a"), ("b.sfc", False, "b")], e)
    check("files: no way out of the library", FL(A + "/../..")[1].get("dir") == "" and FL(A + "/etc/ssl")[0] == 404 and FL(A + "/etc")[0] == 404 and FM("delete", paths=[A + "/etc/hostname"])[0] == 400 and FM("rename", paths=[A + "/snes/a.sfc"], name="../../zzx")[0] == 200 and "zzx" not in os.listdir(W))
    os.rename([f"{fd}/snes/{n}" for n in os.listdir(fd + "/snes") if "zzx" in n][0], fd + "/snes/a.sfc")
    check("files: not a whole library, not nothing", FM("delete", paths=[A])[0] == 400 and FM("delete", paths=[])[0] == 400 and os.path.isdir(fd))
    FM("mkdir", to=A2, name="new"); open(f2 + "/new/a.sfc", "w").write("other"); c, _ = FM("move", paths=[A + "/snes/a.sfc", A + "/snes/sub"], to=A2 + "/new"); j = settle()
    check("files: moved to another library, nothing written over", c == 200 and j["moved"] == 2 and sorted(os.listdir(f2 + "/new")) == ["a (2).sfc", "a.sfc", "sub"] and open(f2 + "/new/a.sfc").read() == "other", (j, os.listdir(f2 + "/new")))
    check("files: a folder can't go into itself", FM("move", paths=[A2 + "/new"], to=A2 + "/new/sub")[0] == 400)
    check("files: renaming never replaces", FM("rename", paths=[A2 + "/new/a.sfc"], name="a (2).sfc")[0] == 400 and FM("rename", paths=[A + "/snes/b.sfc"], name="B2.sfc")[0] == 200 and os.path.exists(fd + "/snes/B2.sfc"))
    FM("delete", paths=[A + "/etc"]); check("files: deleting a link leaves what it points to", not os.path.lexists(fd + "/etc") and os.path.isfile("/etc/passwd"))
    slow.clear(); c, a = D(F + "/slow.pkg", library=A, folder="dl"); time.sleep(1.5)
    check("files: an unfinished download stays put", FM("delete", paths=[A + "/dl"])[0] == 400 and FM("move", paths=[A + "/dl"], to=A2)[0] == 400); S("/api/downloads/" + a["id"], {"action": "remove"}); slow.set()
    row = lambda h, n, b: [h, n, 9, 9, 0, 0, 1, "", b, "", 1, 1, 1, 0, 0, 0, 0, 0, 0, 1, os.path.dirname(b), "", 0, 0, 1]
    os.makedirs(fd + "/tor/inner"); open(fd + "/tor/inner/z.sfc", "w").write("z"); open(fd + "/tor/y.sfc", "w").write("y")
    seen["tor"] = [row("A" * 40, "Tor", fd + "/tor")]; seen["rt"].clear(); S("/api/admin/settings", {"rtorrent": "scgi://127.0.0.1:9926"})
    c, _ = FM("move", paths=[A + "/tor"], to=A2); j = settle(); did = b"".join(seen["rt"])
    check("files: a torrent follows its files", c == 200 and os.path.isdir(f2 + "/tor") and b"d.directory_base.set" in did and f"{f2}/tor".encode() in did and did.rindex(b"d.start") > did.index(b"d.stop") and b"d.erase" not in did, (j, did))
    seen["tor"] = [row("A" * 40, "Tor", f2 + "/tor")]; seen["rt"].clear(); FM("move", paths=[A2 + "/tor/inner"], to=A); j = settle()
    check("files: a torrent in part is let go, and it says so", b"d.erase" in b"".join(seen["rt"]) and "no longer seeds" in j["notes"][0], j)
    S("/api/admin/settings", {"rtorrent": "scgi://127.0.0.1:1"}); check("files: with a silent rtorrent nothing moves", FM("delete", paths=[A + "/inner"])[0] == 400 and os.path.isdir(fd + "/inner")); S("/api/admin/settings", {"rtorrent": "off"})
    check("files: deleted", FM("delete", paths=[A + "/inner", A + "/snes"])[1]["n"] == 2 and not os.path.exists(fd + "/snes")); S("/api/admin/settings", {"rtorrent": ""})
    check("files: admins only", S("/api/admin/files?dir=" + A, op=plain, headers=BH)[0] == 401)
    n = len(S("/api/admin/logs")[1]["lines"]); S("/api/admin/logs", method="DELETE"); l = S("/api/admin/logs")[1]
    check("logs: cleared, and who did it is written down", n > 20 and 1 <= len(l["lines"]) < 8 and "admin DELETE /api/admin/logs" in l["lines"][0]["text"] and l["files"][0]["size"] < 3000, l)
    for i in ("Fm", "Fm2", "In"): S("/api/admin/libraries/" + {**ls, **fl}[i], method="DELETE")

    # ---- who sees what ---
    S("/api/admin/users", {"name": "kid", "password": "kidkid1"}); S("/api/admin/users/kid", {"libraries": []})
    k = urllib.request.build_opener(urllib.request.HTTPCookieProcessor())
    S("/api/login", {"username": "kid", "password": "kidkid1"}, op=k)
    check("a user without libraries sees nothing", S("/api/library", op=k)[1]["items"] == [] and req(k, f"http://127.0.0.1:{SP}/api/icon/{g['id']}")[0] == 404 and pic(g, k)[0] == 404)
    check("files and logs are for admins", S("/api/admin/files?dir=x", op=k)[0] == 403 and S("/api/admin/logs", method="DELETE", op=k)[0] == 403)
    check("a user is no admin", S("/api/admin/settings", {"linkHours": 1}, op=k)[0] == 403 and S("/api/torrents", op=k)[0] == 403)
    S("/api/admin/users/kid", {"downloader": True, "libraries": [hid]}); check("only admins add torrents to homebrew", S("/api/torrents", {"library": hid, "magnet": "magnet:?xt=1"}, op=k)[0] == 403)
    check("settings are checked", S("/api/admin/settings", {"linkHours": 0})[0] == 400 and S("/api/admin/settings", {"linkHours": 5})[1]["rescanMins"] == 10)
    check("no rtorrent is said plainly", S("/api/torrents")[1]["error"] != "")
    dev = next(d["id"] for d in S("/api/devices")[1]["devices"] if not d.get("kind"))
    check("someone else's console stays", S("/api/devices/" + dev, method="DELETE", op=k)[0] == 404)
    S("/api/devices/" + dev, method="DELETE")
    x = P("/api/library"); check("a removed console is out", x[0] == 401, x)

    # ---- certificates and restarts of the payload ---
    P("/api/config", f"server=https://127.0.0.1:{SP}")
    c, b = P("/api/library"); check("wrong name on the certificate", c == 502 and "another name" in b, b)
    ps2 = start_ps(); ps.wait(timeout=10)
    for _ in range(50):
        try: s2 = json.loads(P("/api/state")[1]); break
        except (OSError, ValueError): time.sleep(.1)
    check("a new copy replaces the old one and keeps the settings", ps.returncode == 0 and s2["server"].endswith(f"127.0.0.1:{SP}"))
    payload("third_party/cacert.pem", f"{W}/ps"); P("/api/config", f"server=https://localhost:{SP}")
    P("/api/quit", ""); ps2.wait(timeout=10); start_ps(); time.sleep(1)
    c, b = P("/api/library"); check("an unknown authority is refused", c == 502 and "not trusted" in b, b)
    P("/api/config", "tls_verify=0"); check("unless checking is off", P("/api/library")[0] == 401)

    # ---- by IP address, with the certificate the server makes itself ---
    own = [f"{W}/server", "-root", games, "-pass", "secret123", "-listen", f":{SP + 1}", "-data"]
    oenv = {k: v for k, v in env.items() if k != "DELOSPS_DOWNLOAD_LAN"}
    def own_server(d):
        p = subprocess.Popen(own + [f"{W}/{d}"], env=oenv, stderr=open(f"{W}/server.log", "a"), stdout=subprocess.DEVNULL); procs.append(p); time.sleep(2); return p
    o = own_server("own1"); ip = f"127.0.0.1:{SP + 1}"
    P("/api/config", f"server=https://{ip}&tls_verify=1"); c, b = P("/api/pair/start", "name=PS5")
    check("https by IP: a home-made certificate is refused at first", c == 502 and "turn off" in b, b)
    P("/api/config", "tls_verify=0"); c, code = P("/api/pair/start", "name=PS5"); check("https by IP: pairs with the check off", c == 200, code)
    j2 = urllib.request.build_opener(urllib.request.HTTPCookieProcessor())
    def own_api(p, b=None): return req(j2, f"http://{ip}{p}", None if b is None else json.dumps(b))
    own_api("/api/login", {"username": "admin", "password": "secret123"})
    for a in ("127.0.0.1", "localhost", "[::ffff:127.0.0.1]"): own_api("/api/downloads", {"library": json.loads(own_api("/api/library")[1])["libraries"][0]["id"], "url": f"http://{a}:9924/big.pkg"})
    time.sleep(1); ds = json.loads(own_api("/api/downloads")[1])["downloads"]
    check("downloads: the seedbox itself is out of reach", len(ds) == 3 and all(x["state"] == "failed" and "not on the internet" in x["note"] for x in ds), ds)
    own_api("/api/devices", {"code": code}); P("/api/pair/poll", "")
    c, b, got = install("proxy", next(i for i in json.loads(P("/api/library")[1])["items"] if i["file"] == "game.pkg"))
    check("https by IP: installs through the proxy", got and got[2] == want, (c, b, got))
    before = ssl.get_server_certificate(("127.0.0.1", SP + 1))
    req(j2, f"http://{ip}/api/admin/overview", headers={"Host": "203.0.113.9:26490"})
    check("https by IP: a new address gets a new certificate, consoles stay", ssl.get_server_certificate(("127.0.0.1", SP + 1)) != before and P("/api/library")[0] == 200)
    o.kill(); o.wait(); o = own_server("own1"); check("https by IP: same after a restart", P("/api/library")[0] == 200)
    o.kill(); o.wait(); o = own_server("own2"); c, b = P("/api/library"); check("https by IP: another server is noticed", c == 502 and "when you paired" in b, b)
    P("/api/config", f"server=http://{ip}"); check("http by IP", P("/api/pair/start", "name=PS5")[0] == 200)
    log = open(f"{W}/ps.log").read() + open(f"{W}/server.log").read()
    check("no keys or links in the logs", "s3cret" not in log and key not in log and tok.split("/")[2] not in log)
    check("no memory errors", "Sanitizer" not in log and "runtime error" not in log)
finally:
    for p in procs: p.kill()
    if fails: print(open(f"{W}/ps.log").read()[-3000:], open(f"{W}/server.log").read()[-3000:])
    shutil.rmtree(W, ignore_errors=True)
print(f"{len(fails)} failed"); sys.exit(bool(fails))
