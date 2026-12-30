package fr.cyclooo.opendeezer

import android.widget.Toast
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.LibrarySnapshot
import fr.cyclooo.opendeezer.engine.Playlist
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch

// The navigation stack, its queued actions and the snapshot all expire together.
// A disposed composition cannot publish a slow answer into the next profile.
@Composable
fun ListenerLibrary(vm: AppViewModel, content: @Composable () -> Unit) {
    key(vm.profileGeneration) {
        val scope = rememberCoroutineScope()
        val context = LocalContext.current
        val state = remember(vm.account?.userId) {
            LibraryState(Engine.libraryListener(), vm.account?.userId.orEmpty(), scope) { message ->
                Toast.makeText(context, message, Toast.LENGTH_SHORT).show()
            }
        }
        val epoch = vm.listenerEpoch
        val ready = vm.stage == AuthStage.READY && !vm.busy
        val listener = remember(state, epoch, ready) {
            if (ready) PlaylistListener(state.listener) {
                vm.listenerEpoch == epoch && vm.stage == AuthStage.READY && !vm.busy
            } else null
        }
        val podcasts = remember(state, epoch, ready) {
            { screen: CoroutineScope ->
                PodcastLibraryState(screen, state.listener) {
                    ready && vm.listenerEpoch == epoch && vm.stage == AuthStage.READY && !vm.busy
                }
            }
        }
        CompositionLocalProvider(
            LocalLibrary provides state, LocalPodcasts provides podcasts, LocalPlaylistListener provides listener,
        ) {
            content()
            state.recommendationTV?.let { tv ->
                RecommendationDialog(vm, state.listener, tv) { state.recommendationTV = null }
            }
            // Keep the dialog outside both the foldable panes and the TV detail overlay.
            state.addition?.let { picker -> PlaylistAdditionDialog(picker) { state.closeAddition(picker) } }
            state.form?.let { editor -> PlaylistFormDialog(editor) { state.closeForm(editor) } }
        }
    }
}

val LocalLibrary = staticCompositionLocalOf<LibraryState> { error("Missing library listener") }

class LibraryState(
    val listener: String,
    private val userId: String,
    private val scope: CoroutineScope,
    private val onFailure: (message: Int) -> Unit,
) {
    internal var recommendationTV by mutableStateOf<Boolean?>(null)
    var rows by mutableStateOf<LibrarySnapshot?>(null)
        private set
    var loading by mutableStateOf(false)
        private set
    private var requested = false
    private var refreshPending = false

    fun owns(playlist: Playlist): Boolean =
        userId.isNotBlank() && userId != "0" && playlist.ownerId == userId &&
            playlist.id.isNotEmpty() && playlist.id.first() != '0' && playlist.id.all { it in '0'..'9' }

    var form by mutableStateOf<PlaylistForm?>(null)
        private set

    var addition by mutableStateOf<PlaylistAddition?>(null)
        private set

    fun startAddition(picker: PlaylistAddition) {
        if (addition != null || form != null || listener.isBlank() || listener != picker.listener) return
        addition = picker
        load()
    }

    fun closeAddition(picker: PlaylistAddition) {
        if (addition !== picker || picker.phase == PlaylistAddition.Phase.Saving) return
        val cancel = picker.close()
        addition = null
        if (cancel != null) scope.launch { Engine.playlistForm(listener, cancel) }
    }

    fun openForm(playlist: Playlist? = null) {
        if (form != null || addition != null || listener.isBlank()) return
        if (playlist != null && (!owns(playlist) || rows?.playlists?.any { it.id == playlist.id && owns(it) } != true)) return
        form = PlaylistForm(listener, playlist)
    }

    fun closeForm(editor: PlaylistForm) {
        if (form === editor && editor.phase != PlaylistForm.Phase.Saving) form = null
    }

    // A read already in flight may predate the save. Schedule a fresh read
    // even when Home or a follow action is loading the same shelves.
    fun playlistChanged() {
        if (loading) refreshPending = true else load(retry = true)
    }

    val unavailable get() = !loading && requested && rows?.incomplete != false

    fun load(retry: Boolean = false) {
        if (loading || (requested && !retry)) return
        loading = true
        requested = true
        scope.launch { refresh() }
    }

    private suspend fun refresh() {
        do {
            refreshPending = false
            rows = Engine.library(listener)
        } while (refreshPending && listener == Engine.libraryListener())
        loading = false
    }

    fun saved(kind: String, id: String): Boolean? =
        rows?.saved(kind, id, userId)

    fun toggle(kind: String, id: String, saved: Boolean) {
        if (loading || this.saved(kind, id) != saved) return
        change(R.string.library_change_failed) { Engine.setLibraryFavorite(listener, kind, id, !saved) }
    }

    fun delete(playlist: Playlist) {
        if (loading || !owns(playlist)) return
        change(R.string.playlist_delete_failed) { Engine.deletePlaylist(listener, playlist.id) }
    }

    private fun change(failure: Int, write: suspend () -> Boolean) {
        loading = true
        scope.launch {
            val confirmed = write()
            if (listener != Engine.libraryListener()) {
                rows = null
                loading = false
                return@launch
            }
            if (!confirmed) onFailure(failure)
            // An unconfirmed write is ambiguous. Read back once, never replay.
            refresh()
        }
    }
}

@Composable
fun rememberLibrary(): LibraryState {
    val library = LocalLibrary.current
    LaunchedEffect(library) { library.load() }
    return library
}

@Composable
fun LibraryAction(kind: String, id: String, modifier: Modifier = Modifier) {
    val library = LocalLibrary.current
    val saved = library.saved(kind, id) ?: return
    val label = libraryLabel(kind, saved)
    TextButton(
        onClick = { library.toggle(kind, id, saved) },
        modifier = modifier,
        enabled = !library.loading,
    ) { Text(stringResource(label)) }
}

fun libraryLabel(kind: String, saved: Boolean): Int =
    when {
        saved && kind == "album" -> R.string.action_remove
        saved -> R.string.library_unfollow
        kind == "album" -> R.string.library_save
        else -> R.string.library_follow
    }
