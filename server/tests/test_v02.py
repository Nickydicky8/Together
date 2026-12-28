import json
import sqlite3

from werkzeug.security import generate_password_hash

from conftest import H
from together_server import db as dbm
from together_server.app import create_app


def agent_sync(app, token, **body):
    return app.test_client().post("/api/agent/sync", json=body, headers={"Authorization": f"Bearer {token}"})


# ---------- admin window ----------
def test_admin_window_open_report_and_end(app, admin, enroll, clock):
    e = enroll()
    did = e["device_id"]
    r = admin.post(f"/api/devices/{did}/admin-window", json={"minutes": 60}, headers=H).get_json()
    assert r["admin_until"] == "2026-12-20T13:00:00Z" and not r["admin_active"] and not r["applied"]
    pol = agent_sync(app, e["token"], applied_policy_version=1).get_json()["policy"]
    assert pol["admin_window"] == {"until": "2026-12-20T13:00:00Z", "open_ended": False}
    agent_sync(app, e["token"], applied_policy_version=2, admin_granted=True)
    d = admin.get(f"/api/devices/{did}").get_json()
    assert d["admin_active"] and d["applied"]
    clock.advance(minutes=61)
    assert admin.get(f"/api/devices/{did}").get_json()["admin_until"] is None  # expired by time
    admin.post(f"/api/devices/{did}/admin-window", json={"minutes": 30}, headers=H)
    r = admin.post(f"/api/devices/{did}/admin-window/end", json={}, headers=H).get_json()
    assert r["admin_until"] is None
    assert agent_sync(app, e["token"]).get_json()["policy"]["admin_window"] == {"until": None}


def test_admin_window_validation_and_audit(admin, enroll):
    did = enroll()["device_id"]
    for bad in (0, 241, "30", True, 10**9):
        assert admin.post(f"/api/devices/{did}/admin-window", json={"minutes": bad}, headers=H).status_code == 400, bad
    admin.post(f"/api/devices/{did}/admin-window", json={"minutes": 30}, headers=H)
    acts = [x["action"] for x in admin.get(f"/api/audit?device_id={did}").get_json()["entries"]]
    assert "admin_window_opened" in acts


def test_device_without_admin_window_key_still_works(app, admin, enroll):
    """A device enrolled under v0.1 has no admin_window in its stored policy."""
    e = enroll()
    d = sqlite3.connect(app.config["DB_PATH"])
    pol = json.loads(d.execute("SELECT policy FROM devices").fetchone()[0])
    pol.pop("admin_window")
    d.execute("UPDATE devices SET policy=?", (json.dumps(pol),))
    d.commit()
    assert admin.get("/api/devices").get_json()["devices"][0]["admin_until"] is None
    assert agent_sync(app, e["token"]).get_json()["policy"]["admin_window"] == {"until": None}


# ---------- migration ----------
def test_v01_database_is_upgraded_without_losing_data(tmp_path):
    path = tmp_path / "old.db"
    old = sqlite3.connect(path)
    old.executescript(dbm.SCHEMA.replace("  recovery_active INTEGER NOT NULL DEFAULT 0,\n", "  recovery_active INTEGER NOT NULL DEFAULT 0,\n")
                      .replace("admin_granted INTEGER NOT NULL DEFAULT 0", ""))
    old.execute("INSERT INTO devices(name, token_hash, policy, enrolled_at) VALUES ('PC','h','{}','x')")
    old.execute("INSERT INTO admins(username, pw_hash, created_at) VALUES ('parent','h','x')")
    old.commit()
    old.close()
    dbm.init(path)
    dbm.init(path)  # idempotent
    new = sqlite3.connect(path)
    cols = {r[1] for r in new.execute("PRAGMA table_info(devices)")}
    assert "admin_granted" in cols
    assert new.execute("SELECT name, admin_granted FROM devices").fetchone() == ("PC", 0)
    assert new.execute("SELECT username FROM admins").fetchone()[0] == "parent"


# ---------- real client IP behind Cloudflare ----------
def _login(c, ip=None, pw="wrong"):
    h = {**H, **({"CF-Connecting-IP": ip} if ip else {})}
    return c.post("/api/auth/login", json={"password": pw}, headers=h)


def test_without_trust_flag_cf_header_is_ignored(app):
    c = app.test_client()
    for i in range(5):
        assert _login(c, ip=f"1.1.1.{i}").status_code == 401  # all counted against the same address
    assert _login(c, ip="9.9.9.9").status_code == 429


