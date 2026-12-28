# Your daily account becomes Standard (about 30 minutes, once per PC)

**Only do this after the test-account guide passed.** Do one PC (the gaming PC) first and live with it for a few days before doing the second.

Your account is `YOURACCOUNT`. Becoming Standard changes group membership only. Files, desktop, browser profiles, per-user apps and settings are untouched.

## Before you start (10 minutes)
1. **Restore point:** Start -> "Create a restore point" -> Create. Name it `before-together`.
2. **Do any admin-only setup now**: WSL, Docker Desktop (also add yourself to `docker-users`), drivers, VPN programs, and any installer that asks for admin. After this, such installs need an Admin window.
3. **Decide the controller's password** with the controller. They should type it themselves (or you tell it to them, they write it down). You do not need to know it afterwards, but the recovery code and this password are what keep you from being stuck, so keep both written down somewhere the controller has access to.

## Step 1. Create the controller's admin account
In an **Administrator PowerShell** (as YOURACCOUNT):
```powershell
net user TogetherAdmin * /add
net localgroup Administrators TogetherAdmin /add
```
It asks you to type a password twice (nothing shows as you type). Use the one decided above.

## Step 2. Prove it works BEFORE touching your account
1. Start -> click your picture -> **Sign out**, then sign in as **TogetherAdmin** (the first sign-in takes a minute while Windows sets it up).
2. Right-click Start -> **Terminal (Admin)**. A real administrator sees only a **Yes/No** box. If instead it asks for a
   **password or PIN for another account (such as YOURACCOUNT)**, TogetherAdmin is NOT an administrator yet. Fix it: type YOURACCOUNT's PIN/password
   into that box (it is still an admin, so the terminal opens), then run:
```powershell
net localgroup Administrators TogetherAdmin /add
net localgroup Administrators
```
   The list must now include `TogetherAdmin`. Sign out, sign back in as TogetherAdmin, and open Terminal (Admin) again: now only Yes/No.
3. Stay signed in as TogetherAdmin for the next steps.

## Step 3. Make YOURACCOUNT a Standard user (from TogetherAdmin)
Settings -> Accounts -> **Other users** -> click **YOURACCOUNT** -> **Change account type** -> **Standard User** -> OK.
(If YOURACCOUNT isn't listed, run in the admin terminal: `net localgroup Administrators YOURACCOUNT /delete`.)

Check, still in the admin terminal:
```powershell
net localgroup Administrators
```
It should list `TogetherAdmin` (and the built-in Administrator) but **not** YOURACCOUNT.

## Step 4. Enroll YOURACCOUNT as the managed account (still TogetherAdmin)
1. On your phone, in the dashboard, -> **Generate enrollment code**.
2. In the admin terminal (replace ABCD-EFGH):
```powershell
cd C:\Together
.\together-agent.exe enroll --server https://together.example.com --code ABCD-EFGH --managed-user YOURACCOUNT
```
3. **Write down the recovery code** it prints. Give it to the controller (or keep it where you can't reach it casually, that is the point).
4. Dashboard shows the PC Online.

## Step 5. Go back to your own account and check
Sign out, sign in as **YOURACCOUNT**. Check:
* Your desktop, files, Chrome and apps are exactly as before.
* Right-click Command Prompt -> Run as administrator now asks for the **TogetherAdmin** password, not yours (expected: this is how the controller stays in charge). During the test you could elevate with YOURACCOUNT's PIN only because YOURACCOUNT was still an administrator.
* Dashboard -> **Admin access -> 30 min**. Sign out and in as YOURACCOUNT: now installers can elevate. **End now** when done.
* From now on, for day-to-day installs without admin: `winget install --scope user <app>`.

## If something goes wrong
* Locked out or confused: sign in as **TogetherAdmin**, then `together-agent.exe recover --code <recovery code> --minutes 60`.
* Want to go back: sign in as TogetherAdmin, run `together-agent.exe uninstall --purge`, then
  `net localgroup Administrators YOURACCOUNT /add`. Then the restore point is only needed if files were somehow lost (they won't be).
