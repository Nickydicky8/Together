import json
from pathlib import Path

from conftest import H


def agent_sync(app, token, **body):
    return app.test_client().post("/api/agent/sync", json=body, headers={"Authorization": f"Bearer {token}"})


# ---------- auth ----------
def test_api_requires_login(app):
    c = app.test_client()
    assert c.get("/api/devices").status_code == 401
    assert c.get("/api/audit").status_code == 401


def test_login_wrong_password_and_lockout(app):
    c = app.test_client()
    for _ in range(5):
        r = c.post("/api/auth/login", json={"username": "parent", "password": "nope"}, headers=H)
        assert r.status_code == 401
    # sixth attempt blocked even with the right password
    r = c.post("/api/auth/login", json={"username": "parent", "password": "correct horse battery"}, headers=H)
    assert r.status_code == 429


def test_mutations_need_csrf_header(admin):
    assert admin.post("/api/enrollment-codes", json={}).status_code == 403
    assert admin.post("/api/enrollment-codes", json={}, headers=H).status_code == 200


def test_security_headers(app):
    r = app.test_client().get("/")
    assert r.status_code == 200
    assert "frame-ancestors 'none'" in r.headers["Content-Security-Policy"]
    assert r.headers["X-Content-Type-Options"] == "nosniff"


# ---------- enrollment ----------
def test_enroll_code_is_single_use_and_expires(app, admin, clock):
    code = admin.post("/api/enrollment-codes", json={}, headers=H).get_json()["code"]
    ac = app.test_client()
    body = {"code": code, "hostname": "PC", "managed_users": ["kid"]}
    assert ac.post("/api/agent/enroll", json=body).status_code == 200
    assert ac.post("/api/agent/enroll", json=body).status_code == 403  # reuse
    code2 = admin.post("/api/enrollment-codes", json={}, headers=H).get_json()["code"]
    clock.advance(minutes=16)
    assert ac.post("/api/agent/enroll", json={**body, "code": code2}).status_code == 403  # expired


def test_enroll_requires_managed_user(app, admin):
    code = admin.post("/api/enrollment-codes", json={}, headers=H).get_json()["code"]
    r = app.test_client().post("/api/agent/enroll", json={"code": code, "hostname": "PC", "managed_users": []})
    assert r.status_code == 400


def test_enroll_accepts_code_case_and_dash_insensitive(app, admin):
    code = admin.post("/api/enrollment-codes", json={}, headers=H).get_json()["code"]
    r = app.test_client().post("/api/agent/enroll", json={"code": code.lower().replace("-", " "), "managed_users": ["k"]})
    assert r.status_code == 200


def test_token_is_not_stored_in_plaintext(app, enroll):
    tok = enroll()["token"]
    import sqlite3
    row = sqlite3.connect(app.config["DB_PATH"]).execute("SELECT token_hash FROM devices").fetchone()
    assert tok not in row[0] and len(row[0]) == 64


# ---------- sync ----------
def test_sync_requires_valid_token(app, enroll):
    enroll()
    assert agent_sync(app, "bogus").status_code == 401
    assert app.test_client().post("/api/agent/sync", json={}).status_code == 401


def test_default_policy_and_online_tracking(app, admin, enroll, clock):
    e = enroll()
    assert e["policy"]["browsers"] == {"mode": "off", "allowed": []}
    d = admin.get("/api/devices").get_json()["devices"][0]
    assert d["online"] and not d["locked"]
    clock.advance(seconds=31)
    assert not admin.get("/api/devices").get_json()["devices"][0]["online"]
    agent_sync(app, e["token"], hostname="DESKTOP-1")
    assert admin.get("/api/devices").get_json()["devices"][0]["online"]


def test_lock_once_increments_seq_and_reports_pending_until_handled(app, admin, enroll):
    e = enroll()
    did = e["device_id"]
    r = admin.post(f"/api/devices/{did}/lock", json={"mode": "once"}, headers=H).get_json()
    assert r["lock_now_pending"] and not r["applied"]
    pol = agent_sync(app, e["token"], applied_policy_version=1, handled_lock_seq=0).get_json()["policy"]
    assert pol["lock_now_seq"] == 1 and pol["version"] == 2
    agent_sync(app, e["token"], applied_policy_version=2, handled_lock_seq=1)
    d = admin.get(f"/api/devices/{did}").get_json()
    assert d["applied"] and not d["lock_now_pending"]


