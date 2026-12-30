package fr.cyclooo.opendeezer.engine

import kotlin.coroutines.coroutineContext
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import org.json.JSONObject

internal data class ShelfSource(val kind: String, val id: String, val title: String, val cover: String = "") {
    val key get() = "$kind:$id"

    fun command(action: String): JSONObject = JSONObject().put("action", action)
        .put("kind", kind).put("id", id).put("title", title).put("cover", cover)
}

internal data class ShelfSong(val track: Track, val bytes: Long)

internal data class ShelfList(val source: ShelfSource, val rows: List<ShelfSong>) {
    // Repeated songs keep their original positions. Only count the body once.
    val offsets = IntArray(rows.size) { -1 }
    val queue = buildList {
        rows.forEachIndexed { index, song ->
            if (song.bytes > 0) {
                offsets[index] = size
                add(song.track)
            }
        }
    }
    // A playable offset is not a track ID or an original row. Missing songs
    // can finish downloading before the user presses Play on a later repeat.
    fun resolve(displayed: ShelfList, position: Int): Int? {
        if (source.key != displayed.source.key || rows.size != displayed.rows.size ||
            position !in displayed.offsets.indices || displayed.offsets[position] < 0
        ) return null
        if (rows.indices.any { rows[it].track.id != displayed.rows[it].track.id }) return null
        return offsets[position].takeIf { it >= 0 }
    }

    val size = rows.distinctBy { it.track.id }.sumOf { it.bytes }
}

internal data class ShelfJob(val status: String, val token: String, val json: JSONObject) {
    val active get() = status == "estimate" || status == "download"
    val quote = json.optJSONObject("estimate")
    val progress = json.optJSONObject("progress")
    val oversized = status == "ready" && quote != null && quote.getLong("required") > quote.getLong("available")
    val pending get() = active || status == "ready" && !oversized
    val skipped = quote?.optJSONArray("skipped")?.let { ids ->
        List(ids.length()) { ids.getString(it) }
    }.orEmpty()

    fun command(action: String): JSONObject = JSONObject().put("action", action).put("job", token)
}

internal data class ShelfState(val job: ShelfJob? = null, val lists: List<ShelfList> = emptyList())

private fun decodeShelf(listener: String, snapshot: JSONObject): List<ShelfList> {
    val lists = snapshot.getJSONArray("collections")
    return List(lists.length()) { index ->
        val item = lists.getJSONObject(index)
        require(item.getString("listener") == listener)
        val source = ShelfSource(item.getString("kind"), item.getString("id"), item.getString("title"), item.optString("cover"))
        val tracks = item.getJSONArray("tracks")
        val rows = List(tracks.length()) { i ->
            val t = tracks.getJSONObject(i)
            val id = t.getString("id")
            require(id.isNotBlank())
            val track = Track(
                id, t.optString("title").ifBlank { id }, t.optLong("durationMs"),
                emptyList(), t.optString("artist"), "", "", false,
            )
            ShelfSong(track, t.optLong("bytes"))
        }
        ShelfList(source, rows)
    }
}

// One command or attachment per screen. Leaving cancels only observation.
// The job remains owned by the engine and can be found on the next visit.
internal class ShelfReader(
    private val listener: String,
    private val call: suspend (String, JSONObject) -> JSONObject?,
) {
    suspend fun snapshot(): List<ShelfList> {
        val result = call(listener, JSONObject().put("action", "list")) ?: error("listener")
        coroutineContext.ensureActive()
        require(result.getString("status") == "ok")
        return withContext(Dispatchers.Default) { decodeShelf(listener, result) }
    }

    suspend fun read(first: JSONObject, previous: List<ShelfList>, publish: (ShelfState) -> Unit) {
        var request = first
        var lists = previous
        var conflict = false
        try {
            while (true) {
                coroutineContext.ensureActive()
                val json = call(listener, request) ?: error("listener")
                coroutineContext.ensureActive()
                val status = json.getString("status")
                if (status == "busy" && request.getString("action") in setOf("prepare", "forget")) {
                    conflict = true
                    request = JSONObject().put("action", "status")
                    continue
                }
                val source = json.optJSONObject("source")
                // A failed prepare may encounter someone else's open quote.
                // Reattach it only through an explicit visit to the shelf.
                val other = conflict && first.getString("action") == "prepare" &&
                    (source == null || source.optString("kind") != first.optString("kind") ||
                        source.optString("kind") != "liked" && source.optString("id") != first.optString("id"))
                conflict = false
                val job = if (other) ShelfJob("busy", "", JSONObject())
                    else ShelfJob(status, json.optString("job"), json)
                if (status == "listener" || status == "disabled") {
                    publish(ShelfState(job))
                    return
                }
                if (job.pending || job.oversized) require(job.token.isNotBlank())
                if (job.oversized) {
                    // A rejected quote still owns the single transfer slot.
                    call(listener, job.command("cancel"))
                }
                // A download can commit between two reads. Observe completion
                // before reading the last list, including a partial cancellation.
                if (!request.has("job") || !job.active) {
                    lists = snapshot()
                }
                coroutineContext.ensureActive()
                publish(ShelfState(job, lists))
                if (!job.active) return
                request = job.command("status")
                delay(550)
            }
        } catch (_: Exception) {
            coroutineContext.ensureActive()
            publish(ShelfState(ShelfJob("failed", "", JSONObject())))
        }
    }
}