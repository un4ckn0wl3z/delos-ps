#!/usr/bin/env python3
"""The Windows app without its window, against the real server and the payload's Linux build:
both modes, a slow line that keeps dropping, a restart half way, and the order of a game,
its update and its add-on. `tests/pc.py <delos-ps-pc>`"""
import http.cookiejar, json, os, re, shutil, socket, struct, subprocess, sys, tempfile, threading, time, urllib.error, urllib.request

APP = os.path.abspath(sys.argv[1])
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
W = tempfile.mkdtemp(prefix="delosps-pc-")
SP, LP, PP = 26590, 26591, 9777
procs, fails = [], []
def check(name, ok, extra=""):
    print(("ok   " if ok else "FAIL ") + name + (f"  {extra}" if extra and not ok else ""), flush=True)
    if not ok: fails.append(name)

def sfo(d):
    keys, data, idx = b"", b"", b""
    for k, v in sorted(d.items()):
        v = v.encode() + b"\0"; idx += struct.pack("<HHIII", len(keys), 0x0204, len(v), len(v), len(data)); keys += k.encode() + b"\0"; data += v
    ko = 20 + len(idx)
    return b"\0PSF" + struct.pack("<IIII", 0x101, ko, ko + len(keys), len(d)) + idx + keys + data
games = f"{W}/games"; os.makedirs(games)
def pkg(name, cid, title, cat, mb, ctype=0x1a, flags=0):
    s = sfo({"TITLE": title, "TITLE_ID": cid[7:16], "CATEGORY": cat, "APP_VER": "01.00", "CONTENT_ID": cid}); pad = os.urandom(mb * 1_000_000 + 12345)
    h = bytearray(0x2000); h[:4] = b"\x7fCNT"; struct.pack_into(">I", h, 0x10, 1); struct.pack_into(">I", h, 0x18, 0x1000); h[0x40:0x40 + len(cid)] = cid.encode()
    struct.pack_into(">II", h, 0x74, ctype, flags); struct.pack_into(">Q", h, 0x430, len(h) + len(s) + len(pad)); struct.pack_into(">IIIIII", h, 0x1000, 0x1000, 0, 0, 0, 0x2000, len(s))
    open(f"{games}/{name}", "wb").write(bytes(h) + s + pad)
pkg("live.pkg", "UP0000-CUSA00011_00-LIVEGAME00000000", "Live One", "gd", 30)
pkg("first.pkg", "UP0000-CUSA00012_00-FIRSTGAME0000000", "First One", "gd", 20)
pkg("a_dlc.pkg", "UP0000-CUSA00012_00-FIRSTGAMEDLC0000", "First Add-on", "ac", 5, 0x1b)
pkg("a_patch.pkg", "UP0000-CUSA00012_00-FIRSTGAME0000000", "First One", "gp", 9, 0x1a, 0x60000000)

subprocess.run(["go", "build", "-o", f"{W}/server", "."], cwd=ROOT + "/server", check=True)
subprocess.run(["make", "-s", "-W", "main.c", "host"], cwd=ROOT + "/payload", check=True); shutil.move(ROOT + "/payload/delos-ps-host", f"{W}/ps")

# the console's installer: reads in ranges, writes down what it got and when, and then has the title
hook = f"{W}/hook.py"
open(hook, "w").write(f'''#!/usr/bin/env python3
import hashlib, os, re, sys, time, urllib.request
u = sys.argv[1] + "?threadId=0&x=/y"; t0 = time.time() # the console adds something like it
def get(r, m="GET"): return urllib.request.urlopen(urllib.request.Request(u, method=m, headers={{"Range": r}} if r else {{}}), timeout=60)
n = int(get(None, "HEAD").headers["Content-Length"]); h = hashlib.sha256()
end = get(f"bytes={{n-70000}}-").read(); assert len(end) == 70000
for a in range(0, n, 7_000_000):
    r = get(f"bytes={{a}}-{{min(a+7_000_000,n)-1}}"); assert r.status == 206; h.update(r.read())
tid = re.search("CUSA[0-9]+", u)[0]
time.sleep(1.5); os.makedirs("/tmp/delos-ps-data/app/" + tid, exist_ok=True); open(f"/tmp/delos-ps-data/app/{{tid}}/app.pkg", "w").close()
open("{W}/got", "a").write(f"{{h.hexdigest()}} {{t0}} {{time.time()}} {{u}}\\n")
'''); os.chmod(hook, 0o755)
for d in ("host", "data", "usb"): shutil.rmtree(f"/tmp/delos-ps-{d}", ignore_errors=True)
for d in ("data", "usb"): os.makedirs(f"/tmp/delos-ps-{d}")

