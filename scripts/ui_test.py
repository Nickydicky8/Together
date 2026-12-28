#!/usr/bin/env python3
"""Headless-Chromium test of the dashboard: demo mode must make zero API calls; real mode must work.
Run:  PLAYWRIGHT_BROWSERS_PATH=/opt/pw-browsers python3 scripts/ui_test.py
"""
import json, os, subprocess, sys, tempfile, time, urllib.request
from pathlib import Path
from playwright.sync_api import sync_playwright

ROOT = Path(__file__).resolve().parents[1]
PORT = 18777
BASE = f"http://127.0.0.1:{PORT}"
tmp = Path(tempfile.mkdtemp(prefix="together-ui-"))
env = {**os.environ, "TOGETHER_DATA_DIR": str(tmp), "TOGETHER_COOKIE_SECURE": "0",
       "TOGETHER_ADMIN_PASSWORD": "a long test passphrase", "PYTHONPATH": str(ROOT / "server")}
results = []


def check(name, cond, extra=""):
    results.append(bool(cond))
    print(("PASS " if cond else "FAIL ") + name + (f"  [{extra}]" if extra and not cond else ""))


subprocess.run([sys.executable, "-m", "together_server", "create-admin", "--username", "controller"], env=env,
               cwd=ROOT / "server", check=True, stdout=subprocess.DEVNULL)
