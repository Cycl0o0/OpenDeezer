package fr.cyclooo.opendeezer.engine

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import org.json.JSONArray
import org.json.JSONObject

internal data class MixChoice(val id: String, val title: String)
internal data class MixGroup(val title: String, val enabled: Boolean, val edited: Boolean)

internal class MixReview(val choice: MixChoice, private val json: JSONObject) {
    private fun groups(key: String) = json.optJSONArray(key).objects {
        MixGroup(it.getString("Title"), it.getBoolean("Enabled"), it.getBoolean("Edited"))
    }

    val included = groups("Considered")
    val excluded = groups("Excluded")
    val canReset = json.optBoolean("Customizable") && (included + excluded).any { it.edited }
}

private fun <T> JSONArray?.objects(read: (JSONObject) -> T): List<T> =
    if (this == null) emptyList() else List(length()) { read(getJSONObject(it)) }

/** One preview becomes the playing mix only after a successful activation. */
internal class FlowMix(
    val listener: String,
    val handle: String,
    val title: String,
    initial: List<Track>,
) {
    var rows by mutableStateOf(initial)
    var choices by mutableStateOf(emptyList<MixChoice>())
    var version: Long? = null
    val current get() = listener.isNotEmpty() && listener == Engine.libraryListener()

    suspend fun send(action: String, configure: JSONObject.() -> Unit = {}): JSONObject? =
        Engine.flowSession(listener, JSONObject().put("action", action).put("handle", handle).apply(configure))

    suspend fun discover(): Boolean {
        val reply = send("tuners") ?: return false
        if (!current || reply.optString("status") !in listOf("ok", "partial")) return false
        choices = runCatching {
            reply.optJSONArray("tuners").objects { MixChoice(it.getString("id"), it.getString("title")) }
                .filter { it.id.isNotBlank() && it.title.isNotBlank() }
        }.getOrDefault(emptyList())
        return reply.optString("status") == "ok"
    }
}