env = dict(os.environ, DELOSPS_UPDATE_URL="http://127.0.0.1:1/", DELOSPS_RTORRENT="scgi://127.0.0.1:1", DELOSPS_DOWNLOAD_LAN="1")
procs.append(subprocess.Popen([f"{W}/server", "-root", games, "-data", f"{W}/data", "-pass", "secret123", "-listen", f":{SP}"], env=env, stderr=open(f"{W}/server.log", "a"), stdout=subprocess.DEVNULL))
procs.append(subprocess.Popen([f"{W}/ps"], env=dict(os.environ, INSTALL_HOOK=hook), stdout=open(f"{W}/ps.log", "a"), stderr=subprocess.STDOUT))

# a line of `rate` bytes a second in all, where every connection dies after `after`
line = {"rate": 6e6, "after": 3_000_000, "drops": 0, "open": 0, "most": 0}; lock = threading.Lock(); clock = [0.0]
def pump(a, b, slow):
    left = line["after"]
    try:
        while (d := a.recv(32768)):
            if slow:
                with lock: clock[0] = max(clock[0], time.time()) + len(d) / line["rate"]; w = clock[0] - time.time()
                time.sleep(max(0, w)); left -= len(d)
            b.sendall(d)
            if left <= 0: line["drops"] += 1; break
    except OSError: pass
    for s in (a, b):
        try: s.shutdown(2)
        except OSError: pass
    if slow: line["open"] -= 1
def loop():
    l = socket.create_server(("127.0.0.1", LP), backlog=64)
    while True:
        a, _ = l.accept(); b = socket.create_connection(("127.0.0.1", SP)); line["open"] += 1; line["most"] = max(line["most"], line["open"])
        threading.Thread(target=pump, args=(a, b, False), daemon=True).start(); threading.Thread(target=pump, args=(b, a, True), daemon=True).start()
threading.Thread(target=loop, daemon=True).start()

jar = http.cookiejar.CookieJar(); web = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar)); plain = urllib.request.build_opener()
def req(op, url, body=None, method=None, headers={}):
    try: r = op.open(urllib.request.Request(url, data=body.encode() if isinstance(body, str) else body, method=method, headers=headers), timeout=60); return r.status, r.read()
    except urllib.error.HTTPError as e: return e.code, e.read()
def S(path, body=None, method=None, op=web, headers={}):
    c, b = req(op, f"http://127.0.0.1:{SP}{path}", None if body is None else json.dumps(body), method, headers); return c, (json.loads(b) if b[:1] in b"{[" and b else b)
def P(path, body=None): c, b = req(plain, f"http://127.0.0.1:{PP}{path}", body, headers={"X-Delos": "1"} if body is not None else {}); return c, b.decode()
for _ in range(100):
    try: P("/api/state"); S("/api/me"); break
    except OSError: time.sleep(.1)

penv = dict(os.environ, DELOSPS_PC_DATA=f"{W}/pc", HOME=W, XDG_CONFIG_HOME=W); penv.pop("XDG_DOWNLOAD_DIR", None)
def app(*a): p = subprocess.Popen([APP, "--test", *a], env=penv, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, bufsize=1); procs.append(p); return p
def run(*a, t=120): return app(*a).communicate(timeout=t)[0]
def pair(addr):
    p = app("pair", addr); out = ""
    for l in p.stdout:
        out += l
        if m := re.match(r"code (\d{6})", l): out += f"answer {S('/api/devices', {'code': m[1]})}\n"
    p.wait(); return out
def got(): return [l.split() for l in open(f"{W}/got")] if os.path.exists(f"{W}/got") else []
def sha(n): import hashlib; return hashlib.sha256(open(f"{games}/{n}", "rb").read()).hexdigest()
def until(f, s=60):
    for _ in range(s * 10):
        if f(): return True
        time.sleep(.1)
    return False