srv = subprocess.Popen([sys.executable, "-m", "together_server", "serve", "--port", str(PORT)], env=env,
                       cwd=ROOT / "server", stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
try:
    for _ in range(30):
        try:
            urllib.request.urlopen(BASE + "/healthz", timeout=1); break
        except Exception:
            time.sleep(0.3)
    with sync_playwright() as pw:
        b = pw.chromium.launch()
        errors = []

        # ---------- demo mode ----------
        pg = b.new_page(viewport={"width": 390, "height": 844})
        pg.on("pageerror", lambda e: errors.append(str(e)))
        pg.goto(BASE + "/")
        pg.wait_for_selector("#loginForm")
        check("password-only sign-in shown when there is one controller", not pg.is_visible("#userLabel"))
        pg.screenshot(path="/tmp/ui_login.png")
        api_calls = []
        pg.on("request", lambda r: api_calls.append(r.method + " " + r.url) if "/api/" in r.url else None)
        pg.click("#demoBtn")
        pg.wait_for_selector(".dev-name")
        check("demo banner visible", pg.is_visible("#demoBanner"))
        check("three demo devices (two PCs, one phone)", pg.locator(".dev-name").count() == 3)
        pg.locator("article").first.get_by_text("Lock now").click()
        pg.wait_for_selector("text=Waiting for the device to confirm")
        pg.wait_for_selector("text=Applied on the device", timeout=6000)
        check("demo: lock now then 'Applied' appears", True)
        pg.locator("article").first.get_by_text("1 hour").first.click()
        pg.wait_for_selector("text=Held locked until")
        pg.locator("article").first.get_by_role("button", name="Unlock", exact=True).click()
        pg.wait_for_selector("text=Lock now")
        pg.locator("article").first.locator("div", has=pg.locator("h3", has_text="Admin access")).last.get_by_role("button", name="30 min").click()   # admin window
        pg.wait_for_selector("text=Admin access will turn on shortly")
        pg.wait_for_selector("text=Admin access is on until", timeout=6000)
        check("demo: admin window opens then is confirmed active", True)
        pg.locator("article").first.get_by_role("button", name="End now").click()
        pg.wait_for_selector("text=Normally they can't")
        pg.locator("article").first.locator("div", has=pg.locator("h3", has_text="Admin access")).last.get_by_role("button", name="Until I unlock").click()
        pg.wait_for_selector("text=Admin access is on until you turn it off", timeout=6000)
        check("demo: 'Until I unlock' admin access stays on until turned off", True)
        pg.locator("article").first.get_by_role("button", name="End now").click()
        pg.wait_for_selector("text=Normally they can't")
        live = pg.locator("article").first.locator("div", has=pg.locator("h3", has_text="Live view")).last
        live.get_by_role("button", name="30 min").click()
        pg.wait_for_selector("text=Live. A red LIVE VIEW badge is showing", timeout=6000)
        check("demo: live view shows the badge notice once the PC confirms", True)
        live.get_by_role("button", name="Open view").click()
        pg.wait_for_selector("text=Demo picture")
        check("demo: open view shows a pretend picture, no real link", pg.locator("article a[href*='vdo.ninja']").count() == 0)
        live.get_by_role("button", name="Stop now").click()
        pg.wait_for_selector("text=A red LIVE VIEW badge shows on their screen the whole time")
        check("demo: stop live view returns to the start buttons", True)
        pg.click("#pwBtn")
        pg.fill("#pwForm input[name=old]", "whatever")
        pg.fill("#pwForm input[name=new]", "a-new-long-passphrase")
        pg.fill("#pwForm input[name=new2]", "a-different-passphrase")
        pg.click("#pwForm button.primary")
        pg.wait_for_selector("text=don't match")
        check("demo: mismatched new passwords are rejected", True)
        pg.fill("#pwForm input[name=new2]", "a-new-long-passphrase")
        pg.click("#pwForm button.primary")
        pg.wait_for_selector("text=Demo: password not really changed")
        check("demo: password form completes without changing anything", True)
        ph = pg.locator("article").nth(2)
        check("demo phone: has screenshots and live view, no lock/admin/browsers",
              ph.get_by_role("heading", name="Screenshots").count() == 1 and ph.get_by_role("heading", name="Live view").count() == 1
              and ph.get_by_role("heading", name="Admin access").count() == 0 and ph.get_by_role("heading", name="Browsers").count() == 0)
        ph.locator(".shot img").first.wait_for()
        check("demo phone: shows pretend screenshots", ph.locator(".shot").count() == 14 or ph.locator(".shot").count() == 24)
        ph.get_by_role("button", name="Every 15 min").click()
        pg.wait_for_selector("text=about every 15 min")
        ph.get_by_role("button", name="5 min", exact=True).click()
        pg.wait_for_selector("text=A notification on the phone says it is being viewed", timeout=6000)
        ph.locator(".liveimg").wait_for(state="visible", timeout=5000)
        check("demo phone: live view shows a pretend picture", True)
        ph.get_by_role("button", name="Stop now").click()
        pg.wait_for_selector("text=Nothing is recorded")
        pg.screenshot(path="/tmp/ui_demo_phone.png", full_page=True)
        pg.locator("article").nth(1).get_by_text("Chrome only").click()
        pg.locator("article").nth(1).get_by_text("Save browser rules").click()
        pg.locator("article").nth(1).get_by_text("Device is offline").wait_for(timeout=5000)
        check("demo: offline laptop says changes wait for it", pg.locator("article").nth(1).get_by_text("Device is offline").count() == 1)
        pg.screenshot(path="/tmp/ui_demo.png", full_page=True)
        check("demo made ZERO requests to the server API", api_calls == [], str(api_calls))
        pg.click("#exitDemo")
        pg.wait_for_selector("#loginForm")
        real = json.load(urllib.request.urlopen(urllib.request.Request(BASE + "/api/auth/me"))) if False else None
        pg.close()

        # ---------- real mode ----------
        pg = b.new_page(viewport={"width": 1100, "height": 900})
        pg.on("pageerror", lambda e: errors.append(str(e)))
        pg.goto(BASE + "/")
        pg.wait_for_selector("#loginForm")
        pg.fill("input[name=password]", "wrong password here")
        pg.click("button.primary")
        pg.wait_for_selector("text=wrong password")
        check("wrong password shows an error", True)
        pg.fill("input[name=password]", "a long test passphrase")
        pg.click("button.primary")
        pg.wait_for_selector("#dashView:not([hidden])")
        check("real sign-in with password only works", True)
        check("no demo banner in real mode", not pg.is_visible("#demoBanner"))
        pg.click("#codeBtn")
        pg.wait_for_selector("#codeOut:not([hidden])")
        code = pg.inner_text("#codeVal")
        check("real enrollment code is generated", len(code) == 9 and code != "DEMO-1234", code)
        body = json.dumps({"code": code, "name": "Gaming PC", "hostname": "DESKTOP-1", "managed_users": ["alex"]}).encode()
        urllib.request.urlopen(urllib.request.Request(BASE + "/api/agent/enroll", data=body, headers={"Content-Type": "application/json"}))
        pg.wait_for_selector(".dev-name", timeout=8000)
        pg.locator("article").first.locator("div", has=pg.locator("h3", has_text="Admin access")).last.get_by_role("button", name="1 hour").click()   # admin window
        pg.wait_for_selector("text=Admin access will turn on shortly")
        check("real admin window request accepted by server", True)
        dev = pg.locator("article").first
        dev.locator("div", has=pg.locator("h3", has_text="Live view")).last.get_by_role("button", name="15 min").click()
        pg.wait_for_selector("text=Open until")
        link = dev.get_by_role("link", name="Open view")
        href = link.get_attribute("href")
        check("real: live view gives a VDO.Ninja viewer link that opens in a new tab",
              href.startswith("https://vdo.ninja/?view=tg") and link.get_attribute("target") == "_blank" and "noopener" in link.get_attribute("rel"))
        dev.get_by_role("button", name="Stop now").last.click()
        pg.wait_for_selector("text=A red LIVE VIEW badge shows on their screen the whole time")
        pg.click("#pwBtn")
        pg.fill("#pwForm input[name=old]", "not my password")
        pg.fill("#pwForm input[name=new]", "a-new-long-passphrase")
        pg.fill("#pwForm input[name=new2]", "a-new-long-passphrase")
        pg.click("#pwForm button.primary")
        pg.wait_for_selector("text=current password is wrong")
        check("real: wrong current password is refused", True)
        pg.fill("#pwForm input[name=old]", "a long test passphrase")
        pg.click("#pwForm button.primary")
        pg.wait_for_selector("text=Password changed")
        pg.click("#logoutBtn")
        pg.wait_for_selector("#loginForm")
        pg.fill("input[name=password]", "a long test passphrase")
        pg.click("button.primary")
        pg.wait_for_selector("text=wrong password")
        pg.fill("input[name=password]", "a-new-long-passphrase")
        pg.click("button.primary")
        pg.wait_for_selector("#dashView:not([hidden])")
        check("real: password changed; old one fails, new one signs in", True)
        # ----- real Android flow -----
        from PIL import Image
        import io
        buf = io.BytesIO(); Image.new("RGB", (90, 160), (30, 120, 200)).save(buf, "JPEG"); jpg = buf.getvalue()
        pg.click("#codeBtn")
        def until(js, secs=8):
            end = time.time() + secs
            while time.time() < end:
                if pg.evaluate(js):
                    return True
                time.sleep(0.25)
            return False
        until("() => document.getElementById('codeVal').textContent !== '%s'" % code)
        code2 = pg.inner_text("#codeVal")
        check("enrollment code box mentions the Android app", "Android" in pg.inner_text("#codeCmd"))
        r = urllib.request.urlopen(urllib.request.Request(BASE + "/api/agent/enroll", headers={"Content-Type": "application/json"},
            data=json.dumps({"code": code2, "name": "Pixel", "hostname": "pixel", "managed_users": ["owner"], "kind": "android"}).encode()))
        tok = json.load(r)["token"]
        up = lambda path, hdr={}: urllib.request.urlopen(urllib.request.Request(BASE + path, data=jpg, headers={"Authorization": "Bearer " + tok, **hdr}))
        up("/api/agent/screenshot", {"X-App-Label": "Chrome"})
        phone = pg.locator("article", has=pg.locator(".dev-name", has_text="Pixel"))
        phone.locator(".shot img").first.wait_for(timeout=9000)
        check("real phone: uploaded screenshot appears in the gallery and decodes as an image",
              until("() => document.querySelector('.shot img').naturalWidth > 0"))
        phone.get_by_role("button", name="5 min", exact=True).click()
        pg.wait_for_selector("text=A notification on the phone says it is being viewed")
        up("/api/agent/live-frame")
        check("real phone: live frame is shown on the dashboard",
              until("() => { const i = document.querySelector('.liveimg'); return !!i && !i.hidden && i.naturalWidth > 0; }"))
        phone.get_by_role("button", name="Stop now").click()
        pg.once("dialog", lambda d: d.accept())
        phone.get_by_role("button", name="Delete all screenshots").click()
        pg.wait_for_selector("text=No screenshots yet")
        check("real phone: delete all screenshots empties the gallery", True)
        pg.screenshot(path="/tmp/ui_real.png", full_page=True)
        check("no JavaScript errors", not errors, str(errors))
        b.close()
finally:
    srv.kill()
print(f"\n{sum(results)}/{len(results)} UI checks passed")
sys.exit(0 if all(results) else 1)
