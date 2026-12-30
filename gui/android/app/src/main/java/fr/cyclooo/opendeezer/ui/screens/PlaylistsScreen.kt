package fr.cyclooo.opendeezer.ui.screens

import android.graphics.Rect
import fr.cyclooo.opendeezer.LocalShelf
import fr.cyclooo.opendeezer.engine.ShelfSource
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import fr.cyclooo.opendeezer.LibraryAction
import fr.cyclooo.opendeezer.LocalPlaylistListener
import fr.cyclooo.opendeezer.LocalLibrary
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Album
import fr.cyclooo.opendeezer.engine.ArtistInfo
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Playlist
import fr.cyclooo.opendeezer.engine.Track
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.rememberLibrary
import fr.cyclooo.opendeezer.ui.DeezerLinkMenuButton
import fr.cyclooo.opendeezer.ui.HingeSplit
import fr.cyclooo.opendeezer.ui.components.Artwork
import fr.cyclooo.opendeezer.ui.components.SectionHeader

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun PlaylistsScreen(
    onBack: () -> Unit,
    onOpen: (Playlist) -> Unit,
    onAlbum: (Album) -> Unit,
    onArtist: (ArtistInfo) -> Unit,
    onLiked: () -> Unit,
) {
    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(stringResource(R.string.nav_library)) },
                navigationIcon = {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = stringResource(R.string.action_back))
                    }
                },
            )
        },
    ) { padding ->
        LibraryLists(
            modifier = Modifier.fillMaxSize().padding(padding),
            selected = null, split = false,
            onSelect = { if (it == null) onLiked() else onOpen(it) },
            onAlbum = onAlbum, onArtist = onArtist,
        )
    }
}

@Composable
private fun LibraryLists(
    modifier: Modifier,
    selected: Playlist?,
    split: Boolean,
    onSelect: (Playlist?) -> Unit,
    onAlbum: (Album) -> Unit,
    onArtist: (ArtistInfo) -> Unit,
) {
    val library = rememberLibrary()
    val rows = library.rows
    var deleting by remember { mutableStateOf<Playlist?>(null) }
    deleting?.let { playlist ->
        AlertDialog(
            onDismissRequest = { deleting = null },
            title = { Text(stringResource(R.string.playlist_delete_confirm)) },
            text = { Text(playlist.name) },
            confirmButton = {
                TextButton(
                    onClick = {
                        library.delete(playlist)
                        deleting = null
                    },
                    enabled = !library.loading,
                ) { Text(stringResource(R.string.action_delete), color = MaterialTheme.colorScheme.error) }
            },
            dismissButton = {
                TextButton(onClick = { deleting = null }) { Text(stringResource(R.string.action_cancel)) }
            },
        )
    }
    LazyColumn(modifier) {
        item(key = "create") {
            TextButton(
                onClick = { library.openForm() },
                enabled = library.listener.isNotBlank(),
                modifier = Modifier.padding(horizontal = 12.dp),
            ) { Text(stringResource(R.string.playlist_new)) }
        }
        item(key = "liked") {
            LibraryRow(stringResource(R.string.home_liked), "", null, split && selected == null, { onSelect(null) })
        }
        if (library.loading) {
            item {
                Box(Modifier.fillMaxWidth().padding(16.dp), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator()
                }
            }
        } else if (library.unavailable) {
            item {
                Column(Modifier.padding(horizontal = 16.dp)) {
                    Text(stringResource(R.string.tv_load_error))
                    TextButton(onClick = { library.load(retry = true) }) { Text(stringResource(R.string.action_retry)) }
                }
            }
        }
        rows?.albums?.let { albums ->
            item { SectionHeader(stringResource(R.string.section_albums)) }
            if (albums.isEmpty()) item { EmptyShelf() }
            items(albums, key = { "album-${it.id}" }) { a ->
                LibraryRow(a.name, a.artistLine, a.artworkUrl, false, { onAlbum(a) }) {
                    LibraryAction("album", a.id)
                    DeezerLinkMenuButton("album", a.id)
                }
            }
        }
        rows?.artists?.let { artists ->
            item { SectionHeader(stringResource(R.string.section_artists)) }
            if (artists.isEmpty()) item { EmptyShelf() }
            items(artists, key = { "artist-${it.id}" }) { a ->
                LibraryRow(a.name, "", a.artworkUrl, false, { onArtist(a) }) {
                    LibraryAction("artist", a.id)
                    DeezerLinkMenuButton("artist", a.id)
                }
            }
        }
        rows?.playlists?.let { playlists ->
            item { SectionHeader(stringResource(R.string.section_playlists)) }
            if (playlists.isEmpty()) item { EmptyShelf() }
            items(playlists, key = { "playlist-${it.id}" }) { p ->
                LibraryRow(
                    p.name, if (p.trackCount > 0) pluralStringResource(R.plurals.n_tracks, p.trackCount, p.trackCount) else p.owner,
                    p.artworkUrl, selected?.id == p.id, { onSelect(p) },
                ) {
                    DeezerLinkMenuButton("playlist", p.id) { dismiss ->
                        if (library.owns(p)) {
                            DropdownMenuItem(
                                text = { Text(stringResource(R.string.playlist_delete)) },
                                leadingIcon = { Icon(Icons.Filled.Delete, contentDescription = null) },
                                onClick = {
                                    dismiss()
                                    deleting = p
                                },
                            )
                        }
                    }
                    if (library.owns(p)) {
                        TextButton(onClick = { library.openForm(p) }) {
                            Text(stringResource(R.string.playlist_edit))
                        }
                    } else {
                        LibraryAction("playlist", p.id)
                    }
                }
            }
        }
    }
}