try:
    S("/api/login", {"username": "admin", "password": "secret123"})
    P("/api/config", f"server=http://127.0.0.1:{SP}&remote=1"); S("/api/devices", {"code": P("/api/pair/start", "name=PS5")[1]}); P("/api/pair/poll", "")

    o = pair(f"https://127.0.0.1:{SP}"); conf = json.load(open(f"{W}/pc/app.json"))
    check("the server's own certificate has to be accepted, then it pairs", "pin " in o and "paired admin" in o and conf["key"].startswith("pc_"), o)
    good = conf["pin"]; conf["pin"] = "0" * 64; json.dump(conf, open(f"{W}/pc/app.json", "w"))
    o = run("add", "first", "CUSA00011"); check("another certificate later on is refused", "error" in o and "added" not in o, o)
    o = pair(f"127.0.0.1:{LP}".replace("127", "http://127")); check("pairs over http", "paired admin" in o, o)
    conf = json.load(open(f"{W}/pc/app.json")); conf.update(folder=f"{W}/pcfiles", lines=8); json.dump(conf, open(f"{W}/pc/app.json", "w"))
    check("its key file is private", os.stat(f"{W}/pc/app.json").st_mode & 0o77 in (0, 0o44))
    K = {"Authorization": "Bearer " + conf["key"]}
    check("its key is no admin's, and plays no console", S("/api/admin/users", op=plain, headers=K)[0] == 401 and S("/api/torrents", op=plain, headers=K)[0] == 401 and req(plain, f"http://127.0.0.1:{SP}/api/console/poll", "v=1", headers={**K, "Content-Type": "application/x-www-form-urlencoded"})[0] == 403, [S(p, op=plain, headers=K)[0] for p in ("/api/admin/users", "/api/torrents")])
    check("but it reads the library", S("/api/library", op=plain, headers=K)[0] == 200)

    def con(): return next(d for d in S("/api/devices")[1]["devices"] if not d.get("kind"))
    until(lambda: (con().get("state") or {}).get("online")); I = f"/api/devices/{con()['id']}/install"
    lib = {i["file"]: i for i in S("/api/library")[1]["items"]}; g = lib["live.pkg"]["id"]; ok = "/f/" + "a" * 32 + "/x.pkg"
    bad = ["http://8.8.8.8:80" + ok, "https://192.168.1.2:80" + ok, "http://192.168.1.2" + ok, "http://192.168.1.2:80/x.pkg", "http://192.168.1.2:80" + ok + "?a=1", "http://a@192.168.1.2:80" + ok, "http://nas:80" + ok, ""]
    check("orders from the LAN: only an address like the app's", all(S(I, {"item": g, "route": "lan", "url": u}, op=plain, headers=K)[0] == 400 for u in bad))

    # ---- live ---
    t0 = time.time(); o = run("add", "live", "CUSA00011", "ps5"); took = time.time() - t0
    check("live: done", re.search(r"game:Done:$", o.strip()), o)
    until(lambda: len(got()) >= 1); r = got()[0]
    check("live: every byte right, on a line that drops", r[0] == sha("live.pkg") and line["drops"] >= 5, (r, line))
    check("live: the console began long before the file was here", float(r[1]) - t0 < took - 2.5, (float(r[1]) - t0, took))
    check("live: several connections", line["most"] >= 7, line)
    f = [n for n in os.listdir(f"{W}/pcfiles")]; check("live: one whole file is left, no parts", len(f) == 1 and f[0].endswith(".pkg"), f)
    n = len(got()); o = run("resend"); until(lambda: len(got()) > n)
    check("once more, without the server's line", got()[-1][0] == sha("live.pkg") and "Loading" not in o, o)
    print("    ", run("clear").strip()); check("removed with its file", os.listdir(f"{W}/pcfiles") == [] and json.load(open(f"{W}/pc/jobs.json")) == [])

    # ---- first, killed half way ---
    n = len(got()); p = app("add", "first", "CUSA00012", "ps5"); part = lambda: [x for x in os.listdir(f"{W}/pcfiles") if x.endswith(".map")]
    until(lambda: part() and json.load(open(f"{W}/pcfiles/{part()[0]}"))["have"].count(True) >= 0); time.sleep(2); p.kill(); p.wait()
    check("nothing goes to the console before it is whole", len(got()) == n)
    o = run("go", t=180); new = got()[n:]; until(lambda: len(got()) >= n + 3); new = got()[n:]
    check("goes on after being killed: game, update, add-on, every byte right", [x[0] for x in new] == [sha(x) for x in ("first.pkg", "a_patch.pkg", "a_dlc.pkg")], (o, new))
    check("the update waited until the console had the game", len(new) == 3 and float(new[1][1]) >= float(new[0][2]) - .3 and "waiting for the console to install the game" in o, o)
    print("    ", run("clear").strip())

    # ---- only here ---
    o = run("add", "first", "CUSA00012"); check("without a console it only stays here", o.strip().endswith("game:Here: | patch:Here: | dlc:Here:") and len(got()) == n + 3 and len(os.listdir(f"{W}/pcfiles")) == 3, o)
    S("/api/devices/" + next(d["id"] for d in S("/api/devices")[1]["devices"] if d.get("kind") == "pc"), method="DELETE")
    for d in [d for d in S("/api/devices")[1]["devices"] if d.get("kind") == "pc"]: S("/api/devices/" + d["id"], method="DELETE")
    o = run("add", "first", "CUSA00012"); check("disconnected on the server: it says so", "connect it again" in o, o)
finally:
    for p in procs: p.kill()
print(f"\n{len(fails)} failed" + (f", logs in {W}" if fails else "")); sys.exit(bool(fails))
