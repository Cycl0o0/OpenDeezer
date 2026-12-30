package fr.cyclooo.opendeezer

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.PodcastShelf
import fr.cyclooo.opendeezer.player.PlayerState
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import org.json.JSONObject

internal fun PlayerState.activeEpisode(): String? =
    current?.takeIf { it.isEpisode && state != Engine.STOPPED && state != Engine.ERROR }?.id

internal val LocalPodcasts = staticCompositionLocalOf<(CoroutineScope) -> PodcastLibraryState> { error("Missing podcast listener") }

@Composable
internal fun rememberPodcasts(feed: Boolean): PodcastLibraryState {
    val create = LocalPodcasts.current
    val screen = rememberCoroutineScope()
    val state = remember(create) { create(screen) }
    LaunchedEffect(state, feed) { state.load(feed) }
    return state
}

// A clean ending can mark an episode played without a tap on the list.
// Include item replacement because the next episode may start immediately.
@Composable
internal fun RefreshEpisodeProgress(library: PodcastLibraryState, activeId: String?, latest: Boolean) {
    var previous by remember(library) { mutableStateOf(activeId) }
    LaunchedEffect(library, activeId) {
        if (previous != null && previous != activeId) library.load(latest)
        previous = activeId
    }
}

// Each destination owns its reads and edits. Edits carry the actual displayed
// shelf, so a delayed callback cannot invert a newer played or followed flag.
internal class PodcastLibraryState(
    private val scope: CoroutineScope,
    private val listener: String,
    private val current: () -> Boolean,
) {
    var shelf by mutableStateOf<PodcastShelf?>(null)
        private set
    var loading by mutableStateOf(true)
        private set
    var saving by mutableStateOf(false)
        private set
    var failed by mutableStateOf(false)
        private set
    private var revision = 0
    private var refreshAfterSave: Boolean? = null

    fun active() = scope.isActive && current()

    fun load(latest: Boolean) {
        if (!active()) return
        if (saving) {
            refreshAfterSave = latest
            return
        }
        val stamp = ++revision
        loading = true
        failed = false
        scope.launch {
            val request = JSONObject().put("action", if (latest) "feed" else "library")
            val result = Engine.podcastShelf(listener, request) { active() }
            if (stamp != revision || !active()) return@launch
            shelf = result
            failed = result == null
            loading = false
        }
    }

    fun edit(source: PodcastShelf, request: JSONObject) {
        if (!active() || saving || loading || source !== shelf) return
        saving = true
        scope.launch {
            val result = Engine.podcastShelf(listener, request) { active() }
            if (!active()) return@launch
            saving = false
            // The local mutation returns a library without a feed. Reuse this
            // page for a marker change instead of refetching every followed show.
            shelf = if (result != null && request.optString("action") in setOf("played", "unplayed")) {
                result.withProgressOn(source)
            } else result
            failed = result == null
            val pending = refreshAfterSave
            refreshAfterSave = null
            if (pending != null && result != null) load(pending)
        }
    }
}
