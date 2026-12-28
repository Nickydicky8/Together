package com.together.phone

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent

/** Starts the visible service again after a reboot or app update, only if this phone is enrolled. */
class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (Store(context).enrolled) {
            try { TogetherService.start(context) } catch (e: Exception) { /* the app can be opened by hand */ }
        }
    }
}
