#!/usr/bin/env python3
"""compose.yaml with an image that is here already: `tests/docker.py <image> [url of the rtorrent builds]`"""
import http.cookiejar, json, os, re, shutil, subprocess, sys, tempfile, time, urllib.error, urllib.request
IMG = sys.argv[1]; ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
W = tempfile.mkdtemp(prefix="delosps-docker-"); os.makedirs(W + "/games"); os.chmod(W, 0o755); os.chmod(W + "/games", 0o777); fails = []
def check(name, ok, extra=""):
    print(("ok   " if ok else "FAIL ") + name + (f"  {extra}" if not ok else ""), flush=True); ok or fails.append(name)
y = open(ROOT + "/compose.yaml").read(); assert "image: ghcr.io/un4ckn0wl3z/delos-ps:latest" in y
y = y.replace("ghcr.io/un4ckn0wl3z/delos-ps:latest", IMG).replace("container_name: delos-ps", "container_name: delos-ps-test")
if len(sys.argv) > 2: y = y.replace("    environment:\n", f"    extra_hosts: ['host.docker.internal:host-gateway']\n    environment:\n      DELOSPS_RTORRENT_URL: {sys.argv[2]}\n", 1)
open(W + "/compose.yaml", "w").write(y); open(W + "/.env", "w").write(f"GAMES={W}/games\nPUID=1234\nPGID=1235\nPORT=26790\nTORRENT_PORT=49333\nTZ=Asia/Bangkok\n")
def dc(*a): return subprocess.run(["docker", "compose", *a], cwd=W, capture_output=True, text=True)
web = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
def S(path, body=None):
    q = urllib.request.Request("http://127.0.0.1:26790" + path, data=None if body is None else json.dumps(body).encode())
    try: r = web.open(q, timeout=90); return r.status, json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as e: return e.code, e.read().decode()
    except OSError as e: return 0, str(e)
def up():
    r = dc("up", "-d", "--pull", "never")
    for _ in range(100):
        if S("/api/me")[0] in (200, 401): return r
        time.sleep(.2)
    print(r.stderr, dc("logs").stdout); return r
try:
    up(); log = dc("logs").stdout; pw = re.search(r"password: (\S+)", log)
    check("the first password is in the log", pw, log)
    check("sign in", S("/api/login", {"username": "admin", "password": pw[1]})[0] == 200)
    lib = S("/api/admin/libraries")[1]["libraries"]; check("/games is the first library", lib[0]["path"] == "/games", lib)
    st = os.stat(W + "/data/users.json"); check("files belong to PUID and PGID", (st.st_uid, st.st_gid) == (1234, 1235), st)
    pid = subprocess.run(["docker", "inspect", "-f", "{{.State.Pid}}", "delos-ps-test"], capture_output=True, text=True).stdout.strip()
    ids = re.findall(r"^(?:Uid|Gid|Groups|CapEff):\s*(.*?)\s*$", open(f"/proc/{pid}/status").read(), re.M); check("the server is not root and has no powers left", ids[0].split() == ["1234"] * 4 and ids[1].split() == ["1235"] * 4 and ids[2] in ("", "1235") and int(ids[3], 16) == 0, ids)
    check("health", subprocess.run(["docker", "exec", "delos-ps-test", "/delos-ps-server", "health"]).returncode == 0)
    check("no self-update in here", "docker compose" in str(S("/api/admin/update/install", {})[1]) or S("/api/admin/update/install", {})[0] == 400)
    r = S("/api/admin/rtorrent", {"action": "setup"}); x = S("/api/admin/rtorrent")[1]
    check("rtorrent sets up inside", r[0] == 200 and x["state"] == "ok", (r, x))
    check("on the port that is let in", "49333-49333" in open(W + "/data/rtorrent/rtorrent.rc").read())
    t = time.time(); dc("down"); took = time.time() - t; check("stops within the grace period, rtorrent too", took < 25 and not os.path.exists(W + "/data/rtorrent/session/rtorrent.lock"), took)
    up(); check("a new container: same users", S("/api/me")[0] == 200)
    for _ in range(100):
        x = S("/api/admin/rtorrent")[1]
        if x["state"] == "ok": break
        time.sleep(.3)
    check("and rtorrent is back by itself", x["state"] == "ok", x)
finally:
    if fails: print(dc("logs").stdout[-3000:])
    dc("down"); 
print(f"\n{len(fails)} failed"); sys.exit(bool(fails))
