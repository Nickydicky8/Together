package com.together.phone

import android.Manifest
import android.app.Activity
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.text.InputType
import android.view.View
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast

/** One screen: enrol, see what is on, see exactly what was sent, and remove this phone. */
class MainActivity : Activity() {
    private lateinit var store: Store
    private val ui = Handler(Looper.getMainLooper())
    private lateinit var enrollBox: LinearLayout
    private lateinit var runBox: LinearLayout
    private lateinit var status: TextView
    private lateinit var logView: TextView
    private lateinit var serverField: EditText
    private lateinit var codeField: EditText
    private lateinit var enrollMsg: TextView

    private fun dp(n: Int) = (n * resources.displayMetrics.density).toInt()

    private fun text(s: String, size: Float = 16f, bold: Boolean = false) = TextView(this).apply {
        this.text = s; textSize = size; if (bold) setTypeface(typeface, android.graphics.Typeface.BOLD)
        setPadding(0, dp(6), 0, dp(6))
    }

    private fun button(label: String, onClick: () -> Unit) = Button(this).apply {
        text = label; isAllCaps = false; setOnClickListener { onClick() }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        store = Store(this)

        val root = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL; setPadding(dp(20), dp(24), dp(20), dp(24)) }
        root.addView(text("Together", 28f, true))

        // ----- enrol -----
        enrollBox = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        enrollBox.addView(text("Add this phone to Together. Once added, your controller can turn on screenshots and live view for this phone. A notification is always showing while that is possible, and this app lists everything that was sent. Open the dashboard, tap \"Generate enrollment code\", then enter the address and code below."))
        serverField = EditText(this).apply { hint = "https://together.example.com"; inputType = InputType.TYPE_TEXT_VARIATION_URI; setSingleLine() }
        codeField = EditText(this).apply { hint = "Code, like ABCD-2345"; inputType = InputType.TYPE_TEXT_FLAG_CAP_CHARACTERS or InputType.TYPE_CLASS_TEXT; setSingleLine() }
        enrollMsg = text("", 14f)
        enrollBox.addView(serverField); enrollBox.addView(codeField); enrollBox.addView(enrollMsg)
        enrollBox.addView(button("Add this phone") { doEnroll() })
        root.addView(enrollBox)

        // ----- running -----
        runBox = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        status = text("", 16f)
        runBox.addView(status)
        runBox.addView(text("Setup (do each once)", 18f, true))
        runBox.addView(button("1. Allow notifications") { askNotifications() })
        runBox.addView(button("2. Turn on \"Together screenshots\" in Accessibility") {
            startActivity(Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS))
        })
        runBox.addView(button("3. Let Together run in the background") {
            startActivity(Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS))
        })
        runBox.addView(text("Everything this phone sent", 18f, true))
        logView = text("", 13f).apply { setTextIsSelectable(true) }
        runBox.addView(logView)
        runBox.addView(button("Stop sharing and remove this phone from Together") { confirmRemove() })
        root.addView(runBox)

        setContentView(ScrollView(this).apply { addView(root) })
    }

    override fun onResume() {
        super.onResume()
        tick()
    }

    override fun onPause() {
        ui.removeCallbacksAndMessages(null)
        super.onPause()
    }

    private fun tick() {
        val enrolled = store.enrolled
        enrollBox.visibility = if (enrolled) View.GONE else View.VISIBLE
        runBox.visibility = if (enrolled) View.VISIBLE else View.GONE
        if (enrolled) {
            val acc = if (ShotService.instance != null) "ON" else "OFF — turn it on (step 2) or screenshots can't be taken"
            val live = store.liveUntilMs > System.currentTimeMillis()
            status.text = buildString {
                append("Connected to ${store.server}\n")
                append(store.lastStatus).append("\n")
                append("Screenshots: ").append(if (store.intervalMinutes > 0) "about every ${store.intervalMinutes} min while the screen is on" else "off").append("\n")
                append("Live view: ").append(if (live) "ON NOW — your controller can see this screen" else "off").append("\n")
                append("Accessibility setting: ").append(acc)
            }
            logView.text = store.readLog().ifEmpty { "Nothing sent yet." }
        }
        ui.postDelayed({ tick() }, 2000)
    }

    private fun askNotifications() {
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED)
            requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), 1)
        else Toast.makeText(this, "Notifications are already allowed", Toast.LENGTH_SHORT).show()
    }

    private fun doEnroll() {
        val server = try { Api.cleanServer(serverField.text.toString()) } catch (e: Exception) {
            enrollMsg.text = e.message; return
        }
        val code = codeField.text.toString()
        enrollMsg.text = "Connecting…"
        Thread {
            try {
                val r = Api.enroll(server, code, "My Android phone", Build.MODEL)
                store.server = server
                store.token = r.getString("token")
                store.log("This phone was added to Together")
                runOnUiThread {
                    askNotifications()
                    TogetherService.start(this)
                    tick()
                }
            } catch (e: ApiException) {
                runOnUiThread { enrollMsg.text = "Couldn't add the phone: ${e.message}" }
            } catch (e: Exception) {
                runOnUiThread { enrollMsg.text = "Couldn't reach the server. Check the address." }
            }
        }.start()
    }

    private fun confirmRemove() {
        android.app.AlertDialog.Builder(this)
            .setTitle("Remove this phone?")
            .setMessage("Together stops sending anything from this phone. Your controller will see it go offline.")
            .setPositiveButton("Remove") { _, _ ->
                val server = store.server; val token = store.token
                Thread {
                    try {
                        Api.sync(server, token, org.json.JSONObject().put("events",
                            org.json.JSONArray().put(org.json.JSONObject().put("kind", "phone_removed").put("detail", "removed on the phone"))))
                    } catch (e: Exception) { /* best effort */ }
                }.start()
                TogetherService.stop(this)
                store.log("This phone was removed from Together")
                store.clearEnrollment()
                tick()
            }
            .setNegativeButton("Cancel", null)
            .show()
    }
}
