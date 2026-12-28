#!/usr/bin/env python3
"""End-to-end: real Flask server + real agent binary (dry-run enforcer on Linux).
Run from the repo root:  python3 scripts/e2e.py
"""
import http.cookiejar, json, os, signal, subprocess, sys, tempfile, time, urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PORT = 18765
BASE = f"http://127.0.0.1:{PORT}"
tmp = Path(tempfile.mkdtemp(prefix="together-e2e-"))
env = {**os.environ, "TOGETHER_DATA_DIR": str(tmp / "srv"), "TOGETHER_COOKIE_SECURE": "0",
       "TOGETHER_ADMIN_PASSWORD": "a long test passphrase", "PYTHONPATH": str(ROOT / "server")}
aenv = {**os.environ, "TOGETHER_AGENT_DIR": str(tmp / "agent"), "TOGETHER_DRYRUN_LOG": str(tmp / "actions.log"),
        "TOGETHER_DRYRUN_PROCS": str(tmp / "procs.txt")}
procs, results = [], []


def check(name, cond, extra=""):
    results.append(cond)
    print(("PASS " if cond else "FAIL ") + name + (f"  [{extra}]" if extra and not cond else ""))


jar = http.cookiejar.CookieJar()
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))


def api(path, method="GET", body=None):
    req = urllib.request.Request(BASE + path, method=method, data=json.dumps(body).encode() if body is not None else None,
                                 headers={"Content-Type": "application/json", "X-Together": "1"})
    with op.open(req, timeout=10) as r:
        return json.load(r)


def actions():
    p = tmp / "actions.log"
    return p.read_text().splitlines() if p.exists() else []


def wait_for(fn, timeout=25, step=0.5):
    end = time.time() + timeout
    while time.time() < end:
        if fn():
            return True
        time.sleep(step)
    return False


def start_server():
    p = subprocess.Popen([sys.executable, "-m", "together_server", "serve", "--port", str(PORT)], env=env,
                         stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, cwd=ROOT / "server")
    procs.append(p)
    wait_for(lambda: _up(), 15)
    return p


def _up():
    try:
        urllib.request.urlopen(BASE + "/healthz", timeout=1)
        return True
    except Exception:
        return False


