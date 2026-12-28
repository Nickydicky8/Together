"""Command line: create-admin, serve (dev only)."""
from __future__ import annotations

import argparse
import getpass
import os
import sys

from werkzeug.security import generate_password_hash

from . import db as dbm
from .app import create_app, iso, now


def create_admin(username: str, password: str | None) -> int:
    app = create_app()
    if password is None:
        password = os.environ.get("TOGETHER_ADMIN_PASSWORD") or getpass.getpass("New password: ")
        if not os.environ.get("TOGETHER_ADMIN_PASSWORD") and getpass.getpass("Repeat: ") != password:
            print("Passwords differ.", file=sys.stderr)
            return 1
    if len(password) < 12:
        print("Use at least 12 characters (a passphrase is fine).", file=sys.stderr)
        return 1
    with app.app_context():
        d = dbm.connect(app.config["DB_PATH"])
        try:
            h = generate_password_hash(password)
            username = username.strip().lower()
            cur = d.execute("UPDATE admins SET pw_hash=? WHERE username=?", (h, username))
            if cur.rowcount == 0:
                d.execute("INSERT INTO admins(username, pw_hash, created_at) VALUES (?,?,?)", (username, h, iso(now())))
                print(f"Created administrator '{username}'.")
            else:
                print(f"Updated password for '{username}'.")
        finally:
            d.close()
    return 0


def main(argv=None) -> int:
    ap = argparse.ArgumentParser(prog="together-server")
    sub = ap.add_subparsers(dest="cmd", required=True)
    ca = sub.add_parser("create-admin", help="create an administrator or reset their password")
    ca.add_argument("--username", required=True)
    sv = sub.add_parser("serve", help="development server (use gunicorn in production)")
    sv.add_argument("--port", type=int, default=8080)
    sv.add_argument("--host", default="127.0.0.1")
    a = ap.parse_args(argv)
    if a.cmd == "create-admin":
        return create_admin(a.username, None)
    create_app().run(host=a.host, port=a.port, threaded=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
