# Windows test checklist (10 minutes)

The Windows-specific code (session lock, process closing, installer, folder permissions) compiles and passes `go vet`
for Windows, and the logic around it is unit-tested, but **it has not been run on a real Windows PC**. Do this on a
test Standard account first, with your administrator account signed in on the console or via another session.

1. Create a Standard account `testkid`. Enroll with `--managed-user testkid`. Expect: enrolled message, recovery code, no errors.
2. Task Scheduler shows **Together Agent**, state Running. `together-agent.exe status` prints JSON.
3. Sign in as `testkid` in another session (Win+L / Switch user). Dashboard: device **Online**.
4. Press **Lock now**. Expect: testkid's session goes to the sign-in screen within ~10 s; programs keep running after sign-in.
5. **Keep locked → 30 min**. Sign in as testkid: expect to be sent back to the sign-in screen within a few seconds. Press **Unlock**: sign-in sticks.
6. Browsers: press **Chrome only**. As testkid open Firefox and Edge: expect a Together message, then they close after the grace time. Chrome stays open. Your admin account's Firefox must be unaffected.
7. Unplug the network. Reboot. Without signing in to anything else: hold-lock and browser rules should still apply to testkid.
8. As Administrator run `together-agent.exe recover --code <code>`: enforcement pauses, `status.json` says Recovery mode.
9. As testkid try to open `C:\ProgramData\Together\private\config.json`: expect **Access denied**. `status.json` and `agent.log` are readable.
10. As testkid try to end the task / delete the folder in Program Files: expect Access denied.

11. **Admin window:** press 30 min. Expect a Together message; sign testkid out and in; testkid can now elevate an installer. Press **End now**:
    expect a "window has ended" message; `net localgroup Administrators` no longer lists testkid. Reboot mid-window: after boot testkid is removed once the window has passed.

12. **Live view** follows `docs/guides/windows-live-view.md`: badge visible, OBS + Chrome start, viewer link shows the OBS picture, Stop closes all three, closing the badge stops it for good.

Report anything that differs and I'll fix it.
