package com.together.phone

import android.accessibilityservice.AccessibilityService
import android.graphics.Bitmap
import android.view.Display
import android.view.accessibility.AccessibilityEvent
import java.io.ByteArrayOutputStream
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/**
 * Takes screenshots, and nothing else. It never reads on-screen text and never sees typing.
 * It only remembers the name of the app that is in front, so screenshots can be labelled.
 * It acts only when TogetherService asks, and TogetherService only asks while the controller has
 * screenshots or live view turned on.
 */
class ShotService : AccessibilityService() {
    @Volatile var foregroundPackage: String = ""

    override fun onServiceConnected() {
        instance = this
    }

    override fun onAccessibilityEvent(event: AccessibilityEvent?) {
        if (event?.eventType == AccessibilityEvent.TYPE_WINDOW_STATE_CHANGED) {
            val pkg = event.packageName?.toString() ?: return
            if (pkg != "com.android.systemui") foregroundPackage = pkg
        }
    }

    override fun onInterrupt() {}

    override fun onDestroy() {
        if (instance === this) instance = null
        super.onDestroy()
    }

    fun appLabel(): String {
        val pkg = foregroundPackage
        if (pkg.isEmpty()) return ""
        return try {
            packageManager.getApplicationLabel(packageManager.getApplicationInfo(pkg, 0)).toString()
        } catch (e: Exception) { pkg }
    }

    /** Blocks up to 6 s. Returns a JPEG no wider than maxWidth, or null. Must not be called from the main thread. */
    fun capture(maxWidth: Int, quality: Int): ByteArray? {
        var result: ByteArray? = null
        val latch = CountDownLatch(1)
        try {
            takeScreenshot(Display.DEFAULT_DISPLAY, mainExecutor, object : TakeScreenshotCallback {
                override fun onSuccess(shot: ScreenshotResult) {
                    try {
                        val hw = Bitmap.wrapHardwareBuffer(shot.hardwareBuffer, shot.colorSpace)
                        val soft = hw?.copy(Bitmap.Config.ARGB_8888, false)
                        hw?.recycle()
                        shot.hardwareBuffer.close()
                        if (soft != null) {
                            val scale = if (soft.width > maxWidth) maxWidth.toFloat() / soft.width else 1f
                            val out = if (scale < 1f)
                                Bitmap.createScaledBitmap(soft, (soft.width * scale).toInt(), (soft.height * scale).toInt(), true)
                            else soft
                            val bos = ByteArrayOutputStream()
                            out.compress(Bitmap.CompressFormat.JPEG, quality, bos)
                            result = bos.toByteArray()
                            if (out !== soft) out.recycle()
                            soft.recycle()
                        }
                    } catch (e: Exception) {
                        result = null
                    } finally {
                        latch.countDown()
                    }
                }

                override fun onFailure(errorCode: Int) {
                    latch.countDown()
                }
            })
        } catch (e: Exception) {
            return null
        }
        latch.await(6, TimeUnit.SECONDS)
        return result
    }

    companion object {
        @Volatile var instance: ShotService? = null
    }
}
