#!/usr/bin/env python3
"""The extension and the userscript in a real Chromium, against a real server.
Needs playwright with its Chromium. Tampermonkey itself is played by a few lines of script."""
import http.server, json, os, subprocess, sys, tempfile, threading, time, urllib.request
from playwright.sync_api import sync_playwright
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__))); W = tempfile.mkdtemp(prefix="delosps-b-"); SHOTS = os.environ.get("SHOTS")
fails = []
def check(n, ok, x=""):
    print(("ok   " if ok else "FAIL ") + n + (f"  {x}" if not ok else ""));  ok or fails.append(n)
subprocess.run(["go", "build", "-o", f"{W}/server", "."], cwd=ROOT + "/server", check=True)
for d in ("games", "roms/snes"): os.makedirs(f"{W}/{d}")
seen = []
class Site(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_GET(self):
        h = self.headers; seen.append((self.path, h.get("Cookie"), h.get("Referer"), h.get("User-Agent")))
        if self.path == "/":
            b = b"""<!doctype html><title>Files</title><body style="font:16px sans-serif;padding:30px"><h1>My files</h1><p><a id=rom href="/f/Moon%20Hopper%20(USA).sfc">Moon Hopper</a><p><a id=btn href="/download?id=7">Download</a>
<p><a id=zip href="/f/pack.zip">Pack</a><p><a id=pdf href="/f/notes.pdf">Notes</a>"""
            self.send_response(200); self.send_header("Content-Type", "text/html"); self.send_header("Set-Cookie", "sid=abc; HttpOnly; Path=/"); self.send_header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
        elif "sid=abc" not in (h.get("Cookie") or ""): b = b"sign in"; self.send_response(403)
        else:
            b = os.urandom(5000); self.send_response(200); self.send_header("Content-Type", "application/octet-stream")
            if "download" in self.path: self.send_header("Content-Disposition", 'attachment; filename="Night Rails.pkg"')
        self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
threading.Thread(target=http.server.ThreadingHTTPServer(("127.0.0.1", 9931), Site).serve_forever, daemon=True).start()
srv = subprocess.Popen([f"{W}/server", "-root", f"{W}/games", "-data", f"{W}/data", "-pass", "secret123", "-listen", ":26493"], stderr=open(f"{W}/log", "w"), stdout=subprocess.DEVNULL,
    env=dict(os.environ, DELOSPS_DOWNLOAD_LAN="1", DELOSPS_RTORRENT="scgi://127.0.0.1:1", DELOSPS_ART_URL="http://127.0.0.1:1", DELOSPS_UPDATE_URL="http://127.0.0.1:1/"))
S, SITE = "http://localhost:26493", "http://127.0.0.1:9931/"
P = None
def until(f, secs=15):
    for _ in range(secs * 5):
        if f(): return True
        (lambda: P.wait_for_timeout(200))() if P else time.sleep(.2)  # playwright only answers the page while it waits itself
    return False
def files(): return sorted(os.path.relpath(os.path.join(d, f), W) for r in ("games", "roms") for d, _, fs in os.walk(f"{W}/{r}") for f in fs)
def xhr(o):
    q = urllib.request.Request(o["url"], data=(o.get("data") or "").encode() if o["method"] == "POST" else None, method=o["method"], headers=o["headers"])
    try: r = urllib.request.urlopen(q, timeout=20); return {"status": r.status, "responseText": r.read().decode()}
    except urllib.error.HTTPError as e: return {"status": e.code, "responseText": e.read().decode()}
GM = """const M = JSON.parse(localStorage.gm || '{}'); window.menu = {};
const GM_getValue = (k, d) => k in M ? M[k] : d, GM_setValue = (k, v) => { M[k] = v; localStorage.gm = JSON.stringify(M); }, GM_registerMenuCommand = (n, f) => { window.menu[n] = f; }, GM_openInTab = () => {};
const GM_xmlhttpRequest = o => window.xhr({ method: o.method, url: o.url, data: o.data, headers: o.headers }).then(r => o.onload(r), () => o.onerror());
const GM_cookie = { list: (q, cb) => window.cookies(q.url).then(c => cb(c, null)) };
const attach = Element.prototype.attachShadow; Element.prototype.attachShadow = function () { return attach.call(this, { mode: 'open' }); };
"""
try:
    time.sleep(1.5)
    with sync_playwright() as pw:
        ext = ROOT + "/extension"
        c = pw.chromium.launch_persistent_context(f"{W}/profile", channel="chromium", headless=True, viewport={"width": 1100, "height": 760}, device_scale_factor=1.5, args=[f"--disable-extensions-except={ext}", f"--load-extension={ext}"])
        w = c.service_workers[0] if c.service_workers else c.wait_for_event("serviceworker"); eid = w.url.split("/")[2]
        a = c.new_page(); a.goto(S); a.fill("input[autocomplete=username]", "admin"); a.fill("input[type=password]", "secret123"); a.click("button[type=submit]"); a.wait_for_selector("nav button")
        a.evaluate("p=>fetch('api/admin/libraries',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({name:'ROMs',path:p,type:'roms'})})", f"{W}/roms"); time.sleep(.5)
        a.click("nav button:has-text('Downloads')"); a.wait_for_selector(".code")
        c.new_cdp_session(a).send("Browser.setDownloadBehavior", {"behavior": "default"})  # else playwright takes the downloads before the extension sees them
        mine = lambda: w.evaluate("chrome.downloads.search({}).then(l => l.map(x => x.state + ' ' + x.filename.split('/').pop()))")
        # ---- the extension ---
        o = c.new_page(); o.goto(f"chrome-extension://{eid}/options.html"); o.fill("#server", S); o.click("#con button"); o.wait_for_selector("#code:not([hidden])"); code = o.text_content("#code")
        if SHOTS: o.screenshot(path=SHOTS + "/ext-options.png")
        a.fill(".code", code); a.click("section:has(.code) button.primary"); check("extension: connects with a code", until(lambda: "Connected as admin" in o.text_content("#state")), o.text_content("#state"))
        p = c.new_page(); p.goto(SITE); p.click("#btn")
        check("extension: without cookies the site refuses, and it says so", until(lambda: "refused (403)" in (a.text_content("main") or "")), a.text_content("main"))
        o.check("#httpCookies"); time.sleep(.3); p.click("#btn")
        check("extension: takes over a button's download, by its real name", until(lambda: "games/Night Rails.pkg" in files()), files())
        last = [x for x in seen if "download" in x[0]][-1]; check("extension: with cookie, page and browser", last[1] == "sid=abc" and last[2] == SITE and "Mozilla" in last[3], last)
        p.evaluate("document.querySelector('#zip').download='pack.zip';document.querySelector('#zip').click()")
        time.sleep(1); check("extension: a file it can't place stays with the browser", not any("zip" in f for f in files()) and any("complete pack" in x for x in mine()), mine())
        u = c.new_page(); u.set_viewport_size({"width": 350, "height": 640}); u.goto(f"chrome-extension://{eid}/popup.html"); u.wait_for_selector("#on:not([hidden])"); u.select_option("#library", label="ROMs"); u.fill("#folder", "snes"); time.sleep(.3)
        check("extension: popup shows who and what", "as admin" in u.text_content("#state") and "Night Rails.pkg" in u.text_content("#recent"), u.text_content("body"))
        if SHOTS: u.screenshot(path=SHOTS + "/ext-popup.png")
        p.evaluate("document.querySelector('#zip').click()"); check("extension: with a library chosen, it goes there", until(lambda: "roms/snes/pack.zip" in files()), files())
        n = len(files()); p.evaluate("()=>{const a=document.querySelector('#pdf');a.download='n.pdf';a.click()}"); time.sleep(1.5); check("extension: other types are left alone", len(files()) == n)
        # ---- the userscript ---
        u2 = pw.chromium.launch(channel="chromium", headless=True); c2 = u2.new_context(viewport={"width": 1100, "height": 700}, device_scale_factor=1.5, bypass_csp=False)
        js = urllib.request.urlopen(S + "/delos-ps.user.js").read().decode()
        c2.expose_function("xhr", xhr); c2.expose_function("cookies", lambda url: [dict(name="sid", value="abc", domain="127.0.0.1", hostOnly=True, path="/")])
        c2.add_init_script("{" + GM + js + "}"); P = q = c2.new_page(); q.goto(SITE); q.evaluate("void window.menu['Connect to the server']()")
        dlg = lambda: q.evaluate("[...document.documentElement.children].map(e=>e.shadowRoot?e.shadowRoot.textContent:'').join('')")
        code = None
        for _ in range(50):
            import re; m = re.search(r"minutes\.(\d{6})", dlg()); code = m and m[1]
            if code: break
            q.wait_for_timeout(200)
        a.fill(".code", code); a.click("section:has(.code) button.primary"); check("userscript: connects with a code", until(lambda: "Connected to Delos PS" in dlg()), dlg())
        q.evaluate("window.menu['Send cookies without https: on / off']()"); time.sleep(.5); q.click("#rom"); until(lambda: "Library" in dlg())
        check("userscript: a click asks first", "Moon Hopper (USA).sfc" in dlg() and not any("Moon" in f for f in files()), dlg())
        q.evaluate("[...document.documentElement.children].find(e=>e.shadowRoot).shadowRoot.querySelectorAll('button').forEach(b=>b.click())"); q.wait_for_timeout(1000); check("userscript: the page can't press Send", not any("Moon" in f for f in files()))
        q.wait_for_timeout(5500)
        if SHOTS: q.screenshot(path=SHOTS + "/userscript.png")
        q.get_by_role("button", name="Send", exact=True).click(); check("userscript: sends it to its system's folder", until(lambda: "roms/snes/Moon Hopper (USA).sfc" in files()), files())
        q.goto(SITE); q.wait_for_timeout(3500); check("userscript: the page's button counts the files", "↓ 2" in dlg(), dlg())
        with q.expect_download() as d: q.click("#rom"); until(lambda: "Library" in dlg()); q.get_by_role("button", name="Let the browser do it").click()
        check("userscript: the browser can still have it", d.value.failure() is None)
        q.wait_for_timeout(3500)
        if SHOTS: a.evaluate("scrollTo(0,0)"); a.screenshot(path=SHOTS + "/server-downloads.png", full_page=True)
        check("web page: lists it all", all(t in a.text_content("main") for t in ("Night Rails.pkg", "Moon Hopper (USA).sfc", "Chrome", "userscript")), a.text_content("main"))
finally: srv.kill()
print(f"{len(fails)} failed"); sys.exit(bool(fails))