def test_with_trust_flag_each_visitor_has_their_own_limit(tmp_path, clock):
    app = create_app({"DATA_DIR": tmp_path, "TESTING": True, "SESSION_COOKIE_SECURE": False, "CLOCK": clock, "TRUST_CF_IP": True})
    d = dbm.connect(app.config["DB_PATH"])
    d.execute("INSERT INTO admins(username, pw_hash, created_at) VALUES ('controller',?,'x')", (generate_password_hash("a good password 1"),))
    d.close()
    c = app.test_client()
    for _ in range(5):
        assert _login(c, ip="203.0.113.7").status_code == 401
    assert _login(c, ip="203.0.113.7").status_code == 429       # the attacker is locked out...
    assert _login(c, ip="198.51.100.2", pw="a good password 1").status_code == 200  # ...the controller is not


# ---------- password-only sign-in ----------
def test_password_only_when_single_controller(app):
    c = app.test_client()
    assert c.get("/api/auth/info").get_json() == {"needs_username": False}
    assert _login(c, pw="correct horse battery").status_code == 200
    assert c.get("/api/auth/me").get_json()["username"] == "parent"


def test_second_admin_requires_username(app):
    d = dbm.connect(app.config["DB_PATH"])
    d.execute("INSERT INTO admins(username, pw_hash, created_at) VALUES ('second',?,'x')", (generate_password_hash("another passphrase"),))
    d.close()
    c = app.test_client()
    assert c.get("/api/auth/info").get_json() == {"needs_username": True}
    assert _login(c, pw="correct horse battery").status_code == 401  # empty username no longer accepted
    r = c.post("/api/auth/login", json={"username": "parent", "password": "correct horse battery"}, headers=H)
    assert r.status_code == 200


def test_password_only_wrong_password_is_rate_limited(app):
    c = app.test_client()
    for _ in range(5):
        assert _login(c).status_code == 401
    assert _login(c, pw="correct horse battery").status_code == 429


def test_admin_window_until_unlocked(app, admin, enroll, clock):
    e = enroll()
    did = e["device_id"]
    r = admin.post(f"/api/devices/{did}/admin-window", json={"minutes": None}, headers=H).get_json()
    assert r["admin_open_ended"] and r["admin_until"]
    clock.advance(days=30)  # does not expire like a timed window
    d = admin.get(f"/api/devices/{did}").get_json()
    assert d["admin_until"] and d["admin_open_ended"]
    assert agent_sync(app, e["token"]).get_json()["policy"]["admin_window"]["open_ended"] is True
    r = admin.post(f"/api/devices/{did}/admin-window/end", json={}, headers=H).get_json()
    assert r["admin_until"] is None and not r["admin_open_ended"]
    acts = [x["detail"] for x in admin.get(f"/api/audit?device_id={did}").get_json()["entries"]]
    assert "until unlocked by controller" in acts


ADMIN_PW = "correct horse battery"


def test_change_password(app, admin):
    c = admin
    pw = lambda **b: c.post("/api/auth/password", json=b, headers=H)
    assert pw(old="wrong-password-123", new="a-brand-new-passphrase").status_code == 400
    assert "wrong" in pw(old="wrong-password-123", new="a-brand-new-passphrase").get_json()["error"]
    assert pw(old=ADMIN_PW, new="short").status_code == 400
    assert pw(old=ADMIN_PW, new=ADMIN_PW).status_code == 400
    assert pw(old=ADMIN_PW, new="a-brand-new-passphrase").status_code == 200
    # old password no longer signs in, new one does
    fresh = app.test_client()
    assert fresh.post("/api/auth/login", json={"password": ADMIN_PW}, headers=H).status_code == 401
    assert fresh.post("/api/auth/login", json={"password": "a-brand-new-passphrase"}, headers=H).status_code == 200


def test_change_password_needs_login_and_is_rate_limited(app, admin):
    assert app.test_client().post("/api/auth/password", json={"old": "x", "new": "y" * 14}, headers=H).status_code == 401
    codes = [admin.post("/api/auth/password", json={"old": "nope-nope-nope", "new": "z" * 14}, headers=H).status_code for _ in range(7)]
    assert codes[:5] == [400] * 5 and codes[5] == 429
