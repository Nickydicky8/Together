package com.together.phone

import android.content.Context
import java.io.File
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone

/** Everything the app remembers: enrollment, last policy, and a plain-text list of what was sent. */
class Store(ctx: Context) {
    private val prefs = ctx.applicationContext.getSharedPreferences("together", Context.MODE_PRIVATE)
    private val logFile = File(ctx.applicationContext.filesDir, "sent.log")

    var server: String
        get() = prefs.getString("server", "") ?: ""
        set(v) = prefs.edit().putString("server", v).apply()
    var token: String
        get() = prefs.getString("token", "") ?: ""
        set(v) = prefs.edit().putString("token", v).apply()
    var policyVersion: Int
        get() = prefs.getInt("policy_version", 0)
        set(v) = prefs.edit().putInt("policy_version", v).apply()
    var intervalMinutes: Int
        get() = prefs.getInt("interval", 0)
        set(v) = prefs.edit().putInt("interval", v).apply()
    var liveUntilMs: Long
        get() = prefs.getLong("live_until", 0L)
        set(v) = prefs.edit().putLong("live_until", v).apply()
    var lastStatus: String
        get() = prefs.getString("status", "") ?: ""
        set(v) = prefs.edit().putString("status", v).apply()

    val enrolled: Boolean get() = server.isNotEmpty() && token.isNotEmpty()

    fun clearEnrollment() {
        prefs.edit().clear().apply()
    }

    @Synchronized
    fun log(line: String) {
        val t = SimpleDateFormat("MMM d HH:mm:ss", Locale.getDefault()).format(Date())
        val lines = (if (logFile.exists()) logFile.readLines() else emptyList()).takeLast(199) + "$t  $line"
        logFile.writeText(lines.joinToString("\n") + "\n")
    }

    @Synchronized
    fun readLog(): String = if (logFile.exists()) logFile.readLines().takeLast(40).reversed().joinToString("\n") else ""

    companion object {
        fun isoNow(): String {
            val f = SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss'Z'", Locale.US)
            f.timeZone = TimeZone.getTimeZone("UTC")
            return f.format(Date())
        }

        fun parseIso(s: String?): Long {
            if (s.isNullOrEmpty() || s == "null") return 0L
            val f = SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss'Z'", Locale.US)
            f.timeZone = TimeZone.getTimeZone("UTC")
            return try { f.parse(s)?.time ?: 0L } catch (e: Exception) { 0L }
        }
    }
}
