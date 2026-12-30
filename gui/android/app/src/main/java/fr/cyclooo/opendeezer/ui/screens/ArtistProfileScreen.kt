package fr.cyclooo.opendeezer.ui.screens

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.Radio
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExtendedFloatingActionButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import fr.cyclooo.opendeezer.LibraryAction
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Album
import fr.cyclooo.opendeezer.engine.ArtistInfo
import fr.cyclooo.opendeezer.engine.ArtistPage
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Release
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.rememberLibrary
import fr.cyclooo.opendeezer.ui.DeezerLinkMenuButton
import fr.cyclooo.opendeezer.ui.components.Artwork
import fr.cyclooo.opendeezer.ui.components.CenteredMessage
import fr.cyclooo.opendeezer.ui.components.MediaCard
import fr.cyclooo.opendeezer.ui.components.SectionHeader
import fr.cyclooo.opendeezer.ui.components.TrackRow
import kotlinx.coroutines.launch

/** Keeps the page while an album opened from it covers it: Back finds its place. */
private class ArtistPageModel(private val artistId: String) : ViewModel() {
    var load by mutableStateOf<ArtistLoad?>(null)
        private set
    var releases by mutableStateOf<List<Release>>(emptyList())
        private set

    init {
        reload()
    }

    /** Back to the spinner first, so a retry visibly reloads. */
    fun reload() {
        load = null
        viewModelScope.launch { load = ArtistLoad(Engine.artistProfile(artistId)) }
        viewModelScope.launch { releases = Engine.discography(artistId) }
    }
}

/**
 * Full artist profile: header (round portrait + fan count), top tracks, the
 * releases by type and related artists, mirroring the desktop GUIs' artist
 * view. The profile's albums show until the whole discography is there.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ArtistProfileScreen(
    artistId: String,
    artistName: String,
    player: PlayerController,
    onBack: () -> Unit,
    onAlbum: (Album) -> Unit,
    onArtist: (ArtistInfo) -> Unit,
) {
    val model = viewModel { ArtistPageModel(artistId) }
    val load = model.load
    rememberLibrary()
    val page = load?.page

    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(page?.artist?.name?.ifBlank { artistName } ?: artistName) },
                navigationIcon = {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = stringResource(R.string.action_back))
                    }
                },
                actions = {
                    LibraryAction("artist", artistId)
                    IconButton(onClick = { player.startArtistRadio(artistId) }) {
                        Icon(Icons.Filled.Radio, contentDescription = stringResource(R.string.action_start_radio))
                    }
                    DeezerLinkMenuButton("artist", artistId)
                },
            )
        },
        floatingActionButton = {
            val top = page?.top
            if (!top.isNullOrEmpty()) {
                ExtendedFloatingActionButton(
                    onClick = { player.playQueue(top, 0) },
                    icon = { Icon(Icons.Filled.PlayArrow, contentDescription = null) },
                    text = { Text(stringResource(R.string.action_play_all)) },
                )
            }
        },
    ) { padding ->
        Box(Modifier.fillMaxSize().padding(padding)) {
            when {
                load == null -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator()
                }
                page == null -> Column(
                    Modifier.fillMaxSize().padding(32.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.Center,
                ) {
                    Text(
                        stringResource(R.string.artist_load_error),
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    Spacer(Modifier.height(8.dp))
                    TextButton(onClick = model::reload) {
                        Text(stringResource(R.string.action_retry))
                    }
                }
                else -> ArtistProfileContent(page, model.releases, player, onAlbum, onArtist)
            }
        }
    }
}

/** Completed-load wrapper: distinguishes "still loading" (no value yet) from "failed" (null page). */
private data class ArtistLoad(val page: ArtistPage?)

@Composable
private fun ArtistProfileContent(
    page: ArtistPage,
    releases: List<Release>,
    player: PlayerController,
    onAlbum: (Album) -> Unit,
    onArtist: (ArtistInfo) -> Unit,
) {
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(bottom = 88.dp)) {
        item {
            Column(
                Modifier.fillMaxWidth().padding(top = 8.dp, bottom = 8.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                Artwork(page.artist.artworkUrl, Modifier.size(140.dp), corner = 70)
                Spacer(Modifier.height(12.dp))
                Text(
                    page.artist.name.ifBlank { stringResource(R.string.unknown_title) },
                    style = MaterialTheme.typography.headlineSmall,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                if (page.artist.nbFans > 0) {
                    Text(
                        pluralStringResource(R.plurals.n_fans, page.artist.nbFans, page.artist.nbFans),
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }
        if (page.top.isEmpty() && page.albums.isEmpty() && releases.isEmpty() && page.related.isEmpty()) {
            item { CenteredMessage(stringResource(R.string.tracklist_empty)) }
        }
        if (page.top.isNotEmpty()) {
            item { SectionHeader(stringResource(R.string.section_top_tracks)) }
            itemsIndexed(page.top, key = { i, t -> "t-$i-${t.id}" }) { index, track ->
                TrackRow(
                    track = track,
                    player = player,
                    onClick = { player.playQueue(page.top, index) },
                    onStartRadio = { player.startTrackRadio(track) },
                )
            }
        }
        if (releases.isEmpty()) {
            albumRail(R.string.section_albums, page.albums.map { it to it.artistLine }, onAlbum)
        } else {
            // The year tells an artist's releases apart, not the artist.
            fun rail(title: Int, type: String) =
                albumRail(title, releases.ofType(type).map { it.album to it.releaseDate.take(4) }, onAlbum)
            rail(R.string.section_albums, "album")
            rail(R.string.section_eps, "ep")
            rail(R.string.section_singles, "single")
            rail(R.string.section_compilations, "compile")
        }
        if (page.related.isNotEmpty()) {
            item { SectionHeader(stringResource(R.string.section_related_artists)) }
            item {
                LazyRow(contentPadding = PaddingValues(horizontal = 8.dp)) {
                    items(page.related, key = { "ar-${it.id}" }) { artist ->
                        MediaCard(
                            artist.name,
                            if (artist.nbFans > 0) pluralStringResource(R.plurals.n_fans, artist.nbFans, artist.nbFans) else "",
                            artist.artworkUrl,
                            { onArtist(artist) },
                            round = true,
                            shareKind = "artist",
                            shareId = artist.id,
                        )
                    }
                }
            }
        }
    }
}

private fun LazyListScope.albumRail(title: Int, albums: List<Pair<Album, String>>, onAlbum: (Album) -> Unit) {
    if (albums.isEmpty()) return
    item { SectionHeader(stringResource(title)) }
    item {
        LazyRow(contentPadding = PaddingValues(horizontal = 8.dp)) {
            items(albums, key = { (album, _) -> "a-${album.id}" }) { (album, caption) ->
                MediaCard(album.name, caption, album.artworkUrl, { onAlbum(album) }, shareKind = "album", shareId = album.id)
            }
        }
    }
}
