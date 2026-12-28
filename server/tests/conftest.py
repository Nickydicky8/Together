import sys
from datetime import datetime, timedelta, timezone
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from werkzeug.security import generate_password_hash  # noqa: E402

from together_server import db as dbm  # noqa: E402
from together_server.app import create_app  # noqa: E402


class Clock:
    def __init__(self):
        self.t = datetime(2026, 12, 20, 12, 0, 0, tzinfo=timezone.utc)

    def __call__(self):
        return self.t

    def advance(self, **kw):
        self.t += timedelta(**kw)


@pytest.fixture()
def clock():
    return Clock()


@pytest.fixture()
def app(tmp_path, clock):
    app = create_app({"DATA_DIR": tmp_path, "TESTING": True, "SESSION_COOKIE_SECURE": False, "CLOCK": clock})
    d = dbm.connect(app.config["DB_PATH"])
    d.execute("INSERT INTO admins(username, pw_hash, created_at) VALUES (?,?,?)",
              ("parent", generate_password_hash("correct horse battery"), "x"))
    d.close()
    return app


H = {"X-Together": "1"}


@pytest.fixture()
def admin(app):
    c = app.test_client()
    r = c.post("/api/auth/login", json={"username": "parent", "password": "correct horse battery"}, headers=H)
    assert r.status_code == 200
    return c


@pytest.fixture()
def enroll(app, admin):
    def _enroll(name="Gaming PC", managed=("kid",)):
        code = admin.post("/api/enrollment-codes", json={}, headers=H).get_json()["code"]
        r = app.test_client().post("/api/agent/enroll", json={
            "code": code, "name": name, "hostname": "DESKTOP-1", "managed_users": list(managed), "agent_version": "0.1.0"})
        assert r.status_code == 200, r.get_json()
        return r.get_json()
    return _enroll
