#!/usr/bin/env python3
"""Server and payload together, on Linux: made-up packages, pairing, the three download
routes, a connection that keeps dropping, and the doors that must stay shut.
The console's installer is played by a script that reads the URL in ranges."""
import hashlib, http.cookiejar, json, os, re, shutil, signal, socket, ssl, struct, subprocess, sys, tempfile, threading, time, urllib.error, urllib.request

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

env = dict(os.environ, DELOSPS_UPDATE_URL="http://127.0.0.1:1/", DELOSPS_RTORRENT="scgi://127.0.0.1:1")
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
shutil.rmtree("/tmp/delos-ps-host", ignore_errors=True)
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
    P("/api/config", f"server=https://localhost:{FP}")
    c, b, got = install("proxy")
    check("proxy survives a dropping line", got and got[2] == want and flaky["drops"] >= 4, (c, b, got, flaky))
    P("/api/config", f"server=https://localhost:{SP}")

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
    hid = next(l["id"] for l in S("/api/admin/libraries")[1]["libraries"] if l["name"] == "Homebrew"); S("/api/admin/libraries/" + hid, {"homebrew": True})
    hb = {i["file"]: i for i in S("/api/library")[1]["items"] if i.get("homebrew")}
    check("homebrew is found", {k: v["kind"] for k, v in hb.items()} == {"home.pkg": "game", "tool.elf": "payload", "same.bin": "payload", "apps/My App": "app"}, hb)
    a = hb["apps/My App"]
    check("an app folder has its size and icon", a["size"] == sum(map(len, app.values())) and req(web, f"http://127.0.0.1:{SP}/api/icon/{a['id']}")[1] == PNG, a)
    check("a .bin that is no payload is skipped", any(x["file"] == "firmware.bin" for x in S("/api/admin/libraries")[1]["skipped"]))
    c, b = P("/api/run", f"id={hb['tool.elf']['id']}"); time.sleep(.5)
    check("a payload reaches the ELF loader whole", c == 200 and loaded == [ELF], b)
    check("what it prints is in the log", "hello from the payload" in P("/api/log")[1])
    check("a game can't be run, a payload can't be installed", P("/api/run", f"id={g['id']}")[0] == 502 and P("/api/install", f"id={hb['tool.elf']['id']}&route=proxy")[0] == 502 and len(loaded) == 1)
    dest = "/tmp/delos-ps-host/homebrew/My App"; os.makedirs(dest); open(dest + "/save.dat", "w").write("mine")
    def copy(i, n=600):
        r = P("/api/copy", f"id={i}")
        for _ in range(n):
            j = json.loads(P("/api/copy")[1])
            if not j["busy"]: break
            time.sleep(.1)
        return r, j
    P("/api/config", f"server=https://localhost:{FP}"); d0 = flaky["drops"]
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
    import http.server
    class Evil(http.server.BaseHTTPRequestHandler):
        def log_message(self, *a): pass
        def out(self, b): self.send_response(200); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
        def do_POST(self): self.out(b"/dl/x/files\nMy App\nMy App\n")
        def do_GET(self): self.out(b"3 1 ok.txt\n4 1 ../../evil.txt\n" if self.path.endswith("files") else b"evil")
    ev = http.server.ThreadingHTTPServer(("127.0.0.1", 9922), Evil); threading.Thread(target=ev.serve_forever, daemon=True).start()
    P("/api/config", "server=http://127.0.0.1:9922"); r, j = copy(a["id"]); P("/api/config", f"server=https://localhost:{SP}")
    check("a path out of the folder is refused before anything is written", "won't write" in j["error"] and not os.path.exists("/tmp/delos-ps-host/evil.txt") and not os.path.exists(dest + "/ok.txt"), j)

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

    # ---- who sees what ---
    S("/api/admin/users", {"name": "kid", "password": "kidkid1"}); S("/api/admin/users/kid", {"libraries": []})
    k = urllib.request.build_opener(urllib.request.HTTPCookieProcessor())
    S("/api/login", {"username": "kid", "password": "kidkid1"}, op=k)
    check("a user without libraries sees nothing", S("/api/library", op=k)[1]["items"] == [] and req(k, f"http://127.0.0.1:{SP}/api/icon/{g['id']}")[0] == 404 and pic(g, k)[0] == 404)
    check("a user is no admin", S("/api/admin/settings", {"linkHours": 1}, op=k)[0] == 403 and S("/api/torrents", op=k)[0] == 403)
    S("/api/admin/users/kid", {"downloader": True, "libraries": [hid]}); check("only admins add torrents to homebrew", S("/api/torrents", {"library": hid, "magnet": "magnet:?xt=1"}, op=k)[0] == 403)
    check("settings are checked", S("/api/admin/settings", {"linkHours": 0})[0] == 400 and S("/api/admin/settings", {"linkHours": 5})[1]["rescanMins"] == 10)
    check("no rtorrent is said plainly", S("/api/torrents")[1]["error"] != "")
    dev = S("/api/devices")[1]["devices"][0]["id"]
    check("someone else's console stays", S("/api/devices/" + dev, method="DELETE", op=k)[0] == 404)
    S("/api/devices/" + dev, method="DELETE")
    check("a removed console is out", P("/api/library")[0] == 401)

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
    def own_server(d):
        p = subprocess.Popen(own + [f"{W}/{d}"], env=env, stderr=open(f"{W}/server.log", "a"), stdout=subprocess.DEVNULL); procs.append(p); time.sleep(2); return p
    o = own_server("own1"); ip = f"127.0.0.1:{SP + 1}"
    P("/api/config", f"server=https://{ip}&tls_verify=1"); c, b = P("/api/pair/start", "name=PS5")
    check("https by IP: a home-made certificate is refused at first", c == 502 and "turn off" in b, b)
    P("/api/config", "tls_verify=0"); c, code = P("/api/pair/start", "name=PS5"); check("https by IP: pairs with the check off", c == 200, code)
    j2 = urllib.request.build_opener(urllib.request.HTTPCookieProcessor())
    def own_api(p, b=None): return req(j2, f"http://{ip}{p}", None if b is None else json.dumps(b))
    own_api("/api/login", {"username": "admin", "password": "secret123"}); own_api("/api/devices", {"code": code}); P("/api/pair/poll", "")
    c, b, got = install("proxy", next(i for i in json.loads(P("/api/library")[1])["items"] if i["file"] == "game.pkg"))
    check("https by IP: installs through the proxy", got and got[2] == want, (c, b, got))
    before = ssl.get_server_certificate(("127.0.0.1", SP + 1))
    req(j2, f"http://{ip}/api/admin/overview", headers={"Host": "203.0.113.9:26490"})
    check("https by IP: a new address gets a new certificate, consoles stay", ssl.get_server_certificate(("127.0.0.1", SP + 1)) != before and P("/api/library")[0] == 200)
    o.kill(); o.wait(); o = own_server("own1"); check("https by IP: same after a restart", P("/api/library")[0] == 200)
    o.kill(); o.wait(); o = own_server("own2"); c, b = P("/api/library"); check("https by IP: another server is noticed", c == 502 and "when you paired" in b, b)
    P("/api/config", f"server=http://{ip}"); check("http by IP", P("/api/pair/start", "name=PS5")[0] == 200)
    log = open(f"{W}/ps.log").read() + open(f"{W}/server.log").read()
    check("no keys or links in the logs", key not in log and tok.split("/")[2] not in log)
    check("no memory errors", "Sanitizer" not in log and "runtime error" not in log)
finally:
    for p in procs: p.kill()
    if fails: print(open(f"{W}/ps.log").read()[-3000:], open(f"{W}/server.log").read()[-3000:])
    shutil.rmtree(W, ignore_errors=True)
print(f"{len(fails)} failed"); sys.exit(bool(fails))
