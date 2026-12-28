# Installation

## 1. Server (Ubuntu box)

```bash
cd together
docker compose up -d --build
docker compose exec together-server python -m together_server create-admin --username parent
```

Then give it HTTPS without opening a router port. Either:

* **Cloudflare Tunnel** (best when the controller isn't technical: just a web address and a password): see `docs/cloudflare.md`.
* **Tailscale** (fine for your own devices): `sudo tailscale serve --bg --https=443 http://127.0.0.1:8099`.

The compose file binds to `127.0.0.1` only.
Back up the `together-data` Docker volume (it holds the database and the session key).

## 2. Windows PC

Before you start:

1. The managed account must be a **Standard (non-administrator) Windows account**, and a *different* administrator account must exist
   (the controller's). If you are moving your own account from Administrator to Standard, follow `docs/admin-split.md` first.
2. Run `enroll` from the administrator account, never from the managed one (the tool refuses that by default).
3. The PC reaches the server over the internet (Cloudflare address) or Tailscale. Enforcement continues from the
   cached rules if the connection is down; you just lose remote control.
4. Set Chrome as the default browser for the managed account.

Then, from your administrator account:

1. In the dashboard press **Generate enrollment code**.
2. Copy `together-agent.exe` to the PC and open **PowerShell as Administrator** in that folder:

```powershell
.\together-agent.exe enroll --server https://<server>.<tailnet>.ts.net --code ABCD-EFGH --managed-user kid
```

3. The command prints a **recovery code once**. Write it on paper and keep it away from the managed user.
4. It installs the agent as the scheduled task **Together Agent** (runs as SYSTEM at boot). Check Task Scheduler, or run
   `together-agent.exe status` (anyone can run it).

Do `docs/windows-test-checklist.md` once before relying on it.

## Remove it

`together-agent.exe uninstall --purge` as Administrator.
