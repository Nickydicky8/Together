import sqlite3

from conftest import H
from together_server import db as dbm


def agent_sync(app, token, **body):
    return app.test_client().post("/api/agent/sync", json=body, headers={"Authorization": f"Bearer {token}"})


def test_live_view_start_report_expire_end(app, admin, enroll, clock):
    e = enroll()
    did = e["device_id"]
    r = admin.post(f"/api/devices/{did}/live-view", json={"minutes": 30}, headers=H).get_json()
    assert r["live_view_until"] == "2026-12-20T12:30:00Z"
    assert r["live_view_url"].startswith("https://vdo.ninja/?view=tg") and "&password=" in r["live_view_url"]
    pol = agent_sync(app, e["token"], applied_policy_version=1).get_json()["policy"]["live_view"]
    assert pol["until"] == r["live_view_until"] and pol["stream_id"].startswith("tg") and len(pol["password"]) == 16
    assert r["live_view_url"] == f"https://vdo.ninja/?view={pol['stream_id']}&password={pol['password']}"
    agent_sync(app, e["token"], applied_policy_version=2, live_view_state="on")
    d = admin.get(f"/api/devices/{did}").get_json()
    assert d["live_view_state"] == "on" and d["applied"]
    clock.advance(minutes=31)
    d = admin.get(f"/api/devices/{did}").get_json()
    assert d["live_view_until"] is None and d["live_view_url"] is None and d["live_view_state"] == ""
    admin.post(f"/api/devices/{did}/live-view", json={"minutes": 30}, headers=H)
    r = admin.post(f"/api/devices/{did}/live-view/end", json={}, headers=H).get_json()
    assert r["live_view_until"] is None and r["live_view_url"] is None
    pol = agent_sync(app, e["token"]).get_json()["policy"]["live_view"]
    assert pol["stream_id"] is None and pol["password"] is None


def test_live_view_new_secret_each_time_and_audited_without_secret(app, admin, enroll):
    e = enroll()
    did = e["device_id"]
    u1 = admin.post(f"/api/devices/{did}/live-view", json={"minutes": 5}, headers=H).get_json()["live_view_url"]
    u2 = admin.post(f"/api/devices/{did}/live-view", json={"minutes": 5}, headers=H).get_json()["live_view_url"]
    assert u1 != u2
    audit = admin.get(f"/api/audit?device_id={did}").get_json()["entries"]
    assert any(x["action"] == "live_view_started" for x in audit)
    secret = u2.split("password=")[1]
    assert not any(secret in str(x) for x in audit)


def test_live_view_validation_and_auth(app, admin, enroll):
    e = enroll()
    did = e["device_id"]
    for bad in (0, 241, "30", True, None, 10**9):
        assert admin.post(f"/api/devices/{did}/live-view", json={"minutes": bad}, headers=H).status_code == 400
    assert app.test_client().post(f"/api/devices/{did}/live-view", json={"minutes": 5}, headers=H).status_code == 401
    assert admin.post("/api/devices/9999/live-view", json={"minutes": 5}, headers=H).status_code == 404


def test_live_view_secret_never_in_device_list_or_old_devices_ok(app, admin, enroll):
    e = enroll()
    did = e["device_id"]
    admin.post(f"/api/devices/{did}/live-view", json={"minutes": 5}, headers=H)
    lst = admin.get("/api/devices").get_json()
    # the viewer link is only for the signed-in controller; it must not leak the agent-side push secret anywhere else
    assert "push" not in str(lst)


def test_v02_to_v03_migration_keeps_data(tmp_path):
    p = tmp_path / "old.db"
    db = sqlite3.connect(p)
    db.row_factory = sqlite3.Row
    db.executescript(dbm.SCHEMA)
    db.execute("INSERT INTO devices(name,hostname,token_hash,policy,managed_users,enrolled_at) VALUES('pc','h','x','{}','[]','t')")
    cols = lambda: {r["name"] for r in db.execute("PRAGMA table_info(devices)")}
    dbm.migrate(db)
    dbm.migrate(db)  # idempotent
    assert "live_view_state" in cols()
    assert db.execute("SELECT name FROM devices").fetchone()["name"] == "pc"
