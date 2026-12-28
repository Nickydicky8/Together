# Moving to a Standard daily account (without losing anything)

Goal: your everyday account stops being an administrator, so Together's rules can't simply be switched off,
while you keep the ability to install software through the controller's **Admin window**.

**What changes:** only your account's group membership. It is the same account and the same profile, so your files,
documents, desktop, browser profiles, per-user apps, settings and Start menu stay exactly as they are. Apps installed
for everyone (Program Files) keep working. Do a backup or a restore point first anyway.

## Order matters (so you never end up with no administrator)

1. **Do the admin-only setup now**, while you still can: WSL, Docker Desktop, drivers, VPN clients, anything that
   needs elevation to install or first run. (Docker Desktop also needs your account in the `docker-users` group;
   add it now, that survives the change.)
2. **Create the controller's administrator account:** Settings → Accounts → Other users → Add account → "I don't have this person's
   sign-in information" → "Add a user without a Microsoft account". Give it a name such as `TogetherAdmin` and a password
   that **the controller chooses** (or sets over a call). Then Change account type → **Administrator**.
3. **Prove it works:** sign out, sign in as `TogetherAdmin`, open an elevated PowerShell (Win+X → Terminal (Admin)). Sign out again.
4. **Demote yourself:** sign in as `TogetherAdmin` → Settings → Accounts → Other users → your account → Change account type → **Standard user**.
5. **Enroll from `TogetherAdmin`** (elevated PowerShell) with `--managed-user <your local account name>`
   (`whoami` shows it as `PCNAME\name`; use the `name` part).
6. Sign in as yourself. Everything is where you left it. For software that needs admin, ask the controller for an Admin window.

## Day-to-day without admin
* SSH/SCP/rsync, `git`, `curl`, the browser, VS Code (user install), Python (user install), `winget install --scope user <app>`, WSL: all work as Standard.
* Installers that ask for an administrator password: ask the controller for a 30/60/120-minute **Admin window**, then **sign out and back in**,
  install, and sign out and in again when it ends. Windows keeps the elevated rights of a signed-in session until sign-out, so Together asks you to sign out at both ends.