def test_hold_lock_unlock_and_expiry(app, admin, enroll, clock):
    e = enroll()
    did = e["device_id"]
    r = admin.post(f"/api/devices/{did}/lock", json={"mode": "hold", "minutes": 30}, headers=H).get_json()
    assert r["locked"] and r["lock_until"] == "2026-12-20T12:30:00Z"
    clock.advance(minutes=31)
    assert not admin.get(f"/api/devices/{did}").get_json()["locked"]  # expired
    admin.post(f"/api/devices/{did}/lock", json={"mode": "hold", "minutes": None}, headers=H)
    assert admin.get(f"/api/devices/{did}").get_json()["locked"]
    r = admin.post(f"/api/devices/{did}/unlock", json={}, headers=H).get_json()
    assert not r["locked"]
    pol = agent_sync(app, e["token"]).get_json()["policy"]
    assert pol["lock"] == {"hold": False, "until": None}


def test_lock_validation(admin, enroll):
    did = enroll()["device_id"]
    for bad in ({"mode": "hold", "minutes": 0}, {"mode": "hold", "minutes": "5"}, {"mode": "hold", "minutes": True},
                {"mode": "hold", "minutes": 10**9}, {"mode": "weird"}):
        assert admin.post(f"/api/devices/{did}/lock", json=bad, headers=H).status_code == 400, bad


def test_browser_policy_chrome_only(app, admin, enroll):
    e = enroll()
    r = admin.put(f"/api/devices/{e['device_id']}/browsers", json={"mode": "allow_only", "allowed": ["chrome"]}, headers=H)
    assert r.status_code == 200
    pol = agent_sync(app, e["token"]).get_json()["policy"]
    assert pol["browsers"] == {"mode": "allow_only", "allowed": ["chrome"]}


def test_browser_policy_validation(admin, enroll):
    did = enroll()["device_id"]
    url = f"/api/devices/{did}/browsers"
    assert admin.put(url, json={"mode": "allow_only", "allowed": []}, headers=H).status_code == 400
    assert admin.put(url, json={"mode": "allow_only", "allowed": ["netscape"]}, headers=H).status_code == 400
    assert admin.put(url, json={"mode": "block_all", "allowed": []}, headers=H).status_code == 400
    assert admin.put(url, json={"mode": "off", "grace_seconds": 9999}, headers=H).status_code == 400
    assert admin.put(url, json={"mode": "off", "grace_seconds": 0}, headers=H).status_code == 200


def test_actions_are_audited_with_agent_events(app, admin, enroll):
    e = enroll()
    admin.post(f"/api/devices/{e['device_id']}/lock", json={"mode": "once"}, headers=H)
    agent_sync(app, e["token"], events=[{"kind": "browser_blocked", "detail": "firefox.exe"}])
    entries = admin.get(f"/api/audit?device_id={e['device_id']}").get_json()["entries"]
    actions = [(x["actor"], x["action"]) for x in entries]
    assert ("parent", "lock_now") in actions
    assert ("device:Gaming PC", "browser_blocked") in actions
    assert ("system", "device_enrolled") in actions


def test_remove_device_revokes_token(app, admin, enroll):
    e = enroll()
    assert admin.delete(f"/api/devices/{e['device_id']}", headers=H).status_code == 200
    r = agent_sync(app, e["token"])
    assert r.status_code == 401 and r.get_json()["reason"] == "removed"
    assert admin.get("/api/devices").get_json()["devices"] == []


def test_policy_changes_are_atomic_versioned(admin, enroll, app):
    e = enroll()
    did = e["device_id"]
    for _ in range(3):
        admin.post(f"/api/devices/{did}/lock", json={"mode": "once"}, headers=H)
    pol = agent_sync(app, e["token"]).get_json()["policy"]
    assert pol["lock_now_seq"] == 3 and pol["version"] == 4


def test_catalog_matches_agent_catalog():
    root = Path(__file__).resolve().parents[2]
    a = (root / "server/together_server/browsers.json").read_text()
    b = (root / "agent/internal/browsers/browsers.json").read_text()
    assert json.loads(a) == json.loads(b)