def start_agent():
    p = subprocess.Popen([str(tmp / "agent.bin"), "run"], env=aenv, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    procs.append(p)
    return p


def stop(p):
    p.send_signal(signal.SIGTERM)
    try:
        p.wait(5)
    except subprocess.TimeoutExpired:
        p.kill()


try:
    subprocess.run(["go", "build", "-o", str(tmp / "agent.bin"), "./cmd/together-agent"], cwd=ROOT / "agent", check=True)
    subprocess.run([sys.executable, "-m", "together_server", "create-admin", "--username", "parent"], env=env,
                   cwd=ROOT / "server", check=True, stdout=subprocess.DEVNULL)
    srv = start_server()
    check("server starts", _up())
    api("/api/auth/login", "POST", {"username": "parent", "password": "a long test passphrase"})

    code = api("/api/enrollment-codes", "POST", {})["code"]
    r = subprocess.run([str(tmp / "agent.bin"), "enroll", "--server", BASE, "--insecure-http", "--no-install",
                        "--code", code, "--managed-user", "kid", "--name", "Test PC", "--allow-live-view"], env=aenv, capture_output=True, text=True)
    check("agent enrolls", r.returncode == 0, r.stderr)
    recovery = next((l.split(": ")[1].strip() for l in r.stdout.splitlines() if "RECOVERY CODE" in l), "")
    check("recovery code printed", len(recovery) == 19)
    r2 = subprocess.run([str(tmp / "agent.bin"), "enroll", "--server", BASE, "--insecure-http", "--no-install", "--code", code,
                         "--managed-user", "kid"], env=aenv, capture_output=True, text=True)
    check("cannot enroll twice on one PC", r2.returncode != 0)
    r3 = subprocess.run([str(tmp / "agent.bin"), "enroll", "--server", "http://x.invalid", "--code", "AAAA-AAAA",
                         "--managed-user", "kid"], env={**aenv, "TOGETHER_AGENT_DIR": str(tmp / "other")}, capture_output=True, text=True)
    check("plain http refused without --insecure-http", r3.returncode != 0 and "https" in r3.stderr)
    cfg = json.loads((tmp / "agent/private/config.json").read_text())
    check("token stored in private/ and hashed on server", cfg["token"] and cfg["token"] not in
          (tmp / "srv/together.db").read_bytes().decode("latin-1"))

    (tmp / "procs.txt").write_text("100 chrome.exe 1\n101 firefox.exe 1\n102 msedge.exe 1\n103 notepad.exe 1\n")
    agent = start_agent()
    dev = lambda: api("/api/devices")["devices"][0]
    check("device shows online", wait_for(lambda: dev()["online"]))
    did = dev()["id"]

    # Chrome only
    api(f"/api/devices/{did}/browsers", "PUT", {"mode": "allow_only", "allowed": ["chrome"], "grace_seconds": 0})
    check("firefox + edge closed", wait_for(lambda: "KILL 101" in actions() and "KILL 102" in actions()), str(actions()))
    check("chrome and notepad left alone", "KILL 100" not in actions() and "KILL 103" not in actions())
    check("user was warned", any(a.startswith("NOTIFY") and "Firefox" in a for a in actions()), str(actions()))
    check("dashboard shows policy applied", wait_for(lambda: dev()["applied"]))

    # Lock now (once)
    before = actions().count("LOCK 1")
    api(f"/api/devices/{did}/lock", "POST", {"mode": "once"})
    check("lock now executed", wait_for(lambda: actions().count("LOCK 1") == before + 1))
    check("dashboard confirms lock handled", wait_for(lambda: not dev()["lock_now_pending"] and dev()["applied"]))
    time.sleep(5)
    check("one-time lock not repeated", actions().count("LOCK 1") == before + 1)

    # Held lock
    api(f"/api/devices/{did}/lock", "POST", {"mode": "hold", "minutes": None})
    check("held lock re-locks repeatedly", wait_for(lambda: actions().count("LOCK 1") >= before + 4))
    check("dashboard says locked", dev()["locked"])

    # Admin window: controller grants it, agent adds the account, then removes it when ended
    api(f"/api/devices/{did}/unlock", "POST", {})
    api(f"/api/devices/{did}/admin-window", "POST", {"minutes": 30})
    check("admin window: account added to Administrators", wait_for(lambda: "ADMIN +kid" in actions()), str(actions()[-4:]))
    check("admin window: dashboard shows it active", wait_for(lambda: dev()["admin_active"] and dev()["applied"]))
    api(f"/api/devices/{did}/admin-window/end", "POST", {})
    check("admin window: ended early removes the account", wait_for(lambda: "ADMIN -kid" in actions()), str(actions()[-4:]))
    check("admin window: dashboard shows it closed", wait_for(lambda: not dev()["admin_active"] and dev()["admin_until"] is None))
    # Live view: controller starts it, agent launches badge + OBS + stream window, reports "on", stops on end
    api(f"/api/devices/{did}/unlock", "POST", {})
    r = api(f"/api/devices/{did}/live-view", "POST", {"minutes": 30})
    check("live view: viewer link given to controller", r["live_view_url"].startswith("https://vdo.ninja/?view=tg"))
    check("live view: agent starts it with the one-time push link",
          wait_for(lambda: any(a.startswith("LIVEVIEW start") and "push=" + r["live_view_url"].split("view=")[1].split("&")[0] in a for a in actions())),
          str(actions()[-4:]))
    check("live view: dashboard shows it on", wait_for(lambda: dev()["live_view_state"] == "on"), str(dev()))
    api(f"/api/devices/{did}/live-view/end", "POST", {})
    check("live view: ending stops all three programs",
          wait_for(lambda: sum(1 for a in actions() if a.startswith("LIVEVIEW stop")) == 3), str(actions()[-6:]))
    check("live view: dashboard shows it closed", wait_for(lambda: dev()["live_view_url"] is None and dev()["live_view_state"] == ""))
    api(f"/api/devices/{did}/lock", "POST", {"mode": "hold", "minutes": None})
    check("held lock re-applied", wait_for(lambda: dev()["locked"] and dev()["applied"]))

    # Server goes away; agent restarts offline; lock must still be enforced from cache
    stop(srv)
    stop(agent)
    n = actions().count("LOCK 1")
    agent = start_agent()
    check("offline restart still enforces cached lock", wait_for(lambda: actions().count("LOCK 1") >= n + 3), str(actions()[-3:]))

    # Recovery pauses enforcement
    bad = subprocess.run([str(tmp / "agent.bin"), "recover", "--code", "AAAA-AAAA-AAAA-AAAA"], env=aenv, capture_output=True, text=True)
    check("wrong recovery code rejected", bad.returncode != 0)
    ok = subprocess.run([str(tmp / "agent.bin"), "recover", "--code", recovery.lower(), "--minutes", "5"], env=aenv,
                        capture_output=True, text=True)
    check("right recovery code accepted", ok.returncode == 0, ok.stderr)
    time.sleep(3)
    n = actions().count("LOCK 1")
    time.sleep(5)
    check("enforcement paused in recovery mode", actions().count("LOCK 1") == n)
    status = json.loads((tmp / "agent/status.json").read_text())
    check("status.json tells the user about recovery", status["recovery_until"] is not None and "Recovery" in status["message"])

    # Server returns; unlock
    stop(agent)
    (tmp / "agent/private/recovery.json").unlink()
    srv = start_server()
    api("/api/auth/login", "POST", {"username": "parent", "password": "a long test passphrase"})
    agent = start_agent()
    check("agent reconnects automatically", wait_for(lambda: dev()["online"], 40))
    api(f"/api/devices/{did}/unlock", "POST", {})
    time.sleep(6)
    n = actions().count("LOCK 1")
    time.sleep(5)
    check("unlock stops the re-locking", actions().count("LOCK 1") == n)
    log = api(f"/api/audit?device_id={did}&limit=100")["entries"]
    acts = {e["action"] for e in log}
    check("audit log has admin actions and device events",
          {"lock_now", "hold_lock", "unlock", "browsers_changed", "browser_blocked", "device_enrolled",
           "admin_window_opened", "admin_window_closed", "live_view_started", "live_view_stopped"} <= acts, str(acts))
finally:
    for p in procs:
        if p.poll() is None:
            p.kill()
print(f"\n{sum(results)}/{len(results)} checks passed   (work dir {tmp})")
sys.exit(0 if all(results) else 1)
