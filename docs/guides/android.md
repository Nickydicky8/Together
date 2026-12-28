# Android phone (screenshots + live view)

It is independent of the Windows agent. It needs a **v0.4+ server** (Step A) and a way to build the APK: either GitHub Actions (see the end of this page, easiest) or Android Studio (Steps B-D).

> **Status.** The server side is covered by automated tests. The phone app has been run on one real phone; other Android 11+ devices may differ. Bug reports welcome.

## What you get
| | |
|---|---|
| **Screenshots** | One small picture every 2 / 5 / 15 minutes (you choose in the dashboard, default 5) **only while the phone's screen is on and unlocked**. Kept on your server **7 days**, then deleted automatically. You can delete them all by hand any time. |
| **Live view** | The dashboard shows the phone screen as a picture that refreshes every ~2 seconds, for 5 / 15 / 30 / 60 minutes. **Nothing is recorded**; the server keeps only the newest picture and drops it when live view ends. |
| **Always visible** | A notification is on the phone whenever the app runs. During live view it turns into a loud **LIVE VIEW** notification. The app lists every screenshot it sent. |
| **Never** | It does not read text on screen, passwords, or what you type. Screens that apps mark as secure (banking apps, most password managers) come out black. |

### Why it works this way (limits of Android)
- Android only lets an app screenshot other apps if you turn on an **Accessibility service** for it. That is a manual switch in
  Settings (step E3). Android will warn you about it; that warning is expected.
- The "record my screen" system feature asks permission every single time on Android 14+, so it can't do on-demand viewing. That
  is why live view here is a fast picture refresh, not video.
- Needs **Android 11 or newer**.

---

## Step A. Update the server to v0.4+
In the repository folder on your server: `git pull && docker compose up -d --build`. Your data (the `together-data` volume, including
screenshots) is kept. To change how long screenshots are kept, set `TOGETHER_SCREENSHOT_DAYS` (default 7) under `environment:` in `docker-compose.yml`.

## Step B. Install Android Studio (PC)
1. Download Android Studio from developer.android.com/studio, install with defaults, open it, let it download the SDK it asks for.
2. **File → Open** → choose the `android` folder from the unzipped project (the one containing `settings.gradle.kts`).
3. If a "Trust project" box appears, choose Trust. If it offers **Gradle sync**, press it. The first sync downloads things and can take
   5-10 minutes. If it asks to use or download Gradle, accept.

## Step C. Put your phone in developer mode
1. Phone **Settings → About phone** → tap **Build number** 7 times.
2. **Settings → System → Developer options** → turn on **USB debugging**.
3. Plug the phone into the PC, tap **Allow** on the phone. The phone's name should appear at the top of Android Studio.

## Step D. Build and install
Press the green **Run ▶** button. The app "Together" opens on the phone.
If the build fails, copy the **first red error** from the Build panel and paste it into an issue.

## Step E. Set it up on the phone
1. In the dashboard press **Generate enrollment code**.
2. In the phone app type your server address (for example `https://together.example.com`) and the code, then **Add this phone**. A **Together is on** notification appears.
3. In the app: **1. Allow notifications** → Allow.
4. **2. Turn on "Together screenshots" in Accessibility** → find **Together screenshots** (maybe under *Installed apps*) → switch **On** → accept the warning.
   - If the switch is greyed out ("Restricted setting"): Settings → Apps → Together → ⋮ menu → **Allow restricted settings**, then try again.
5. **3. Let Together run in the background** → pick Together → **Don't optimize / Unrestricted**. Without this Android may stop it after a while.

## Step F. Test it
| Test | Do | Pass if |
|---|---|---|
| Shows up | Dashboard | "My Android phone" card appears, **Online** |
| Screenshot | Dashboard → Screenshots → **Every 2 min**; use the phone, wait 2-3 min | A thumbnail appears; the phone's list says "Screenshot sent" |
| Screen off | Lock the phone for 5 min | **No** new screenshots while it's locked |
| Live view | Dashboard → Live view → **5 min** with the phone unlocked | Picture refreshes every ~2 s; phone shows the LIVE VIEW notification |
| Stop | **Stop now** | Notification returns to normal; picture disappears |
| Retention | (automatic) | Pictures older than 7 days vanish |
| Reboot | Restart phone | "Together is on" notification returns by itself within a minute of unlocking |

## Troubleshooting
| Symptom | Fix |
|---|---|
| Card says Offline | Phone has no internet, or battery optimisation stopped it (Step E5). Open the app once. |
| App says Accessibility **OFF** | Redo Step E4. Android turns it off if the app is force-stopped. |
| Live view says "failed: … accessibility" | Same as above. |
| Black pictures | The app on screen blocks screenshots (banking etc.). Normal. |
| "Couldn't add the phone: invalid or expired enrollment code" | Codes last 15 minutes and work once. Make a new one. |
| Build error | Open an issue with the first red line. |

## Removing it
In the app: **Stop sharing and remove this phone from Together**. Then in the dashboard press **Remove device** (this also deletes its
saved screenshots). Finally turn off the Accessibility service in Settings.

---

## Easiest: let GitHub build the APK (no Android Studio)
This repository already has a workflow (`.github/workflows/ci.yml`). Fork the repo, open the **Actions** tab, and run **CI**
(or push any change). When the `android` job is green, download the **together-phone-debug-apk** artifact, unzip it, copy `app-debug.apk`
to the phone, and open it (Android asks once to allow installs from that app). Then continue at **Step E**. Tagged releases (`v*`) also
attach the APK and the Windows agent to the GitHub Release page.

The APK is **debug-signed**, which is fine for your own phone. Install updates over the old one; settings are kept.
