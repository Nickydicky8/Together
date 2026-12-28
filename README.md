# Together

**Self-hosted accountability and parental controls for Windows PCs and Android phones, with no cloud account and nothing hidden.**

A small web server you run yourself (a home server, a Raspberry Pi, a VPS) holds the rules. A visible agent on each device enforces them,
even when the internet is down. A "controller" (a parent, partner or accountability buddy) uses a simple phone-friendly dashboard to change them.

It is built for **consenting adults and families**. The person being managed can always see that Together is installed, what it is
doing, and how to get out in an emergency. See [Responsible use](#responsible-use).

```
   Controller (phone/laptop)                      Managed devices
   ┌───────────────────────┐         ┌───────────────────────────────────────────┐
   │  Parent Portal        │  HTTPS  │  Windows PC    Together Agent (Go, SYSTEM)│
   │  (web dashboard,      │◄───────►│  • lock now / hold lock    • browser rules│
   │   works as a phone    │ tunnel  │  • admin-window    • live view (opt-in)   │
   │   page, has a demo)   │         │                                           │
   └──────────┬────────────┘         │  Android phone  Together app (Kotlin)     │
              │                      │  • timed screenshots  • live view         │
              ▼                      │  • always-on notification, sent-log       │
   ┌───────────────────────┐         └───────────────────────────────────────────┘
   │  Together Server      │◄── devices poll outbound every ~5 s; nothing connects in
   │  Flask + SQLite       │
   │  Docker, 1 container  │   Exposed through a Cloudflare Tunnel or Tailscale (no open router port)
   └───────────────────────┘
```

## What it does

| | Windows PC | Android phone |
|---|---|---|
| **Lock now** (one-time) / **Keep locked** for a time or until unlocked | yes (goes to the sign-in screen; **closes nothing**, with a countdown warning first) | - |
| **Only allow certain browsers** (e.g. only Chrome) | yes (others are closed after a warning) | - |
| **Admin window**: temporary administrator rights so a Standard account can still install things | yes (auto-removed, survives reboots) | - |
| **Live view** on demand, time-limited | yes: OBS virtual camera through VDO.Ninja, red on-screen badge | yes: a picture of the screen every ~2 s, nothing recorded, loud notification |
| **Automatic screenshots** | - | yes: every few minutes while the screen is on, kept 7 days |
| Works offline from cached rules | yes | n/a |
| Audit log, "Applied on the device" confirmation, recovery code, controller password change, **demo mode** | yes | yes |

**Not built yet:** daily time limits and schedules, usage tracking, app limits, DNS filtering, notifications (email/Telegram), macOS/Linux/iOS agents.
The device-to-server contract is plain JSON ([docs/api.md](docs/api.md)), so these can be added without redoing either side.

## Components

| Folder | What | Tech |
|---|---|---|
| [`server/`](server) | Central server and Parent Portal (dashboard) | Python, Flask, SQLite, plain JS; Docker; scrypt passwords, CSRF header, strict CSP, rate limits |
| [`agent/`](agent) | Windows agent, runs as a SYSTEM scheduled task | Go, standard library only; cross-compiles to one `.exe` |
| [`android/`](android) | Android app (needs Android 11+) | Kotlin, no third-party libraries |
| [`docs/`](docs) | Install, tunnel, security model, API, recovery, step-by-step guides | Markdown |
| [`scripts/`](scripts) | End-to-end test (real server + real agent) and dashboard UI test (headless Chromium) | Python |

## Quick start (about 30 minutes)

1. **Run the server.** `git clone` this repo on your server, then `docker compose up -d --build` and create the controller login.
   Put it behind HTTPS with a Cloudflare Tunnel or Tailscale. Full steps: **[docs/getting-started.md](docs/getting-started.md)**.
2. **Try the dashboard** with no devices: press **Try the demo** on the sign-in page. It never contacts the server.
3. **Windows:** download `together-agent.exe` from [Releases](../../releases), follow [the test-account guide](docs/guides/windows-test-account.md) first, then [the Standard-account guide](docs/guides/windows-standard-account.md).
4. **Android:** download the APK from Releases (or build it with the CI workflow) and follow [docs/guides/android.md](docs/guides/android.md).

## Status and honesty

* The server and dashboard are covered by automated tests (server tests and agent tests run in CI; the end-to-end and dashboard UI scripts are run by hand).
* The Windows-specific code (session locking, installer, folder permissions, admin window, live view, badge) was written on Linux and first
  tested by hand on **one Windows 11 Home PC**. The Android app was run on **one phone**. Expect rough edges on other setups, and please report them.
* This is **not** tamper-proof. Anyone with administrator access on the PC, root on the server, or the ability to uninstall the
  Android app can defeat it. It is an honor-system and accountability tool. Read [docs/security.md](docs/security.md) for the real threat model.
* The Windows agent and the Android APK are unsigned / debug-signed. Build them yourself from source if you prefer; CI shows exactly how.

## Responsible use

Together is designed so that it cannot be used secretly: a visible agent, a notification on the phone that lists everything sent,
a red badge during PC live view, no keystroke logging, no reading of messages or browsing contents, and every start/stop in an audit log.
**Use it only on devices you own or where the person using them knows about it and has agreed** (yourself, your own child, or a partner who asked for it).
Installing monitoring software on another adult's device without their knowledge is abusive and often illegal.
Contributions that make it hidden, harder to notice, or harder to remove will not be accepted ([CONTRIBUTING.md](CONTRIBUTING.md)).

If you are in a relationship where someone is monitoring you without your agreement, the Coalition Against Stalkerware (stopstalkerware.org) has resources.

## Contributing, security, license

* [CONTRIBUTING.md](CONTRIBUTING.md): project rules and how to run the tests.
* [SECURITY.md](SECURITY.md): report vulnerabilities privately.
* License: **AGPL-3.0**, see [LICENSE](LICENSE). If you run a modified version as a network service, you must offer its source to the users of that service.

## Credits

Designed and directed by Nickydicky8. Code written together with [Claude](https://claude.ai) (Anthropic).
