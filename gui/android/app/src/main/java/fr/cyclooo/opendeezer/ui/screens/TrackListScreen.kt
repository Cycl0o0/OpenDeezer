package fr.cyclooo.opendeezer.ui.screens

import fr.cyclooo.opendeezer.PlaylistAddition
import fr.cyclooo.opendeezer.LocalPlaylistListener
import fr.cyclooo.opendeezer.playlistMoveAction
import fr.cyclooo.opendeezer.LocalShelf
import fr.cyclooo.opendeezer.engine.ShelfSource
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material.icons.automirrored.filled.PlaylistAdd
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.DownloadForOffline
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExtendedFloatingActionButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.referentialEqualityPolicy
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import fr.cyclooo.opendeezer.LibraryAction
import fr.cyclooo.opendeezer.LocalLibrary
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.ui.DeezerLinkMenuItems
import fr.cyclooo.opendeezer.engine.Track
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.ui.components.CenteredMessage
import fr.cyclooo.opendeezer.ui.components.LoadError
import fr.cyclooo.opendeezer.ui.components.TrackRow
import kotlinx.coroutines.launch

/**
 * A scrollable track list. The menu of an album, a playlist or the [liked] songs keeps
 * the whole list for offline play and, with [onBulkDownload] and [bulkDownloadLabel],
 * downloads its files. Both need premium, like the download of one track.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun TrackListScreen(
    title: String,
    player: PlayerController,
    onBack: () -> Unit,
    onBulkDownload: (() -> Unit)? = null,
    bulkDownloadLabel: String? = null,
    playlistId: String? = null,
    albumId: String? = null,
    liked: Boolean = false,
    shareKind: String = "",
    shareId: String = "",
    header: @Composable ((List<Track>) -> Unit)? = null,
    footer: @Composable (() -> Unit)? = null,
    load: suspend () -> List<Track>?,
) {
    val library = LocalLibrary.current
    val shelf = LocalShelf.current
    val kept = when {
        albumId != null -> ShelfSource("album", albumId, title)
        playlistId != null -> ShelfSource("playlist", playlistId, title)
        liked -> ShelfSource("liked", "", title)
        else -> null
    }
    LaunchedEffect(playlistId, albumId) {
        if (playlistId != null || albumId != null) library.load()
    }
    val source = albumId ?: playlistId ?: title // the title of an album can come later
    val owner = if (playlistId != null) LocalPlaylistListener.current else null
    var tracks by remember(source, owner) { mutableStateOf<List<Track>?>(null, referentialEqualityPolicy()) }
    var failed by remember(source, owner) { mutableStateOf(false) }
    var loading by remember(source, owner) { mutableStateOf(true) }
    var attempt by remember(source, owner) { mutableIntStateOf(0) }
    LaunchedEffect(source, owner, attempt) {
        loading = true
        val loaded = load()
        if (loaded == null) {
            failed = true
        } else {
            failed = false
            tracks = loaded
        }
        loading = false
    }

    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(title) },
                navigationIcon = {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = stringResource(R.string.action_back))
                    }
                },
                actions = {
                    if (playlistId != null) LibraryAction("playlist", playlistId)
                    if (albumId != null) {
                        LibraryAction("album", albumId)
                        IconButton(onClick = { library.startAddition(PlaylistAddition.album(library.listener, albumId)) }) {
                            Icon(Icons.AutoMirrored.Filled.PlaylistAdd, contentDescription = stringResource(R.string.playlist_add))
                        }
                    }
                    val save = if (kept != null && shelf != null) ({ shelf.show(kept) }) else null
                    if (save != null || onBulkDownload != null && bulkDownloadLabel != null) {
                        ListMenu(
                            label = bulkDownloadLabel,
                            premium = player.premium,
                            onDownload = onBulkDownload,
                            onSave = save,
                            shareKind = shareKind,
                            shareId = shareId,
                        )
                    }
                },
            )
        },
        floatingActionButton = {
            val list = tracks
            if (!list.isNullOrEmpty()) {
                ExtendedFloatingActionButton(
                    onClick = { player.playQueue(list, 0) },
                    icon = { Icon(Icons.Filled.PlayArrow, contentDescription = null) },
                    text = { Text(stringResource(R.string.action_play_all)) },
                )
            }
        },
    ) { padding ->
        TrackList(
            tracks,
            player,
            Modifier.fillMaxSize().padding(padding),
            playlistId = playlistId,
            onTrackRemoved = { id -> tracks = tracks?.filterNot { it.id == id } },
            currentRows = { tracks === it && !loading && !failed },
            replaceRows = { fresh, verified -> tracks = fresh; failed = !verified },
            loading = loading,
            failed = failed,
            onRetry = { attempt++ },
            header = header,
            footer = footer,
        )
    }
}

/** Track list body (spinner / empty message / rows), reusable in fold-aware layouts. */
@Composable
fun TrackList(
    tracks: List<Track>?,
    player: PlayerController,
    modifier: Modifier = Modifier,
    playlistId: String? = null,
    onTrackRemoved: ((String) -> Unit)? = null,
    currentRows: ((List<Track>) -> Boolean)? = null,
    replaceRows: ((List<Track>?, Boolean) -> Unit)? = null,
    loading: Boolean = tracks == null,
    failed: Boolean = false,
    onRetry: (() -> Unit)? = null,
    header: @Composable ((List<Track>) -> Unit)? = null,
    footer: @Composable (() -> Unit)? = null,
) {
    val library = LocalLibrary.current
    LaunchedEffect(playlistId) { if (playlistId != null) library.load() }
    val editableId = playlistId?.takeIf { !failed && !loading && !library.loading && library.rows?.editable(it) == true }
    val scope = rememberCoroutineScope()
    Box(modifier) {
        val list = tracks
        when {
            loading && list == null -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                CircularProgressIndicator()
            }
            failed && list.isNullOrEmpty() && onRetry != null -> LoadError(onRetry)
            list.isNullOrEmpty() -> CenteredMessage(stringResource(R.string.tracklist_empty))
            else -> {
                Column(Modifier.fillMaxSize()) {
                    val move = if (!loading && !failed && currentRows != null && replaceRows != null) {
                        playlistMoveAction(editableId, list, { currentRows(list) }, replaceRows)
                    } else null
                    LazyColumn(Modifier.fillMaxSize()) {
                        if (failed && onRetry != null) {
                            item {
                                LoadError(onRetry, Modifier.fillMaxWidth().height(120.dp))
                            }
                        }
                        if (header != null) item { header(list) }
                        itemsIndexed(list, key = { i, t -> "$i-${t.id}" }) { index, track ->
                            TrackRow(
                                track = track,
                                player = player,
                                onClick = { player.playQueue(list, index) },
                                onStartRadio = if (track.isEpisode) null else { { player.startTrackRadio(track) } },
                                onMoveSong = move?.let { open -> { open(index) } },
                                onRemoveFromPlaylist = if (editableId != null && onTrackRemoved != null) {
                                    {
                                        scope.launch {
                                            if (currentRows?.invoke(list) == false) return@launch
                                            val removed = Engine.removeLibraryTrack(library.listener, editableId, track.id)
                                            if (removed && currentRows?.invoke(list) != false) {
                                                onTrackRemoved(track.id)
                                                library.playlistChanged()
                                            }
                                        }
                                    }
                                } else {
                                    null
                                },
                            )
                        }
                        if (footer != null) item { footer() }
                        item { Spacer(Modifier.height(88.dp)) }
                    }
                }
            }
        }
    }
}

