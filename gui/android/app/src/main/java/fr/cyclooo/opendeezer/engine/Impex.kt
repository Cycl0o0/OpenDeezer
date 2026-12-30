package fr.cyclooo.opendeezer.engine

import org.json.JSONObject

/** One track a preview can show. The id is empty when the row did not match. */
data class ImpexLine(
    val id: String,
    val title: String,
    val artist: String,
    val album: String,
)

/** One playlist inside a library backup. */
data class ImpexList(
    val name: String,
    val tracks: List<ImpexLine>,
)

/**
 * Polled preview. [error] is a stable code, or empty. It is never a gateway
 * message. [phase] is resolve, ready, error, or done.
 */
data class ImpexStatus(
    val gen: Long,
    val kind: String,
    val phase: String,
    val name: String,
    val done: Int,
    val total: Int,
    val matched: Int,
    val unmatched: Int,
    val rows: List<ImpexLine>,
    val misses: List<ImpexLine>,
    val playlists: List<ImpexList>,
    val error: String,
)

/** A file export. [error] is a code when [ok] is false. */
data class ImpexFile(val ok: Boolean, val count: Int, val error: String)

/** A preview that just started, or a code when [gen] is 0. */
data class ImpexStart(val gen: Long, val error: String)

/** A status poll or a commit. [Failed] did not change the preview. */
sealed interface ImpexReply {
    data class Failed(val code: String) : ImpexReply
    data class State(val status: ImpexStatus) : ImpexReply
}

internal object ImpexJson {
    fun file(raw: String?): ImpexFile {
        val o = obj(raw) ?: return ImpexFile(false, 0, "failed")
        if (o.optBoolean("ok")) return ImpexFile(true, o.optInt("count"), "")
        return ImpexFile(false, 0, code(o))
    }

    fun start(raw: String?): ImpexStart {
        val o = obj(raw) ?: return ImpexStart(0, "failed")
        val gen = if (o.has("gen")) o.optLong("gen") else 0L
        if (gen > 0) return ImpexStart(gen, "")
        return ImpexStart(0, code(o))
    }

    fun reply(raw: String?): ImpexReply {
        val o = obj(raw) ?: return ImpexReply.Failed("failed")
        if (!o.has("phase")) return ImpexReply.Failed(code(o))
        return ImpexReply.State(
            ImpexStatus(
                gen = o.optLong("gen"),
                kind = o.optString("kind"),
                phase = o.optString("phase"),
                name = o.optString("name"),
                done = o.optInt("done"),
                total = o.optInt("total"),
                matched = o.optInt("matched"),
                unmatched = o.optInt("unmatched"),
                rows = o.lines("rows"),
                misses = o.lines("misses"),
                playlists = o.lists(),
                error = o.optString("error"),
            ),
        )
    }

    private fun code(o: JSONObject): String = o.optString("error").ifBlank { "failed" }

    private fun obj(raw: String?): JSONObject? = try {
        if (raw.isNullOrBlank()) null else JSONObject(raw)
    } catch (_: Throwable) {
        null
    }

    private fun JSONObject.lines(key: String): List<ImpexLine> {
        val arr = optJSONArray(key) ?: return emptyList()
        return (0 until arr.length()).mapNotNull { i -> arr.optJSONObject(i)?.line() }
    }

    private fun JSONObject.lists(): List<ImpexList> {
        val arr = optJSONArray("playlists") ?: return emptyList()
        return (0 until arr.length()).mapNotNull { i ->
            arr.optJSONObject(i)?.let { list ->
                ImpexList(list.optString("name"), list.lines("tracks"))
            }
        }
    }

    private fun JSONObject.line() = ImpexLine(
        id = optString("id"),
        title = optString("title"),
        artist = optString("artist"),
        album = optString("album"),
    )
}
