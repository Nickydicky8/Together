"""SQLite access. One connection per request; explicit transactions."""
from __future__ import annotations

import sqlite3
from contextlib import contextmanager
from pathlib import Path

SCHEMA = """
CREATE TABLE IF NOT EXISTS admins(
  id INTEGER PRIMARY KEY, username TEXT UNIQUE NOT NULL,
  pw_hash TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS devices(
  id INTEGER PRIMARY KEY, name TEXT NOT NULL, token_hash TEXT UNIQUE NOT NULL,
  hostname TEXT, agent_version TEXT, managed_users TEXT NOT NULL DEFAULT '[]',
  policy TEXT NOT NULL, policy_version INTEGER NOT NULL DEFAULT 1,
  applied_policy_version INTEGER NOT NULL DEFAULT 0,
  handled_lock_seq INTEGER NOT NULL DEFAULT 0,
  recovery_active INTEGER NOT NULL DEFAULT 0,
  enrolled_at TEXT NOT NULL, last_seen TEXT, revoked INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS enrollment_codes(
  id INTEGER PRIMARY KEY, code_hash TEXT UNIQUE NOT NULL,
  expires_at TEXT NOT NULL, used INTEGER NOT NULL DEFAULT 0, created_by TEXT);
CREATE TABLE IF NOT EXISTS audit(
  id INTEGER PRIMARY KEY, ts TEXT NOT NULL, actor TEXT NOT NULL,
  device_id INTEGER, action TEXT NOT NULL, detail TEXT);
CREATE INDEX IF NOT EXISTS audit_device ON audit(device_id, id);
CREATE TABLE IF NOT EXISTS screenshots(
  id INTEGER PRIMARY KEY, device_id INTEGER NOT NULL, taken_at TEXT NOT NULL,
  uploaded_at TEXT NOT NULL, size INTEGER NOT NULL, app_label TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS screenshots_device ON screenshots(device_id, taken_at);
"""


def connect(path: Path) -> sqlite3.Connection:
    db = sqlite3.connect(str(path), timeout=10, isolation_level=None)  # autocommit; we BEGIN explicitly
    db.row_factory = sqlite3.Row
    db.execute("PRAGMA journal_mode=WAL")
    db.execute("PRAGMA foreign_keys=ON")
    return db


# Columns added after v0.1. Existing databases are upgraded in place; no data is touched.
MIGRATIONS = [
    ("devices", "admin_granted", "INTEGER NOT NULL DEFAULT 0"),
    ("devices", "live_view_state", "TEXT NOT NULL DEFAULT ''"),
    ("devices", "kind", "TEXT NOT NULL DEFAULT 'windows'"),
]


def migrate(db: sqlite3.Connection) -> None:
    for table, column, decl in MIGRATIONS:
        cols = {r["name"] for r in db.execute(f"PRAGMA table_info({table})")}
        if column not in cols:
            db.execute(f"ALTER TABLE {table} ADD COLUMN {column} {decl}")


def init(path: Path) -> None:
    db = connect(path)
    try:
        db.executescript(SCHEMA)
        migrate(db)
    finally:
        db.close()


@contextmanager
def tx(db: sqlite3.Connection):
    db.execute("BEGIN IMMEDIATE")
    try:
        yield db
    except BaseException:
        db.execute("ROLLBACK")
        raise
    else:
        db.execute("COMMIT")
