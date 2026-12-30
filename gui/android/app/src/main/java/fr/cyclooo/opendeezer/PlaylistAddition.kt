package fr.cyclooo.opendeezer

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import fr.cyclooo.opendeezer.engine.Track
import org.json.JSONArray
import org.json.JSONObject

/** The queue can advance while the destination is being chosen. */
class PlaylistAddition private constructor(
    val listener: String,
    private val album: String?,
    private val tracks: List<String>,
) {
    companion object {
        fun album(listener: String, id: String) = PlaylistAddition(listener, id, emptyList())
        fun music(listener: String, queue: List<Track>) =
            PlaylistAddition(listener, null, queue.filterNot { it.isEpisode }.map { it.id })
    }

    enum class Phase { Picking, Draft, Saving, Review, Added, Partial, Changed, Failed, Closed }
    val draft = PlaylistForm(listener)
    var phase by mutableStateOf(Phase.Picking)
        private set
    var repeats by mutableStateOf(0)
        private set
    private var token = ""
    private var destination: String? = null

    fun newPlaylist() {
        if (phase == Phase.Picking) phase = Phase.Draft
    }

    fun close(): JSONObject? {
        if (phase == Phase.Saving) return null
        val cancel = if (phase == Phase.Review) tokenRequest("cancel") else null
        phase = Phase.Closed
        return cancel
    }

    private fun tokenRequest(action: String) = JSONObject().put("action", action).put("token", token)

    suspend fun submit(
        expected: Phase,
        id: String?,
        send: suspend (String, JSONObject) -> JSONObject?,
        refresh: () -> Unit,
    ) {
        if (phase != expected) return
        val request = when (phase) {
            Phase.Picking -> {
                if (id.isNullOrBlank()) return
                destination = id
                JSONObject().put("action", "append").put("id", id)
            }
            Phase.Draft -> {
                if (id != null || !draft.canSave) return
                val settings = JSONObject().put("title", draft.title).put("description", draft.description)
                    .put("visibility", draft.visibility)
                JSONObject().put("action", "createWithTracks").put("settings", settings)
            }
            Phase.Review -> {
                if (id != null) return
                tokenRequest("confirm")
            }
            else -> return
        }
        val confirming = phase == Phase.Review
        if (!confirming) {
            if (album != null) request.put("album", album) else request.put("tracks", JSONArray(tracks))
        }
        phase = Phase.Saving
        val reply = send(listener, request)
        val saved = reply?.opt("id") as? String
        phase = when (reply?.optString("status")) {
            "listener" -> Phase.Closed
            "duplicates" -> {
                repeats = reply.optInt("repeats")
                token = reply.opt("token") as? String ?: ""
                if (!confirming && repeats > 0 && token.isNotBlank()) Phase.Review else Phase.Failed
            }
            "ok" -> if (!saved.isNullOrBlank() && (destination == null || destination == saved)) Phase.Added else Phase.Failed
            "created" -> Phase.Partial
            "changed" -> Phase.Changed
            else -> Phase.Failed
        }
        if (phase != Phase.Review && phase != Phase.Closed) refresh()
    }
}
