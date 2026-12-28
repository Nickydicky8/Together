# Security, privacy and threat model

## What it does and does not collect
Collected: device name, managed account names, online/offline, which policy version is applied, and enforcement events
("locked 1 session", "closed firefox.exe x2"). Never collected: keystrokes, passwords, page URLs, browsing contents, messages, and no screenshots are ever taken or stored. The one thing that shows the screen is **Live view** (below).
The managed user can always see the agent (Task Scheduler entry, Together messages) and read `C:\ProgramData\Together\status.json` and `agent.log`.

## How it is protected
* Admin sign-in: scrypt-hashed passwords, 5 failures per 15 min lockout, HttpOnly + SameSite=Strict cookies, custom-header CSRF guard, strict CSP.
* Devices: random 256-bit token per device (only its hash is stored), single-use 15-minute enrollment codes, removal revokes the token.
* The agent only makes outbound requests; the server never connects to the PC. It refuses `http://` unless told otherwise.
* Token, cached policy and recovery state live in `C:\ProgramData\Together\private`, readable only by SYSTEM and Administrators.
* The agent validates every policy and rejects what it doesn't understand instead of half-applying it.
* No secrets in the code: the session key is generated into the data volume on first run.

## What this does NOT stop
This is for accountability, not for beating a determined person with physical access.
* **Administrator rights.** If the managed account is an administrator, everything here can be undone. Use a Standard account.
* **Boot from USB / reset Windows.** Use a BIOS/UEFI password, disable USB boot, and enable BitLocker if that matters.
* **Renamed or portable browsers.** Browsers are recognised by executable name. A renamed `firefox.exe` in a user folder is not caught.
  On Windows Pro/Enterprise, AppLocker/WDAC can allow only signed Chrome; that is a planned hardening step.
* **Browser-like apps.** Electron apps, game launchers with built-in browsers and WebView2 are not browsers here and are not closed.
* **Other computers, phones and networks** are out of scope.
* **Admin window ends at sign-out.** Windows keeps the elevated rights of an already signed-in session until that session ends. The agent removes the group membership on time and asks the person to sign out; it does not force a sign-out (that could lose work). Someone who stays signed in keeps elevated rights until they sign out.
* **You run the server.** Whoever has root on the server can edit its database or reset the controller's password. Together is an honor system unless the server is hosted by the controller.
* **Closing a browser can lose unsaved page data.** The warning gives a grace period (default 10 s, configurable 0–600 s).
* **Lock = disconnect to the sign-in screen.** Nothing is closed, but a held lock lets someone sign in for a couple of seconds before it repeats.
* **PC asleep or off:** nothing can be sent; the latest rules apply as soon as it wakes and syncs (~5 s).
* **Local clock:** held-lock expiry uses the PC's clock; standard users can't change it by default.

Administrator accounts are never touched: only the accounts passed with `--managed-user` are locked or have browsers closed.

## Live view (v0.3)

What it is: the controller can, for a limited time, watch whatever the PC's **OBS Virtual Camera** shows (your screens and webcam scene), using VDO.Ninja (peer-to-peer; nothing is recorded or stored by Together).

What keeps it honest:
* **Off unless allowed at the PC.** The agent ignores live view requests unless an administrator ran `enroll --allow-live-view` (or `config --allow-live-view on`) on that PC. The server cannot turn it on by itself.
* **On demand and time-limited** (15 minutes to 2 hours). It stops by itself, and the controller can stop it sooner.
* **Always visible:** a red "LIVE VIEW" badge sits on top of the screen the whole time (if it cannot start, the stream does not start), the Chrome window shows on the taskbar, `status.json` says so, and the audit log records every start and stop. There is no approval prompt, by your choice.
* **The person can end it:** closing the badge's program or the stream window stops everything and it will not restart until the controller starts a new one. Recovery mode (`recover`) also stops it.
* **No microphone** is used. One-time random stream id and password per start.
* **What it cannot do:** it cannot start by itself, cannot work while nobody is signed in, and cannot capture anything other than what OBS outputs.

Limits to know: the agent starts OBS (or, if OBS was already open, you must have its Virtual Camera running) and a minimised Chrome window as the managed user. Someone who can sign in as an administrator on the PC can switch the feature off. As with everything here, whoever has root on the server can read the viewer link.

## Android phone (v0.4)
- The phone app is opt-in on the phone itself: it needs a one-time enrollment code, an Accessibility switch that only the phone's
  owner can turn on, and it always shows a notification (a loud one during live view).
- It sends only screenshots (every N minutes while the screen is on and unlocked) and, during live view, a small picture every ~2 s.
  It never reads screen text or keystrokes. Secure screens come out black.
- On the server, screenshots are stored as plain JPEG files in the data volume, only visible to a signed-in controller, kept 7 days
  (`TOGETHER_SCREENSHOT_DAYS`), and deletable at any time. Live view keeps only the newest frame, and deletes it when live view ends.
  Anyone with root on the server can read those files: this is an honor-system design.
- Uploads are validated as JPEG, capped at 3 MB, and rate limited. Every start, stop and setting change is in the activity log.
- The phone lists everything it sent, and its owner can remove it at any time (the controller sees it go offline).
