# Recovery and emergency access

If the server, Tailscale or the administrator is unavailable and the PC is locked or restricted:

1. **Recovery code** (printed once at enrollment). From any Administrator account on that PC (the managed account is not one):
   `together-agent.exe recover --code XXXX-XXXX-XXXX-XXXX --minutes 60` pauses all enforcement for up to 4 hours at a time.
   The dashboard shows "Recovery mode" and the managed user sees it in `status.json`.
2. **Remove Together completely:** `together-agent.exe uninstall --purge` as Administrator.
3. **If nobody has an Administrator password:** boot Windows recovery or reset the account password with your Microsoft/local-account process,
   then do step 2. This is deliberate: Together has no backdoor.

Agree in advance who holds the recovery code and Administrator password (a sealed envelope with a trusted person works well),
so a lock can't become a lockout when the administrator is away.
