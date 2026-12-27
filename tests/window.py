#!/usr/bin/env python3
"""On Windows: starts the app, reads its page through WebView2's debugging port, clicks through it."""
import json, os, subprocess, sys, tempfile, time, urllib.request
import websocket  # pip install websocket-client
d = tempfile.mkdtemp()
env = dict(os.environ, DELOSPS_PC_DATA=d, WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS="--remote-debugging-port=9333 --remote-allow-origins=*")
p = subprocess.Popen([sys.argv[1]], env=env)
try:
    page = None
    for _ in range(60):
        time.sleep(1)
        assert p.poll() is None, f"it stopped: {p.returncode}"
        try: page = next(x for x in json.load(urllib.request.urlopen("http://127.0.0.1:9333/json", timeout=3)) if x["type"] == "page"); break
        except Exception: pass
    assert page, "no page"
    ws = websocket.create_connection(page["webSocketDebuggerUrl"], timeout=20); n = 0
    def js(code):
        global n
        n += 1; ws.send(json.dumps({"id": n, "method": "Runtime.evaluate", "params": {"expression": code, "returnByValue": True}}))
        while (r := json.loads(ws.recv())).get("id") != n: pass
        return r["result"]["result"].get("value")
    def wait(code):
        for _ in range(40):
            if js(code): return True
            time.sleep(.5)
        print(js("document.body.innerText")); return False
    assert wait("document.body.innerText.includes('Your server') && document.body.innerText.includes('Home network')"), "the first page isn't there"
    print(js("document.body.innerText"))
    assert "rgb(13, 15, 19)" == js("getComputedStyle(document.body).backgroundColor"), "no style"
    js("[...document.querySelectorAll('nav button')].find(b => b.textContent.startsWith('Queue')).click()")
    assert wait("document.body.innerText.includes('The queue is empty')"), "clicking does nothing"
    second = subprocess.run([sys.executable, "-c", f"import subprocess,sys\ntry: subprocess.run([{sys.argv[1]!r}], timeout=6)\nexcept subprocess.TimeoutExpired: sys.exit(5)"], env=env).returncode
    assert second == 5 and p.poll() is None, "a second one should only say that the first is running"
    print("ok")
finally: p.kill()
