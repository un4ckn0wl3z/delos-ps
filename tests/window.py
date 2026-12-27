#!/usr/bin/env python3
"""Starts the app with its window (made for CI on Windows) and has it click through itself:
is everything drawn, does a click arrive, and does a second start stay away?"""
import os, subprocess, sys, tempfile, time
d = tempfile.mkdtemp(); probe = os.path.join(d, "probe.txt"); app = os.path.abspath(sys.argv[1]); env = dict(os.environ, DELOSPS_PC_DATA=os.path.join(d, "data"), DELOSPS_PC_PROBE=probe)
p = subprocess.Popen([app], env=env)
try:
    for _ in range(90):
        time.sleep(1)
        assert p.poll() is None, f"it stopped: {p.returncode}"
        if os.path.exists(probe) and os.path.getsize(probe): break
    else:
        if os.name == "nt": print(subprocess.run(["tasklist"], capture_output=True, text=True).stdout)
        sys.exit("the page never answered")
    time.sleep(.5); t = open(probe, encoding="utf-8").read(); print(t); t = t.split("\n----\n")
    assert t[0] == "rgb(13, 15, 19)", "no style"
    assert "Your server" in t[1] and "Home network" in t[1] and "26480" in t[1], "first page"
    assert "The queue is empty" in t[2] and "Not connected yet" in t[3], "clicks"
    q = subprocess.Popen([app], env=env); time.sleep(6)
    assert (q.poll() is None or os.name != "nt") and p.poll() is None, "a second one should only say that the first is running"
    q.kill(); print("ok")
finally: p.kill()
