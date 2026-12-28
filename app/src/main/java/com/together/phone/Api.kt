package com.together.phone

import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL

class ApiException(val code: Int, message: String, val reason: String = "") : Exception(message)

/** Plain HTTPS calls to the Together server. Plain http:// is refused. */
object Api {
    fun cleanServer(raw: String): String {
        val s = raw.trim().trimEnd('/')
        require(s.startsWith("https://")) { "The server address must start with https://" }
        require(s.length > 12) { "The server address looks too short" }
        return s
    }

    private fun call(url: String, method: String, token: String?, contentType: String, body: ByteArray?,
                     extra: Map<String, String> = emptyMap(), timeoutMs: Int = 15000): JSONObject {
        val c = URL(url).openConnection() as HttpURLConnection
        try {
            c.requestMethod = method
            c.connectTimeout = timeoutMs
            c.readTimeout = timeoutMs
            c.setRequestProperty("Content-Type", contentType)
            if (token != null) c.setRequestProperty("Authorization", "Bearer $token")
            for ((k, v) in extra) c.setRequestProperty(k, v)
            if (body != null) {
                c.doOutput = true
                c.setFixedLengthStreamingMode(body.size)
                c.outputStream.use { it.write(body) }
            }
            val code = c.responseCode
            val text = (if (code in 200..299) c.inputStream else c.errorStream)?.bufferedReader()?.use { it.readText() } ?: ""
            val json = try { JSONObject(text) } catch (e: Exception) { JSONObject() }
            if (code !in 200..299) throw ApiException(code, json.optString("error", "HTTP $code"), json.optString("reason"))
            return json
        } finally {
            c.disconnect()
        }
    }

    fun enroll(server: String, code: String, name: String, deviceModel: String): JSONObject {
        val b = JSONObject()
            .put("code", code.trim())
            .put("name", name)
            .put("hostname", deviceModel)
            .put("managed_users", org.json.JSONArray().put("owner"))
            .put("agent_version", "0.4.0")
            .put("kind", "android")
        return call("$server/api/agent/enroll", "POST", null, "application/json", b.toString().toByteArray())
    }

    fun sync(server: String, token: String, body: JSONObject): JSONObject =
        call("$server/api/agent/sync", "POST", token, "application/json", body.toString().toByteArray())

    fun uploadScreenshot(server: String, token: String, jpeg: ByteArray, takenAt: String, appLabel: String): JSONObject =
        call("$server/api/agent/screenshot", "POST", token, "image/jpeg", jpeg,
            mapOf("X-Taken-At" to takenAt, "X-App-Label" to appLabel.filter { it.code in 32..126 }.take(60)), 30000)

    fun uploadFrame(server: String, token: String, jpeg: ByteArray): JSONObject =
        call("$server/api/agent/live-frame", "POST", token, "image/jpeg", jpeg, emptyMap(), 10000)
}
