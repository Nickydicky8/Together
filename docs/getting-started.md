# Getting started

Do these in order. Each step says what you need.

| Step | What | Where |
|---|---|---|
| 1 | Run the server | your server (Linux with Docker) |
| 2 | Give it HTTPS | [cloudflare.md](cloudflare.md) or Tailscale (below) |
| 3 | Try the dashboard (demo) | any browser |
| 4a | Windows: test on a throwaway account | [guides/windows-test-account.md](guides/windows-test-account.md) |
| 4b | Windows: move your daily account to Standard (optional, makes it harder to bypass) | [guides/windows-standard-account.md](guides/windows-standard-account.md), background in [admin-split.md](admin-split.md) |
| 4c | Windows: live view (optional) | [guides/windows-live-view.md](guides/windows-live-view.md) |
| 5 | Android phone (optional) | [guides/android.md](guides/android.md) |

## 1. Run the server
Needs Docker and Docker Compose.
```bash
git clone https://github.com/<you>/<repo>.git together
cd together
docker compose up -d --build
docker compose ps                                 # together-server should be "running"
docker compose exec together-server python -m together_server create-admin --username parent
```
The last command asks for the controller's password (12+ characters). The controller can later change it from the dashboard (**Password** button).
The dashboard is now at `http://127.0.0.1:8099` on the server. It is bound to loopback on purpose.
Back up the `together-data` Docker volume: it holds the database, the session key and screenshots.

## 2. HTTPS
* **Cloudflare Tunnel** (best when the controller isn't technical: a normal address and a password). Free; needs a domain on Cloudflare. See [cloudflare.md](cloudflare.md).
* **Tailscale** (fine for your own devices): `sudo tailscale serve --bg --https=443 http://127.0.0.1:8099`.

Both PCs/phones and the controller must be able to reach that HTTPS address. The agents refuse plain `http://` unless told otherwise.

## 3. Look around
Open the address, press **Try the demo**. The demo is entirely in your browser (it makes no requests to the server) and shows two fake PCs and a fake phone.

## 4. Add devices
In the dashboard press **Generate enrollment code** (valid 15 minutes, one use), then follow the guide for the device. Every device shows
**Online/Offline** and a "waiting / applied on the device" confirmation for every change.

## Updating
`git pull && docker compose up -d --build` on the server. Data is kept. Download the new `together-agent.exe` / APK from Releases and run
`together-agent.exe upgrade` on PCs (it keeps the enrollment).

## Recovery and uninstall
See [recovery.md](recovery.md). Every enrollment prints a one-time **recovery code**: keep it safe.
