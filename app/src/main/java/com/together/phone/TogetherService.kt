package com.together.phone

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.app.KeyguardManager
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder
import android.os.PowerManager
import org.json.JSONArray
import org.json.JSONObject

/**
 * The always-visible part. While it runs there is a notification that says what is being shared.
 * Every 5 s it asks the server what is wanted (policy), then:
 *  - live view on:    one small picture every ~2 s, nothing stored on the server
 *  - screenshots on:  one picture every N minutes while the screen is on and unlocked
 */
class TogetherService : Service() {
    @Volatile private var running = false
    private var worker: Thread? = null
    private lateinit var store: Store
    private var lastNotifText = ""

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        store = Store(this)
        val nm = getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(NotificationChannel(CHANNEL, "Together", NotificationManager.IMPORTANCE_LOW)
            .apply { description = "Shows what Together is sharing from this phone" })
        nm.createNotificationChannel(NotificationChannel(CHANNEL_LIVE, "Together live view", NotificationManager.IMPORTANCE_HIGH)
            .apply { description = "Shown while your controller is watching live" })
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (!store.enrolled) { stopSelf(); return START_NOT_STICKY }
        startForeground(NOTIF_ID, notification("Starting…", false), ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        if (!running) {
            running = true
            worker = Thread({ loop() }, "together-loop").also { it.start() }
        }
        return START_STICKY
    }

    override fun onDestroy() {
        running = false
        worker?.interrupt()
        super.onDestroy()
    }

    private fun notification(text: String, live: Boolean): Notification {
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
        return Notification.Builder(this, if (live) CHANNEL_LIVE else CHANNEL)
            .setSmallIcon(android.R.drawable.ic_menu_view)
            .setContentTitle(if (live) "LIVE VIEW — your controller can see this screen" else "Together is on")
            .setContentText(text)
            .setStyle(Notification.BigTextStyle().bigText(text))
            .setContentIntent(open)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .build()
    }

    private fun setNotif(text: String, live: Boolean) {
        val key = "$live|$text"
        if (key == lastNotifText) return
        lastNotifText = key
        getSystemService(NotificationManager::class.java).notify(NOTIF_ID, notification(text, live))
    }

    private fun loop() {
        var lastSync = 0L
        var lastShot = System.currentTimeMillis()    // first screenshot comes one interval after start
        var lastFrame = 0L
        var liveState = ""
        var appliedVersion = 0
        val pendingEvents = JSONArray()
        val pm = getSystemService(Context.POWER_SERVICE) as PowerManager
        val km = getSystemService(Context.KEYGUARD_SERVICE) as KeyguardManager
        var wasLive = false

        while (running) {
            val now = System.currentTimeMillis()
            try {
                if (now - lastSync >= 5000) {
                    lastSync = now
                    val body = JSONObject()
                        .put("hostname", Build.MODEL)
                        .put("agent_version", "0.4.0")
                        .put("managed_users", JSONArray().put("owner"))
                        .put("applied_policy_version", appliedVersion)
                        .put("live_view_state", liveState)
                        .put("events", JSONArray(pendingEvents.toString()))
                    val r = Api.sync(store.server, store.token, body)
                    pendingEvents.let { while (it.length() > 0) it.remove(0) }
                    val p = r.getJSONObject("policy")
                    appliedVersion = p.optInt("version", appliedVersion)
                    store.policyVersion = appliedVersion
                    store.intervalMinutes = p.optJSONObject("screenshots")?.optInt("interval_minutes", 0) ?: 0
                    val lv = p.optJSONObject("live_view")
                    store.liveUntilMs = if (lv != null && !lv.isNull("stream_id")) Store.parseIso(lv.optString("until")) else 0L
                    store.lastStatus = "Last contact with the server: " + java.text.DateFormat.getTimeInstance().format(java.util.Date())
                }
            } catch (e: ApiException) {
                if (e.code == 401) {
                    store.log("The server no longer recognises this phone (removed by the controller). Stopped.")
                    store.clearEnrollment()
                    stopForeground(STOP_FOREGROUND_REMOVE)
                    stopSelf()
                    return
                }
                store.lastStatus = "Server said: ${e.message}"
            } catch (e: Exception) {
                store.lastStatus = "Can't reach the server right now"
            }

            val screenOn = pm.isInteractive && !km.isKeyguardLocked
            val shot = ShotService.instance
            val live = store.liveUntilMs > now
            val interval = store.intervalMinutes

            if (live != wasLive) {
                store.log(if (live) "Live view started by the controller" else "Live view ended")
                wasLive = live
            }

            try {
                if (live) {
                    liveState = when {
                        shot == null -> "failed: the Together accessibility setting is off"
                        !screenOn -> "waiting: screen is off or locked"
                        else -> "on"
                    }
                    setNotif("Pictures of this screen are being sent every couple of seconds. It stops by itself at " +
                        java.text.DateFormat.getTimeInstance(java.text.DateFormat.SHORT).format(java.util.Date(store.liveUntilMs)) + ".", true)
                    if (shot != null && screenOn && now - lastFrame >= 2000) {
                        lastFrame = now
                        val jpg = shot.capture(540, 50)
                        if (jpg != null) Api.uploadFrame(store.server, store.token, jpg)
                    }
                } else {
                    liveState = ""
                    setNotif(
                        if (interval > 0) "A screenshot is sent about every $interval min while the screen is on. Tap to see what was sent."
                        else "Screenshots are off. Tap to see what was sent.", false)
                    if (interval > 0 && now - lastShot >= interval * 60_000L) {
                        if (shot == null) {
                            if (now - lastShot >= interval * 60_000L * 2) store.log("Can't take screenshots: the Together accessibility setting is off")
                            lastShot = now
                        } else if (screenOn) {
                            lastShot = now
                            val jpg = shot.capture(720, 60)
                            if (jpg != null) {
                                val label = shot.appLabel()
                                Api.uploadScreenshot(store.server, store.token, jpg, Store.isoNow(), label)
                                store.log("Screenshot sent (${jpg.size / 1024} KB)" + if (label.isNotEmpty()) " — $label" else "")
                            }
                        }
                    }
                }
            } catch (e: ApiException) {
                if (e.code == 409) liveState = "stopped"    // the server closed live view meanwhile
                else store.log("Upload failed: ${e.message}")
            } catch (e: Exception) {
                store.log("Upload failed: ${e.javaClass.simpleName}")
            }

            try { Thread.sleep(if (live) 500 else 1000) } catch (e: InterruptedException) { return }
        }
    }

    companion object {
        const val CHANNEL = "together"
        const val CHANNEL_LIVE = "together_live"
        const val NOTIF_ID = 41

        fun start(ctx: Context) {
            ctx.startForegroundService(Intent(ctx, TogetherService::class.java))
        }

        fun stop(ctx: Context) {
            ctx.stopService(Intent(ctx, TogetherService::class.java))
        }
    }
}
