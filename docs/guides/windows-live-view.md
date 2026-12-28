# Live view (watch the OBS virtual camera on demand)

Order: A (server) -> B (PC) -> C (test the pieces) -> D (real test).

What it does: the controller presses **Live view** on the dashboard; the PC starts OBS with its Virtual Camera and a minimised
Chrome window that publishes it to VDO.Ninja, and a **red LIVE VIEW badge** appears in the bottom-right corner of their screen for as long as it runs.
The controller taps **Open view** to watch. It stops by itself at the time limit, or when stopped, or if you close the badge/stream window. Nothing runs 24/7.

## A. Server
Live view needs server v0.3 or newer. To update an existing install: `git pull && docker compose up -d --build` in the repo folder
(your data lives in the `together-data` Docker volume and is kept).

## B. The PC (about 5 minutes)
Sign in as the **administrator** account. Put the new `together-agent.exe` in `C:\Together`, then in **Administrator PowerShell**:
```powershell
cd C:\Together
Unblock-File .\together-agent.exe
.\together-agent.exe upgrade
.\together-agent.exe config --allow-live-view on
Stop-ScheduledTask -TaskName "Together Agent"; Start-ScheduledTask -TaskName "Together Agent"
```
`upgrade` keeps the enrollment and recovery code. `config --allow-live-view on` is someone at the PC, as an administrator, saying live view may run here.
(If the PC is not enrolled yet, enroll as usual and add `--allow-live-view` to the enroll command.)

If OBS or Chrome are not in their usual folders, add `--obs-path "D:\\path\\obs64.exe"` and/or `--chrome-path "..."` to the `config` command.

## C. Test the pieces on the PC (still as the administrator, 2 minutes)
```powershell
.\together-agent.exe liveview-test
```
It prints where it found OBS and Chrome (both must be found), then shows the red badge for under a minute. If the badge doesn't appear, open an issue with what it printed.

One-time OBS setup, signed in as **YOURACCOUNT**: open OBS, start the **Virtual Camera** once by hand (this installs it if needed), then close OBS.
Close OBS before a live view: Together starts it for you, and closes it again when the live view ends. (If OBS is already open, the stream window starts but you must have its Virtual Camera running yourself.)

## D. The real test
1. Phone: dashboard -> **Live view -> 15 min**. On the PC (as YOURACCOUNT, signed in), within ~20 seconds: the red badge appears, OBS opens in the tray, a Chrome window appears on the taskbar.
2. Phone: tap **Open view**. VDO.Ninja opens in a new tab and shows your OBS scene. (First connection can take 10-20 seconds.)
3. Press **Stop now**. The badge, the Chrome window and OBS should all close within ~15 seconds.
4. Try closing the badge from the PC mid-stream (Task Manager -> end `together-agent.exe` with the badge): everything should stop and not restart.

## If something is off
| Dashboard says | Meaning / fix |
|---|---|
| "This PC hasn't allowed live view" | Run `config --allow-live-view on` (step B) and restart the task |
| "Couldn't start (OBS not found / Chrome not found)" | Use `--obs-path` / `--chrome-path` |
| "Couldn't start (on-screen badge ...)" | The badge couldn't launch in your session; open an issue with the text |
| "Waiting: nobody is signed in" | The PC is locked or signed out; live view needs your desktop |
| "They closed it on the PC" | You (or something) closed the badge/stream window; start a new one |
| "Chrome is not allowed by the browser rules" | Live view needs Chrome allowed in the browser rules |
| Black picture | OBS's Virtual Camera wasn't running or OBS has no scene output; check OBS |
| Picture freezes after a while | Open an issue; the Chrome window may be getting throttled while minimised |

Everything it does is written to `C:\ProgramData\Together\agent.log`, `status.json` (field `live_view`) and the dashboard's activity list.
