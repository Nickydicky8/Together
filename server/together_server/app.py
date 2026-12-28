"""Together server (Flask + SQLite).

Design: the server stores the *desired state* (policy) for each device. Agents
poll outbound, apply the policy locally and report which version they applied.
Lock/unlock are policy changes, not queued commands, so nothing is lost or
replayed when a device is offline.
"""
from __future__ import annotations

import hashlib
import json
import os
import secrets
import time
from collections import defaultdict, deque
from datetime import datetime, timedelta, timezone
from pathlib import Path

from flask import Flask, current_app, g, jsonify, request, send_from_directory, session
from werkzeug.security import check_password_hash, generate_password_hash

from . import db as dbm

PKG = Path(__file__).parent
CATALOG: dict = json.loads((PKG / "browsers.json").read_text())

SYNC_INTERVAL = 5          # seconds, told to agents
ONLINE_WINDOW = 30         # seconds since last sync to count as online
ENROLL_TTL = timedelta(minutes=15)
CODE_ALPHABET = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
MAX_HOLD_MINUTES = 60 * 24 * 7
MAX_ADMIN_MINUTES = 240
MAX_LIVE_VIEW_MINUTES = 240
MAX_JSON_BYTES = 64 * 1024
MAX_IMAGE_BYTES = 3 * 1024 * 1024
MAX_SHOTS_PER_DEVICE = 3000
LIVE_FRAME_FRESH = 20      # seconds a live frame stays viewable
KINDS = ("windows", "android")
DEFAULT_POLICY = {
    "admin_window": {"until": None},
    "live_view": {"until": None, "stream_id": None, "password": None},
    "lock": {"hold": False, "until": None},
    "lock_now_seq": 0,
    "browsers": {"mode": "off", "allowed": []},
    "grace_seconds": 10,
}


# ---------- small helpers ----------
def now() -> datetime:
    clk = current_app.config.get("CLOCK")
    return clk() if clk else datetime.now(timezone.utc).replace(microsecond=0)


def iso(dt: datetime | None) -> str | None:
    return dt.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ") if dt else None


