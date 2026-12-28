# Contributing

Issues and pull requests are welcome.

**The rules of the project** (changes that break these won't be merged):
1. **Nothing covert.** The managed person can always see that Together is installed and running, and what it does. No hidden processes,
   no hidden icons, no keystroke logging, no reading of messages or browsing contents.
2. **Anything that shows the screen is opt-in on the device, time-limited, visibly indicated, and logged.**
3. **Never force-close or discard someone's unsaved work.** Locking goes to the sign-in screen and closes nothing.
4. **A documented recovery path** must always exist.
5. **Don't claim a feature works until it is tested.** Windows- and Android-specific code needs a note on how it was tested.

**Running the tests**
```bash
cd server && pip install -r requirements.txt pytest && python -m pytest          # server
cd agent && go test ./... && GOOS=windows go vet ./...                           # agent
pip install playwright && playwright install chromium
python scripts/e2e.py                                                            # real server + real agent (Linux dry-run)
python scripts/ui_test.py                                                        # dashboard in headless Chromium
```
The Android app builds with `gradle :app:assembleDebug` in `android/` (JDK 17 + Android SDK), or via the CI workflow.
