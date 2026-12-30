package fr.cyclooo.opendeezer

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import fr.cyclooo.opendeezer.engine.Playlist
import org.json.JSONObject

/** A draft and the original snapshot belong to the listener who opened this form. */
class PlaylistForm(
    val listener: String,
    playlist: Playlist? = null,
) {
    enum class Phase { Initial, Loading, Ready, Invalid, Saving, Changed, ReadOnly, Unavailable, Unconfirmed, Closed }

    private val id = playlist?.id
    private val owner = playlist?.ownerId

    val creating = id == null
    var phase by mutableStateOf(if (creating) Phase.Ready else Phase.Initial)
        private set
    var title by mutableStateOf("")
    var description by mutableStateOf("")
    var visibility by mutableStateOf("private")
    private var before: JSONObject? = null
    val editable get() = phase == Phase.Ready || phase == Phase.Invalid
    val canSave get() = editable && title.isNotBlank() && (creating || before != null)

    suspend fun load(send: suspend (String, JSONObject) -> JSONObject?) {
        if (creating || phase !in listOf(Phase.Initial, Phase.Changed, Phase.Unavailable)) return
        phase = Phase.Loading
        val reply = send(listener, JSONObject().put("action", "details").put("id", id))
        when (reply?.optString("status")) {
            "listener" -> phase = Phase.Closed
            "readonly" -> phase = Phase.ReadOnly
            "ok" -> {
                val details = reply.optJSONObject("details")
                if (owner.isNullOrBlank() || owner == "0" || details?.opt("ownerId") != owner) {
                    phase = Phase.ReadOnly
                    return
                }
                val settings = details.optJSONObject("settings")
                val name = settings?.opt("title") as? String
                val text = settings?.opt("description") as? String
                val mode = settings?.opt("visibility") as? String
                if (details.opt("id") != id || name.isNullOrBlank() ||
                    text == null || mode == null || mode !in listOf("private", "public", "collaborative")
                ) {
                    phase = Phase.Unavailable
                    return
                }
                before = details
                title = name
                description = text
                visibility = mode
                phase = Phase.Ready
            }
            else -> phase = Phase.Unavailable
        }
    }

    suspend fun save(send: suspend (String, JSONObject) -> JSONObject?, refresh: () -> Unit) {
        if (!canSave) return
        phase = Phase.Saving
        val settings = JSONObject().put("title", title).put("description", description).put("visibility", visibility)
        val request = JSONObject().put("action", if (creating) "create" else "update").put("settings", settings)
        before?.let { request.put("before", it) }
        val reply = send(listener, request)
        when (reply?.optString("status")) {
            "listener" -> phase = Phase.Closed
            "readonly" -> phase = Phase.ReadOnly
            "changed" -> phase = Phase.Changed
            "invalid" -> phase = Phase.Invalid
            else -> {
                // A missing acknowledgement can follow a committed create. Check once and never replay.
                val savedId = reply?.opt("id") as? String
                val confirmed = reply?.optString("status") == "ok" && !savedId.isNullOrBlank() &&
                    savedId.first() != '0' && savedId.all { it in '0'..'9' } && (creating || savedId == id)
                phase = if (confirmed) Phase.Closed else Phase.Unconfirmed
                refresh()
            }
        }
    }
}