@Composable
private fun EmptyShelf() {
    Text(
        stringResource(R.string.tracklist_empty),
        Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
        color = MaterialTheme.colorScheme.onSurfaceVariant,
    )
}

/**
 * Book posture (half-opened, vertical hinge): the library sits on the left
 * page and the selected list's tracks on the
 * right page, split at the physical hinge. Selection is local, so both pages
 * stay visible instead of navigating away.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun PlaylistsBookScreen(
    player: PlayerController,
    hingeBounds: Rect,
    onAlbum: (Album) -> Unit,
    onArtist: (ArtistInfo) -> Unit,
    onBack: () -> Unit,
) {
    val library = LocalLibrary.current
    // null selects the Liked Songs pseudo-entry, listed first like on Home.
    var selected by remember { mutableStateOf<Playlist?>(null) }

    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(stringResource(R.string.nav_library)) },
                navigationIcon = {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = stringResource(R.string.action_back))
                    }
                },
            )
        },
    ) { padding ->
        HingeSplit(
            hingeBounds = hingeBounds,
            horizontalHinge = false,
            modifier = Modifier.fillMaxSize().padding(padding),
            first = {
                LibraryLists(
                    modifier = Modifier.fillMaxSize(),
                    selected = selected, split = true, onSelect = { selected = it },
                    onAlbum = onAlbum, onArtist = onArtist,
                )
            },
            second = {
                val sel = selected?.let { old -> library.rows?.playlists?.find { it.id == old.id } }
                LaunchedEffect(sel?.id) { if (sel == null && library.rows?.playlists != null) selected = null }
                // remember(sel?.id) resets the state to null on selection change so the
                // spinner shows while loading; produceState keeps its previous value
                // across key changes, leaving the old playlist's tracks clickable
                // under the new header.
                val owner = if (sel != null) LocalPlaylistListener.current else null
                var tracks by remember(sel?.id, owner) { mutableStateOf<List<Track>?>(null, androidx.compose.runtime.referentialEqualityPolicy()) }
                var attempt by remember(sel?.id, owner) { mutableStateOf(0) }
                var failed by remember(sel?.id, owner) { mutableStateOf(false) }
                LaunchedEffect(sel?.id, owner, attempt) {
                    val result = if (sel == null) Engine.favoritesOrNull() else Engine.playlistTracksOrNull(sel.id)
                    failed = result == null
                    if (result != null) tracks = result
                }
                Column(Modifier.fillMaxSize()) {
                    val heading = sel?.name ?: stringResource(R.string.home_liked)
                    SectionHeader(heading)
                    LocalShelf.current?.let { shelf ->
                        androidx.compose.material3.TextButton(
                            onClick = {
                                shelf.show(if (sel == null) ShelfSource("liked", "", heading)
                                    else ShelfSource("playlist", sel.id, heading, sel.artworkUrl))
                            },
                            enabled = player.premium && tracks != null && (selected == null || sel != null),
                        ) { Text(stringResource(R.string.shelf_prepare)) }
                    }
                    TrackList(
                        tracks,
                        player,
                        Modifier.fillMaxSize(),
                        playlistId = sel?.id,
                        loading = tracks == null && !failed,
                        failed = failed,
                        onRetry = {
                            // Retire unverified rows before clearing the error.
                            tracks = null
                            failed = false
                            attempt++
                        },
                        onTrackRemoved = { id -> tracks = tracks?.filterNot { it.id == id } },
                        currentRows = { tracks === it && !failed && selected?.id == sel?.id },
                        replaceRows = { fresh, verified -> tracks = fresh; failed = !verified },
                    )
                }
            },
        )
    }
}

/** A library row with separate browse and save actions. */
@Composable
private fun LibraryRow(
    title: String,
    subtitle: String,
    artworkUrl: String?,
    selected: Boolean,
    onClick: () -> Unit,
    action: @Composable () -> Unit = {},
) {
    Row(
        Modifier
            .fillMaxWidth()
            .background(if (selected) MaterialTheme.colorScheme.surfaceVariant else Color.Transparent)
            .clickable(onClick = onClick)
            .padding(horizontal = 16.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Artwork(artworkUrl, Modifier.size(52.dp), corner = 6)
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(
                title.ifBlank { stringResource(R.string.unknown_title) },
                style = MaterialTheme.typography.bodyLarge,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            if (subtitle.isNotBlank()) {
                Text(
                    subtitle,
                    style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        action()
    }
}
