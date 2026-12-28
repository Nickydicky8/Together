# Try the agent on a throwaway account (about 30 minutes)

Nothing here touches your real account (`YOURACCOUNT`). You will make a fake Standard account called `testkid`, let Together manage
only that, check that everything works, then delete it all.

## Step 1. Get the Windows program
Download `together-agent.exe` from the repository's **Releases** page (or from the latest **Actions** run's artifacts) and put it in
`C:\Together`. Windows may warn about an unknown program, or Defender may remove it, because it is not code-signed. If so: "More info" ->
"Run anyway", or Windows Security -> Protection history -> Restore. You can also build it yourself from `agent/` (`go build ./cmd/together-agent`
with `GOOS=windows`), and read every line first. The program only does what these docs describe.

## Step 2. (Server must already be running; see `docs/getting-started.md`)
Your dashboard should load over HTTPS and you should be able to sign in.

## Step 3. Make the test account
Open **PowerShell as Administrator** (Start -> type PowerShell -> right-click -> Run as administrator):
```powershell
net user testkid "Test-Kid-Pass-123" /add
```
That makes a Standard account (no admin rights).

## Step 4. Enroll the PC with Together
1. Phone or PC: open `https://together.example.com`, sign in, press **Generate enrollment code** (it lasts 15 minutes).
2. In the same Administrator PowerShell (replace ABCD-EFGH with your code):
```powershell
cd C:\Together
.\together-agent.exe enroll --server https://together.example.com --code ABCD-EFGH --managed-user testkid
```
3. It prints a **recovery code** once. Write it on paper. (For the test it doesn't matter, but practice.)
4. Check: the dashboard shows a new device, **Online**, within a minute.

## Step 5. The checks
Press **Win+L**, then pick **testkid** (your own account stays signed in behind it). Sign in with `Test-Kid-Pass-123`.
Use your phone for the dashboard. Tick each off:

| # | Do this | Expect |
|---|---|---|
| 1 | Dashboard: **Lock now** | A message "locking this PC in 10 seconds, save your work" appears, then testkid's screen goes to the sign-in screen. Sign back in; it does **not** lock again |
| 2 | **Keep locked: 30 min** | Sign in as testkid: sent back to sign-in within a few seconds. Press **Unlock** on the dashboard; signing in now sticks |
| 3 | Browsers: **Chrome only**, save | In testkid open Edge: a Together message appears, then Edge closes after ~10 s. Chrome stays open |
| 4 | Win+L back to `YOURACCOUNT`, open Firefox/Edge | They work normally (only testkid is restricted) |
| 5 | Admin access: **30 min** | testkid gets a message. Sign testkid out and back in, then right-click Command Prompt -> Run as administrator: you get a simple Yes/No box and it opens (before the window it asks for an administrator's password or PIN; in this test that is YOURACCOUNT's, because YOURACCOUNT is still an admin. After Part 3 it will be TogetherAdmin's) |
| 6 | **End now** | testkid gets "window has ended". In admin PowerShell: `net localgroup Administrators` no longer lists testkid |
| 7 | Reboot the PC without signing in to anything, then sign in as testkid | Lock/browser rules still apply even before the PC contacted the server |
| 8 | testkid: open `C:\ProgramData\Together\private\config.json` | "Access denied" |
| 9 | testkid: open `C:\ProgramData\Together\status.json` | Opens (it is deliberately readable) |

If anything doesn't match, **stop and open an issue with the number and what you saw**. A screenshot helps.
If a lock ever traps you: sign in as `YOURACCOUNT` (not managed, never locked), then run `.\together-agent.exe recover --code <recovery code> --minutes 30`.

## Step 6. Clean up the test
As `YOURACCOUNT`, in Administrator PowerShell:
```powershell
cd C:\Together
.\together-agent.exe uninstall --purge
net user testkid /delete
```
Then on the dashboard, open the test device and press **Remove device**.

Passed everything? Go to `docs/guides/windows-standard-account.md`.