def parse_iso(s: str | None) -> datetime | None:
    return datetime.strptime(s, "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc) if s else None


def sha(s: str) -> str:
    return hashlib.sha256(s.encode()).hexdigest()


def norm_code(c: str) -> str:
    return "".join(ch for ch in c.upper() if ch.isalnum())


class RateLimiter:
    """In-memory sliding window. Run a single gunicorn worker (see Dockerfile)."""

    def __init__(self):
        self.hits: dict[str, deque] = defaultdict(deque)

    def _trim(self, key, window):
        q = self.hits[key]
        cutoff = time.monotonic() - window
        while q and q[0] < cutoff:
            q.popleft()
        return q

    def blocked(self, key, limit, window) -> bool:
        return len(self._trim(key, window)) >= limit

    def hit(self, key, window):
        self._trim(key, window).append(time.monotonic())

    def clear(self, key):
        self.hits.pop(key, None)


def client_ip() -> str:
    """Real client address. Behind a Cloudflare Tunnel every request arrives from the tunnel connector,
    so the original address is in CF-Connecting-IP. Only trusted when TOGETHER_TRUST_CF_IP=1, which is safe
    because the container is published on loopback only: nothing but the tunnel can reach it."""
    if current_app.config.get("TRUST_CF_IP"):
        ip = request.headers.get("CF-Connecting-IP", "").strip()
        if ip:
            return ip[:64]
    return request.remote_addr or "?"


def err(msg: str, code: int = 400, **extra):
    return jsonify({"error": msg, **extra}), code


def get_db():
    if "db" not in g:
        g.db = dbm.connect(current_app.config["DB_PATH"])
    return g.db


def audit(actor: str, action: str, detail: str = "", device_id: int | None = None):
    d = get_db()
    d.execute(
        "INSERT INTO audit(ts, actor, device_id, action, detail) VALUES (?,?,?,?,?)",
        (iso(now()), actor, device_id, action, detail[:300]),
    )
    # keep the table bounded
    d.execute("DELETE FROM audit WHERE id < (SELECT MAX(id) FROM audit) - 5000")


# ---------- policy ----------
def validate_browsers(b) -> tuple[dict | None, str | None]:
    if not isinstance(b, dict):
        return None, "browsers must be an object"
    mode = b.get("mode")
    allowed = b.get("allowed", [])
    if mode not in ("off", "allow_only"):
        return None, "mode must be 'off' or 'allow_only'"
    if not isinstance(allowed, list) or not all(isinstance(x, str) for x in allowed):
        return None, "allowed must be a list of browser keys"
    unknown = [x for x in allowed if x not in CATALOG]
    if unknown:
        return None, f"unknown browser(s): {', '.join(unknown)}"
    allowed = sorted(set(allowed))
    if mode == "allow_only" and not allowed:
        return None, "allow_only needs at least one allowed browser"
    return {"mode": mode, "allowed": allowed}, None


def load_device(device_id: int):
    return get_db().execute("SELECT * FROM devices WHERE id=? AND revoked=0", (device_id,)).fetchone()


def mutate_policy(device_id: int, fn, actor: str, action: str, detail: str):
    """Apply fn(policy) to a device's policy atomically and bump its version."""
    d = get_db()
    with dbm.tx(d):
        row = d.execute("SELECT * FROM devices WHERE id=? AND revoked=0", (device_id,)).fetchone()
        if row is None:
            return None
        pol = json.loads(row["policy"])
        fn(pol)
        d.execute(
            "UPDATE devices SET policy=?, policy_version=policy_version+1 WHERE id=?",
            (json.dumps(pol), device_id),
        )
        audit(actor, action, detail, device_id)
    return load_device(device_id)


def shots_dir() -> Path:
    return Path(current_app.config["DATA_DIR"]) / "screenshots"


def live_dir() -> Path:
    return Path(current_app.config["DATA_DIR"]) / "live"


def delete_shots(rows) -> int:
    n = 0
    for r in rows:
        try:
            (shots_dir() / str(r["device_id"]) / f"{r['id']}.jpg").unlink(missing_ok=True)
        except OSError:
            pass
        n += 1
    return n


def purge_shots(device_id: int | None = None) -> int:
    """Delete screenshots older than the retention period (and anything over the per-device cap)."""
    d = get_db()
    cutoff = iso(now() - timedelta(days=current_app.config["SCREENSHOT_DAYS"]))
    q, args = "SELECT id, device_id FROM screenshots WHERE taken_at < ?", [cutoff]
    if device_id:
        q += " AND device_id=?"
        args.append(device_id)
    old = d.execute(q, args).fetchall()
    extra = []
    if device_id:
        extra = d.execute(
            "SELECT id, device_id FROM screenshots WHERE device_id=? ORDER BY taken_at DESC LIMIT -1 OFFSET ?",
            (device_id, MAX_SHOTS_PER_DEVICE),
        ).fetchall()
    rows = {r["id"]: r for r in list(old) + list(extra)}.values()
    if rows:
        d.execute(f"DELETE FROM screenshots WHERE id IN ({','.join('?' * len(rows))})", [r["id"] for r in rows])
        delete_shots(rows)
    return len(rows)


def is_jpeg(b: bytes) -> bool:
    return len(b) > 200 and b[:3] == b"\xff\xd8\xff" and b[-2:] == b"\xff\xd9"


def device_view(row) -> dict:
    pol = json.loads(row["policy"])
    t = now()
    last = parse_iso(row["last_seen"])
    online = bool(last and (t - last).total_seconds() <= ONLINE_WINDOW)
    until = parse_iso(pol["lock"]["until"])
    held = bool(pol["lock"]["hold"] and (until is None or until > t))
    admin_until = parse_iso((pol.get("admin_window") or {}).get("until"))
    admin_open = bool(admin_until and admin_until > t)
    admin_forever = bool(admin_open and (pol.get("admin_window") or {}).get("open_ended"))
    lv = pol.get("live_view") or {}
    lv_until = parse_iso(lv.get("until"))
    lv_open = bool(lv_until and lv_until > t and lv.get("stream_id"))
    lv_url = None
    kind = row["kind"]
    if lv_open and kind == "windows":
        base = current_app.config["VDO_BASE"].rstrip("/")
        lv_url = f"{base}/?view={lv['stream_id']}&password={lv['password']}"
    shot = None
    if kind == "android":
        c = get_db().execute("SELECT COUNT(*) n, MAX(taken_at) last FROM screenshots WHERE device_id=?",
                             (row["id"],)).fetchone()
        shot = {"interval_minutes": (pol.get("screenshots") or {}).get("interval_minutes", 0),
                "count": c["n"], "last": c["last"], "retention_days": current_app.config["SCREENSHOT_DAYS"]}
    return {
        "kind": kind,
        "screenshots": shot,
        "live_frames": bool(lv_open and kind == "android"),
        "id": row["id"],
        "name": row["name"],
        "hostname": row["hostname"],
        "agent_version": row["agent_version"],
        "managed_users": json.loads(row["managed_users"]),
        "online": online,
        "last_seen": row["last_seen"],
        "locked": held,
        "lock_until": pol["lock"]["until"] if held else None,
        "browsers": pol["browsers"],
        "grace_seconds": pol["grace_seconds"],
        "policy_version": row["policy_version"],
        "applied": row["applied_policy_version"] == row["policy_version"],
        "lock_now_pending": pol["lock_now_seq"] > row["handled_lock_seq"],
        "recovery_active": bool(row["recovery_active"]),
        "admin_until": iso(admin_until) if admin_open else None,
        "admin_open_ended": admin_forever,
        "admin_active": bool(row["admin_granted"]),
        "live_view_until": iso(lv_until) if lv_open else None,
        "live_view_url": lv_url,
        "live_view_state": row["live_view_state"] if lv_open else "",
        "enrolled_at": row["enrolled_at"],
    }


def policy_for_agent(row) -> dict:
    p = json.loads(row["policy"])
    p.setdefault("admin_window", {"until": None})  # devices enrolled before v0.2
    p.setdefault("live_view", {"until": None, "stream_id": None, "password": None})  # before v0.3
    if row["kind"] == "android":
        p.setdefault("screenshots", {"interval_minutes": 5})
    p["version"] = row["policy_version"]
    return p


# ---------- app factory ----------
def create_app(config: dict | None = None) -> Flask:
    app = Flask(__name__, static_folder=None)
    data_dir = Path(os.environ.get("TOGETHER_DATA_DIR", "./data")).resolve()
    app.config.update(
        DATA_DIR=data_dir,
        SESSION_COOKIE_HTTPONLY=True,
        SESSION_COOKIE_SAMESITE="Strict",
        SESSION_COOKIE_SECURE=os.environ.get("TOGETHER_COOKIE_SECURE", "1") != "0",
        PERMANENT_SESSION_LIFETIME=timedelta(hours=12),
        MAX_CONTENT_LENGTH=MAX_IMAGE_BYTES + 4096,
        SCREENSHOT_DAYS=int(os.environ.get("TOGETHER_SCREENSHOT_DAYS", "7")),
        TRUST_CF_IP=os.environ.get("TOGETHER_TRUST_CF_IP", "0") == "1",
        VDO_BASE=os.environ.get("TOGETHER_VDO_BASE", "https://vdo.ninja"),
    )
    if config:
        app.config.update(config)
        if "DATA_DIR" in config:
            data_dir = Path(config["DATA_DIR"])
    data_dir.mkdir(parents=True, exist_ok=True)
    app.config["DB_PATH"] = Path(app.config.get("DB_PATH") or data_dir / "together.db")
    dbm.init(app.config["DB_PATH"])
    app.secret_key = _load_secret(data_dir / "secret_key")
    app.limiter = RateLimiter()

    @app.teardown_appcontext
    def _close(_exc):
        d = g.pop("db", None)
        if d is not None:
            d.close()

    @app.before_request
    def _guard():
        p = request.path
        if p.startswith("/api/") and not p.startswith("/api/agent/") and request.method in ("POST", "PUT", "PATCH", "DELETE"):
            # Custom header cannot be sent cross-site without a CORS preflight (which we never allow).
            if request.headers.get("X-Together") != "1":
                return err("missing X-Together header", 403)

    @app.after_request
    def _headers(resp):
        resp.headers["X-Content-Type-Options"] = "nosniff"
        resp.headers["Referrer-Policy"] = "no-referrer"
        resp.headers["X-Frame-Options"] = "DENY"
        resp.headers["Content-Security-Policy"] = (
            "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
        )
        if request.path.startswith("/api/"):
            resp.headers["Cache-Control"] = "no-store"
        return resp

    def admin_required(fn):
        from functools import wraps

        @wraps(fn)
        def wrapper(*a, **kw):
            if not session.get("admin_id"):
                return err("not signed in", 401)
            return fn(*a, **kw)

        return wrapper

    def body() -> dict:
        if (request.content_length or 0) > MAX_JSON_BYTES:
            return {}
        data = request.get_json(silent=True)
        return data if isinstance(data, dict) else {}

    # ----- static -----
    @app.get("/")
    def index():
        return send_from_directory(PKG / "static", "index.html")

    @app.get("/static/<path:name>")
    def static_files(name):
        return send_from_directory(PKG / "static", name)

    @app.get("/healthz")
    def healthz():
        return {"ok": True}

    # ----- admin auth -----
    @app.get("/api/auth/info")
    def auth_info():
        """Lets the sign-in page show a password-only form when there is exactly one controller."""
        n = get_db().execute("SELECT COUNT(*) FROM admins").fetchone()[0]
        return {"needs_username": n != 1}

    @app.post("/api/auth/login")
    def login():
        b = body()
        username = str(b.get("username", "")).strip().lower()
        password = str(b.get("password", ""))
        ip = client_ip()
        d = get_db()
        if username:
            row = d.execute("SELECT * FROM admins WHERE username=?", (username,)).fetchone()
        else:  # password-only sign-in is allowed only while there is exactly one controller account
            rows = d.execute("SELECT * FROM admins").fetchall()
            row = rows[0] if len(rows) == 1 else None
        key_name = username or "(single)"
        k1, k2 = f"login:{ip}:{key_name}", f"login-ip:{ip}"
        if app.limiter.blocked(k1, 5, 900) or app.limiter.blocked(k2, 30, 900):
            return err("too many attempts, try again later", 429)
        ok = check_password_hash(row["pw_hash"] if row else _DUMMY_HASH, password) and row is not None
        if not ok:
            app.limiter.hit(k1, 900)
            app.limiter.hit(k2, 900)
            audit(f"anon:{ip}", "login_failed", f"user={key_name[:40]}")
            return err("wrong password" if not username else "wrong username or password", 401)
        app.limiter.clear(k1)
        session.clear()
        session["admin_id"] = row["id"]
        session["username"] = row["username"]
        session.permanent = True
        audit(row["username"], "login", f"ip={ip}")
        return {"username": row["username"]}

    @app.post("/api/auth/password")
    @admin_required
    def change_password():
        b = body()
        old, new = str(b.get("old", "")), str(b.get("new", ""))
        d = get_db()
        row = d.execute("SELECT * FROM admins WHERE id=?", (session["admin_id"],)).fetchone()
        key = f"pw:{session['admin_id']}"
        if app.limiter.blocked(key, 5, 900):
            return err("too many attempts, try again later", 429)
        if row is None or not check_password_hash(row["pw_hash"], old):
            app.limiter.hit(key, 900)
            audit(session["username"], "password_change_failed", f"ip={client_ip()}")
            return err("current password is wrong", 400)
        if len(new) < 12:
            return err("new password must be at least 12 characters")
        if new == old:
            return err("new password must be different")
        d.execute("UPDATE admins SET pw_hash=? WHERE id=?", (generate_password_hash(new), row["id"]))
        d.commit()
        app.limiter.clear(key)
        audit(session["username"], "password_changed", "")
        return {"ok": True}

    @app.post("/api/auth/logout")
    def logout():
        session.clear()
        return {"ok": True}

    @app.get("/api/auth/me")
    @admin_required
    def me():
        return {"username": session["username"]}

    # ----- catalog -----
    @app.get("/api/browsers")
    @admin_required
    def browsers():
        return {"browsers": [{"key": k, "label": v["label"]} for k, v in CATALOG.items()]}

    # ----- devices -----
    @app.get("/api/devices")
    @admin_required
    def devices():
        rows = get_db().execute("SELECT * FROM devices WHERE revoked=0 ORDER BY id").fetchall()
        return {"devices": [device_view(r) for r in rows], "server_time": iso(now())}

    @app.get("/api/devices/<int:did>")
    @admin_required
    def device(did):
        row = load_device(did)
        return jsonify(device_view(row)) if row else err("no such device", 404)

    @app.post("/api/devices/<int:did>/lock")
    @admin_required
    def lock(did):
        b = body()
        mode = b.get("mode", "once")
        actor = session["username"]
        if mode == "once":
            row = mutate_policy(did, lambda p: p.__setitem__("lock_now_seq", p["lock_now_seq"] + 1),
                                actor, "lock_now", "one-time lock")
        elif mode == "hold":
            minutes = b.get("minutes")
            if minutes is not None:
                if isinstance(minutes, bool) or not isinstance(minutes, int) or not 1 <= minutes <= MAX_HOLD_MINUTES:
                    return err(f"minutes must be 1..{MAX_HOLD_MINUTES} or null")
            until = iso(now() + timedelta(minutes=minutes)) if minutes else None

            def f(p):
                p["lock"] = {"hold": True, "until": until}

            row = mutate_policy(did, f, actor, "hold_lock", f"until={until or 'unlocked by admin'}")
        else:
            return err("mode must be 'once' or 'hold'")
        return (jsonify(device_view(row)), 200) if row else err("no such device", 404)

    @app.post("/api/devices/<int:did>/unlock")
    @admin_required
    def unlock(did):
        def f(p):
            p["lock"] = {"hold": False, "until": None}

        row = mutate_policy(did, f, session["username"], "unlock", "")
        return jsonify(device_view(row)) if row else err("no such device", 404)

    @app.post("/api/devices/<int:did>/admin-window")
    @admin_required
    def admin_window(did):
        minutes = body().get("minutes")
        if minutes is None:  # "until I unlock": stays on until the controller ends it
            until, open_ended, what = iso(now() + timedelta(days=3650)), True, "until unlocked by controller"
        elif isinstance(minutes, bool) or not isinstance(minutes, int) or not 1 <= minutes <= MAX_ADMIN_MINUTES:
            return err(f"minutes must be 1..{MAX_ADMIN_MINUTES}, or null for until unlocked")
        else:
            until, open_ended = iso(now() + timedelta(minutes=minutes)), False
            what = f"{minutes} min, until {until}"

        def f(p):
            p["admin_window"] = {"until": until, "open_ended": open_ended}

        row = mutate_policy(did, f, session["username"], "admin_window_opened", what)
        return jsonify(device_view(row)) if row else err("no such device", 404)

    @app.post("/api/devices/<int:did>/admin-window/end")
    @admin_required
    def admin_window_end(did):
        def f(p):
            p["admin_window"] = {"until": None}

        row = mutate_policy(did, f, session["username"], "admin_window_closed", "ended early")
        return jsonify(device_view(row)) if row else err("no such device", 404)

    @app.post("/api/devices/<int:did>/live-view")
    @admin_required
    def live_view_start(did):
        minutes = body().get("minutes")
        if isinstance(minutes, bool) or not isinstance(minutes, int) or not 1 <= minutes <= MAX_LIVE_VIEW_MINUTES:
            return err(f"minutes must be 1..{MAX_LIVE_VIEW_MINUTES}")
        until = iso(now() + timedelta(minutes=minutes))
        stream_id, password = "tg" + secrets.token_hex(8), secrets.token_hex(8)  # new every time

        def f(p):
            p["live_view"] = {"until": until, "stream_id": stream_id, "password": password}

        row = mutate_policy(did, f, session["username"], "live_view_started", f"{minutes} min, until {until}")
        if row:
            for ext in ("jpg", "at"):
                (live_dir() / f"{did}.{ext}").unlink(missing_ok=True)   # never show a frame from an earlier session
            d = get_db()
            d.execute("UPDATE devices SET live_view_state='' WHERE id=?", (did,))
            row = load_device(did)
        return jsonify(device_view(row)) if row else err("no such device", 404)

    @app.post("/api/devices/<int:did>/live-view/end")
    @admin_required
    def live_view_end(did):
        def f(p):
            p["live_view"] = {"until": None, "stream_id": None, "password": None}

        row = mutate_policy(did, f, session["username"], "live_view_stopped", "stopped by controller")
        for ext in ("jpg", "at"):
            (live_dir() / f"{did}.{ext}").unlink(missing_ok=True)
        return jsonify(device_view(row)) if row else err("no such device", 404)

    @app.put("/api/devices/<int:did>/browsers")
    @admin_required
    def set_browsers(did):
        b = body()
        cleaned, e = validate_browsers({"mode": b.get("mode"), "allowed": b.get("allowed", [])})
        if e:
            return err(e)
        grace = b.get("grace_seconds")
        if grace is not None and (isinstance(grace, bool) or not isinstance(grace, int) or not 0 <= grace <= 600):
            return err("grace_seconds must be 0..600")

        def f(p):
            p["browsers"] = cleaned
            if grace is not None:
                p["grace_seconds"] = grace

        detail = "off" if cleaned["mode"] == "off" else "only: " + ", ".join(cleaned["allowed"])
        row = mutate_policy(did, f, session["username"], "browsers_changed", detail)
        return jsonify(device_view(row)) if row else err("no such device", 404)

    @app.delete("/api/devices/<int:did>")
    @admin_required
    def remove_device(did):
        d = get_db()
        with dbm.tx(d):
            row = d.execute("SELECT name FROM devices WHERE id=? AND revoked=0", (did,)).fetchone()
            if not row:
                return err("no such device", 404)
            d.execute("UPDATE devices SET revoked=1 WHERE id=?", (did,))
            gone = d.execute("SELECT id, device_id FROM screenshots WHERE device_id=?", (did,)).fetchall()
            d.execute("DELETE FROM screenshots WHERE device_id=?", (did,))
            audit(session["username"], "device_removed", row["name"], did)
        delete_shots(gone)
        (live_dir() / f"{did}.jpg").unlink(missing_ok=True)
        return {"ok": True}

    @app.get("/api/audit")
    @admin_required
    def audit_log():
        did = request.args.get("device_id", type=int)
        limit = min(request.args.get("limit", 50, type=int), 200)
        d = get_db()
        if did:
            rows = d.execute("SELECT * FROM audit WHERE device_id=? ORDER BY id DESC LIMIT ?", (did, limit)).fetchall()
        else:
            rows = d.execute("SELECT * FROM audit ORDER BY id DESC LIMIT ?", (limit,)).fetchall()
        return {"entries": [dict(r) for r in rows]}

    # ----- screenshots (Android) -----
    def agent_device():
        auth = request.headers.get("Authorization", "")
        if not auth.startswith("Bearer "):
            return None
        row = get_db().execute("SELECT * FROM devices WHERE token_hash=?", (sha(auth[7:].strip()),)).fetchone()
        return row if row and not row["revoked"] else None

    @app.put("/api/devices/<int:did>/screenshots")
    @admin_required
    def set_screenshots(did):
        row = load_device(did)
        if not row:
            return err("no such device", 404)
        if row["kind"] != "android":
            return err("screenshots are only available on Android devices")
        m = body().get("interval_minutes")
        if isinstance(m, bool) or not isinstance(m, int) or not (m == 0 or 1 <= m <= 60):
            return err("interval_minutes must be 0 (off) or 1..60")

        def f(p):
            p["screenshots"] = {"interval_minutes": m}

        row = mutate_policy(did, f, session["username"], "screenshots_set", "off" if m == 0 else f"every {m} min")
        return jsonify(device_view(row))

    @app.post("/api/agent/screenshot")
    def agent_screenshot():
        row = agent_device()
        if row is None:
            return err("unauthorized", 401)
        if row["kind"] != "android":
            return err("not an Android device", 400)
        if app.limiter.blocked(f"shot:{row['id']}", 60, 60):
            return err("too many uploads", 429)
        app.limiter.hit(f"shot:{row['id']}", 60)
        data = request.get_data(cache=False)
        if not is_jpeg(data):
            return err("body must be a JPEG image")
        taken = request.headers.get("X-Taken-At", "")
        try:
            taken_dt = parse_iso(taken)
        except ValueError:
            taken_dt = None
        t = now()
        if taken_dt is None or taken_dt > t + timedelta(minutes=5) or taken_dt < t - timedelta(days=1):
            taken_dt = t   # clocks differ; the server's time is authoritative
        label = request.headers.get("X-App-Label", "")[:60]
        d = get_db()
        with dbm.tx(d):
            cur = d.execute(
                "INSERT INTO screenshots(device_id, taken_at, uploaded_at, size, app_label) VALUES (?,?,?,?,?)",
                (row["id"], iso(taken_dt), iso(t), len(data), label))
            sid = cur.lastrowid
        folder = shots_dir() / str(row["id"])
        folder.mkdir(parents=True, exist_ok=True)
        (folder / f"{sid}.jpg").write_bytes(data)
        with dbm.tx(d):
            purge_shots(row["id"])
        return {"ok": True, "id": sid}

    @app.get("/api/devices/<int:did>/screenshots")
    @admin_required
    def list_screenshots(did):
        if not load_device(did):
            return err("no such device", 404)
        d = get_db()
        with dbm.tx(d):
            purge_shots(did)
        limit = max(1, min(request.args.get("limit", 60, type=int), 200))
        before = request.args.get("before", type=int)
        q = "SELECT id, taken_at, size, app_label FROM screenshots WHERE device_id=?"
        args = [did]
        if before:
            q += " AND id<?"
            args.append(before)
        rows = d.execute(q + " ORDER BY taken_at DESC, id DESC LIMIT ?", args + [limit]).fetchall()
        return {"screenshots": [dict(r) | {"url": f"/api/screenshots/{r['id']}.jpg"} for r in rows]}

    @app.get("/api/screenshots/<int:sid>.jpg")
    @admin_required
    def get_screenshot(sid):
        r = get_db().execute(
            "SELECT s.id, s.device_id FROM screenshots s JOIN devices d ON d.id=s.device_id "
            "WHERE s.id=? AND d.revoked=0", (sid,)).fetchone()
        path = shots_dir() / str(r["device_id"]) / f"{sid}.jpg" if r else None
        if not path or not path.exists():
            return err("not found", 404)
        resp = send_from_directory(path.parent, path.name, mimetype="image/jpeg")
        resp.headers["Content-Disposition"] = "inline"
        return resp

    @app.delete("/api/devices/<int:did>/screenshots")
    @admin_required
    def delete_all_screenshots(did):
        d = get_db()
        with dbm.tx(d):
            rows = d.execute("SELECT id, device_id FROM screenshots WHERE device_id=?", (did,)).fetchall()
            d.execute("DELETE FROM screenshots WHERE device_id=?", (did,))
            audit(session["username"], "screenshots_deleted", f"{len(rows)} deleted", did)
        delete_shots(rows)
        return {"deleted": len(rows)}

    # ----- live frames (Android "live view": a fresh still every second or two, nothing recorded) -----
    @app.post("/api/agent/live-frame")
    def agent_live_frame():
        row = agent_device()
        if row is None:
            return err("unauthorized", 401)
        lv = (json.loads(row["policy"]).get("live_view") or {})
        until = parse_iso(lv.get("until"))
        if row["kind"] != "android" or not (until and until > now() and lv.get("stream_id")):
            return err("live view is not active", 409)
        data = request.get_data(cache=False)
        if not is_jpeg(data):
            return err("body must be a JPEG image")
        live_dir().mkdir(parents=True, exist_ok=True)
        tmp = live_dir() / f"{row['id']}.tmp"
        tmp.write_bytes(data)
        tmp.replace(live_dir() / f"{row['id']}.jpg")
        get_db().execute("UPDATE devices SET live_view_state=? WHERE id=?", ("on", row["id"]))
        (live_dir() / f"{row['id']}.at").write_text(iso(now()))
        return {"ok": True}

    @app.get("/api/devices/<int:did>/live-frame")
    @admin_required
    def get_live_frame(did):
        row = load_device(did)
        if not row or row["kind"] != "android":
            return err("no such device", 404)
        lv = (json.loads(row["policy"]).get("live_view") or {})
        until = parse_iso(lv.get("until"))
        at_file = live_dir() / f"{did}.at"
        if not (until and until > now()) or not at_file.exists():
            return err("no live frame", 404)
        if (now() - parse_iso(at_file.read_text())).total_seconds() > LIVE_FRAME_FRESH:
            return err("no live frame", 404)
        resp = send_from_directory(live_dir(), f"{did}.jpg", mimetype="image/jpeg")
        resp.headers["Cache-Control"] = "no-store"
        return resp

    # ----- enrollment -----
    @app.post("/api/enrollment-codes")
    @admin_required
    def new_code():
        raw = "".join(secrets.choice(CODE_ALPHABET) for _ in range(8))
        exp = now() + ENROLL_TTL
        d = get_db()
        d.execute("INSERT INTO enrollment_codes(code_hash, expires_at, created_by) VALUES (?,?,?)",
                  (sha(raw), iso(exp), session["username"]))
        audit(session["username"], "enrollment_code_created", "")
        return {"code": f"{raw[:4]}-{raw[4:]}", "expires_at": iso(exp)}

    @app.post("/api/agent/enroll")
    def agent_enroll():
        ip = client_ip()
        if app.limiter.blocked(f"enroll:{ip}", 10, 60):
            return err("too many attempts", 429)
        app.limiter.hit(f"enroll:{ip}", 60)
        b = body()
        code = norm_code(str(b.get("code", "")))
        kind = b.get("kind", "windows")
        if kind not in KINDS:
            return err("unknown device kind")
        name = str(b.get("name") or b.get("hostname") or ("Android phone" if kind == "android" else "Windows PC")).strip()[:60]
        hostname = str(b.get("hostname", ""))[:100]
        managed = [str(u)[:64] for u in b.get("managed_users", []) if isinstance(u, str)][:10]
        if len(code) != 8 or not managed:
            return err("code and at least one managed user are required")
        d = get_db()
        token = secrets.token_urlsafe(32)
        with dbm.tx(d):
            cur = d.execute(
                "UPDATE enrollment_codes SET used=1 WHERE code_hash=? AND used=0 AND expires_at>?",
                (sha(code), iso(now())),
            )
            if cur.rowcount != 1:
                return err("invalid or expired enrollment code", 403)
            cur = d.execute(
                "INSERT INTO devices(name, token_hash, hostname, agent_version, managed_users, policy,"
                " policy_version, enrolled_at, last_seen, kind) VALUES (?,?,?,?,?,?,1,?,?,?)",
                (name, sha(token), hostname, str(b.get("agent_version", ""))[:30], json.dumps(managed),
                 json.dumps({**DEFAULT_POLICY, **({"screenshots": {"interval_minutes": 5}} if kind == "android" else {})}),
                 iso(now()), iso(now()), kind),
            )
            did = cur.lastrowid
            audit("system", "device_enrolled", f"{name} ({hostname}), {kind}, managed={','.join(managed)}", did)
        row = d.execute("SELECT * FROM devices WHERE id=?", (did,)).fetchone()
        return {"device_id": did, "token": token, "sync_interval": SYNC_INTERVAL, "policy": policy_for_agent(row)}

    # ----- agent sync -----
    @app.post("/api/agent/sync")
    def agent_sync():
        auth = request.headers.get("Authorization", "")
        if not auth.startswith("Bearer "):
            return err("unauthorized", 401)
        d = get_db()
        row = d.execute("SELECT * FROM devices WHERE token_hash=?", (sha(auth[7:].strip()),)).fetchone()
        if row is None or row["revoked"]:
            return err("unauthorized", 401, reason="removed" if row else "unknown")
        b = body()

        def as_int(v, default=0):
            return v if isinstance(v, int) and not isinstance(v, bool) and v >= 0 else default

        reported = b.get("managed_users")
        if not isinstance(reported, list):
            reported = json.loads(row["managed_users"])
        managed = [str(u)[:64] for u in reported if isinstance(u, str)][:10]
        with dbm.tx(d):
            d.execute(
                "UPDATE devices SET last_seen=?, hostname=?, agent_version=?, managed_users=?,"
                " applied_policy_version=?, handled_lock_seq=?, recovery_active=?, admin_granted=?, live_view_state=? WHERE id=?",
                (iso(now()), str(b.get("hostname", row["hostname"]))[:100], str(b.get("agent_version", ""))[:30],
                 json.dumps(managed), as_int(b.get("applied_policy_version")), as_int(b.get("handled_lock_seq")),
                 1 if b.get("recovery_active") else 0, 1 if b.get("admin_granted") else 0,
                 str(b.get("live_view_state", ""))[:120], row["id"]),
            )
            events = b.get("events", [])
            if isinstance(events, list):
                for ev in events[:50]:
                    if isinstance(ev, dict):
                        audit(f"device:{row['name']}", str(ev.get("kind", "event"))[:40],
                              str(ev.get("detail", ""))[:200], row["id"])
        fresh = d.execute("SELECT * FROM devices WHERE id=?", (row["id"],)).fetchone()
        return {"server_time": iso(now()), "sync_interval": SYNC_INTERVAL, "policy": policy_for_agent(fresh)}

    return app


_DUMMY_HASH = generate_password_hash("not-a-real-password")


def _load_secret(path: Path) -> bytes:
    """Session signing key lives in the data dir, created on first run. No hardcoded secrets."""
    if path.exists():
        return path.read_bytes()
    key = secrets.token_bytes(32)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "wb") as f:
        f.write(key)
    return key
