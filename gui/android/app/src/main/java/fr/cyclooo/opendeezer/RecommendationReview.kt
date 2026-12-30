package fr.cyclooo.opendeezer

import androidx.compose.runtime.*
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject

internal enum class ReviewTab(val wire: String, val label: Int) {
    Included("includedArtists", R.string.tune_included),
    Artists("excludedArtists", R.string.tune_artists),
    Tracks("excludedTracks", R.string.tune_tracks),
}

internal class ReviewRow(val id: String, val name: String, val detail: String, val action: String?)

// A handle names just this page. Position, not ID, identifies a displayed occurrence.
internal class ReviewPage(val handle: String, val rows: List<ReviewRow>, val more: Boolean, val estimate: Int?) {
    companion object {
        fun decode(reply: JSONObject): ReviewPage? {
            val handle = (reply.opt("handle") as? String)?.takeIf { it.isNotBlank() } ?: return null
            val items = reply.optJSONArray("items") ?: return null
            val rows = List(items.length()) { index ->
                val row = items.optJSONObject(index) ?: return null
                val id = (row.opt("id") as? String)?.takeIf { it.isNotBlank() } ?: return null
                val name = (row.opt("name") as? String)?.takeIf { it.isNotBlank() } ?: return null
                val detail = listOf("artist", "album", "favoritedAt", "bannedAt")
                    .mapNotNull { row.opt(it) as? String }.filter(String::isNotBlank).joinToString(" · ")
                // Only the engine knows whether a hidden duplicate conflicts.
                val action = (row.opt("action") as? String)?.takeIf { it == "ban" || it == "allow" }
                ReviewRow(id, name, detail, action)
            }
            return ReviewPage(handle, rows, reply.optBoolean("more"), reply.opt("estimatedCount") as? Int)
        }
    }
}

internal class RecommendationReview(
    private val scope: CoroutineScope,
    private val current: () -> Boolean,
    private val call: suspend (JSONObject, () -> Boolean) -> JSONObject?,
) {
    var tab by mutableStateOf(ReviewTab.Included)
        private set
    var page by mutableStateOf<ReviewPage?>(null)
        private set
    var selection by mutableStateOf<Int?>(null)
        private set
    var notice by mutableStateOf<Int?>(null)
        private set
    var loading by mutableStateOf(false)
        private set
    var closed by mutableStateOf(false)
        private set

    private fun command(action: String, source: ReviewPage? = null) =
        JSONObject().put("action", action).put("tab", tab.wire).put("handle", source?.handle)

    fun open(target: ReviewTab) {
        if (closed || loading || selection != null || !current()) return
        release()
        tab = target
        submit(command("open"))
    }

    fun next(source: ReviewPage) {
        if (page === source && source.more && selection == null) submit(command("next", source))
    }

    fun review(source: ReviewPage, index: Int) {
        if (page !== source || selection != null || !current() || source.rows.getOrNull(index)?.action == null) return
        selection = index
    }

    fun cancel() { selection = null }

    fun confirm(source: ReviewPage, index: Int) {
        if (page !== source || selection != index) return
        val row = source.rows[index]
        val action = row.action ?: return
        submit(command(action, source).put("id", row.id).put("confirmed", true))
    }

    fun close() {
        closed = true
        selection = null
        release()
    }

    private fun release() {
        val old = page ?: return
        page = null
        val request = command("close", old)
        scope.launch(start = CoroutineStart.UNDISPATCHED) {
            withContext(NonCancellable) { call(request) { true } }
        }
    }

    private fun submit(request: JSONObject) {
        if (closed || loading || !current()) return
        // Consume before dispatch. Two presses cannot send the same approval.
        page = null
        selection = null
        notice = null
        loading = true
        scope.launch(start = CoroutineStart.UNDISPATCHED) {
            // Recover a late handle even after navigation cancelled the UI scope.
            withContext(NonCancellable) {
                val writing = request.optBoolean("confirmed")
                val reply = call(request) { !closed && current() }
                loading = false
                val status = reply?.optString("status")
                if (closed || !current() || status == "listener") {
                    close()
                    if (reply?.opt("handle") is String) {
                        call(command("close").put("handle", reply.getString("handle"))) { true }
                    }
                    return@withContext
                }
                if (writing) {
                    if (status == "ok") {
                        open(tab)
                        notice = R.string.tune_saved
                    } else {
                        notice = R.string.tune_unconfirmed
                    }
                    return@withContext
                }
                page = reply?.takeIf { status == "ok" }?.let(ReviewPage::decode)
                if (page == null) notice = R.string.tune_failed
            }
        }
    }
}