/** The menu of a whole list: keep it for offline play, download its files (both need premium), and its link. */
@Composable
private fun ListMenu(
    label: String?,
    premium: Boolean,
    onDownload: (() -> Unit)?,
    onSave: (() -> Unit)?,
    shareKind: String,
    shareId: String,
) {
    var menuOpen by remember { mutableStateOf(false) }
    IconButton(onClick = { menuOpen = true }) {
        Icon(Icons.Filled.MoreVert, contentDescription = stringResource(R.string.cd_more))
    }
    DropdownMenu(expanded = menuOpen, onDismissRequest = { menuOpen = false }) {
        if (onSave != null) {
            PremiumMenuItem(stringResource(R.string.shelf_prepare), Icons.Filled.DownloadForOffline, premium) {
                menuOpen = false
                onSave()
            }
        }
        if (label != null && onDownload != null) {
            PremiumMenuItem(label, Icons.Filled.Download, premium) {
                menuOpen = false
                onDownload()
            }
        }
        DeezerLinkMenuItems(shareKind, shareId) { menuOpen = false }
    }
}

@Composable
private fun PremiumMenuItem(label: String, icon: ImageVector, premium: Boolean, onClick: () -> Unit) {
    DropdownMenuItem(
        text = {
            if (premium) {
                Text(label)
            } else {
                Column {
                    Text(label)
                    Text(
                        stringResource(R.string.download_requires_premium),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        },
        leadingIcon = { Icon(icon, contentDescription = null) },
        enabled = premium,
        onClick = onClick,
    )
}
