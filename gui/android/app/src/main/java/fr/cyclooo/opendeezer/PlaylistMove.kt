package fr.cyclooo.opendeezer

import androidx.compose.runtime.staticCompositionLocalOf
import fr.cyclooo.opendeezer.engine.Track
import org.json.JSONArray
import org.json.JSONObject

internal class PlaylistListener(val key: String, val current: () -> Boolean)
internal val LocalPlaylistListener = staticCompositionLocalOf<PlaylistListener?> { null }

// The rows describe the whole playlist, never a sorted view or the play queue.
internal class PlaylistMove(
    val rows: List<Track>,
    val from: Int,
) {
    private var available = true

    fun preview(to: Int): List<Track> = rows.toMutableList().apply {
        val song = removeAt(from)
        add(to, song)
    }

    @Synchronized fun close() { available = false }

    @Synchronized private fun claim(current: () -> Boolean): Boolean {
        if (!available || !current()) return false
        available = false
        return true
    }

    data class Result(val rows: List<Track>?, val status: String)

    // The transport asks for approval on its worker immediately before calling Go.
    // Always read again, even if the answer was lost. Never repeat the move.
    suspend fun save(
        playlist: String,
        to: Int,
        current: () -> Boolean,
        send: suspend (JSONObject, () -> Boolean) -> JSONObject?,
        reload: suspend () -> List<Track>?,
    ): Result? {
        if (from !in rows.indices || to !in rows.indices || from == to) return null
        if (!eligible(rows) || repeated(rows) || !current()) return null
        val ids = rows.map { it.id }
        val command = JSONObject().put("action", "move").put("id", playlist)
            .put("tracks", JSONArray(ids)).put("from", from).put("to", to)
        var submitted = false
        val reply = send(command) { claim(current).also { submitted = it } }
        if (!submitted || !current() || reply?.optString("status") == "listener") return null
        val fresh = reload()
        if (!current()) return null
        val status = reply?.optString("status").orEmpty()
        if (status != "ok") return Result(fresh, status)
        val expected = preview(to).map { it.id }
        val order = reply?.optJSONArray("order")
        // A matching list can also belong to a different playlist. Keep the
        // reply bound to the approved edit and verify the media kind on reload.
        val verified = reply?.opt("id") == playlist && !reply.has("error") &&
            order != null && order.length() == expected.size &&
            expected.indices.all { order.opt(it) == expected[it] } &&
            fresh != null && eligible(fresh)
        return Result(fresh, if (!verified) "unconfirmed" else if (fresh?.map { it.id } == expected) "ok" else "differs")
    }

    companion object {
        fun eligible(rows: List<Track>): Boolean = rows.size > 1 && rows.all {
            !it.isEpisode && it.id.toULongOrNull()?.let { n -> n > 0uL && n.toString() == it.id } == true
        }
        fun repeated(rows: List<Track>) = rows.distinctBy { it.id }.size != rows.size

        // How many places one key press goes: more when the key is held, with the length.
        fun step(repeats: Int, last: Int): Int = when {
            repeats < 10 -> 1
            repeats < 40 -> 5
            else -> maxOf(5, last / 100)
        }
    }
}
