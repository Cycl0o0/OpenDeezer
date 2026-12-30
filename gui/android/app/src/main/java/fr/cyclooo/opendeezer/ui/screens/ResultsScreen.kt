package fr.cyclooo.opendeezer.ui.screens

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material3.CircularProgressIndicator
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
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Album
import fr.cyclooo.opendeezer.engine.ArtistInfo
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Playlist
import fr.cyclooo.opendeezer.engine.Podcast
import fr.cyclooo.opendeezer.engine.SearchResults
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.ui.components.CenteredMessage
import fr.cyclooo.opendeezer.ui.components.MediaRow
import fr.cyclooo.opendeezer.ui.components.TrackRow
import kotlinx.coroutines.launch

/** Every result of one [type]: the [first] ones at once, and more as the list is scrolled. */
internal class ResultsModel(val type: String, val query: String, first: SearchResults?) : ViewModel() {
    var results by mutableStateOf((first ?: SearchResults.EMPTY).only(type))
        private set
    /** Where the next page begins; null when that was everything. */
    var next by mutableStateOf(if (first == null) 0 else first.next[type])
        private set
    var failed by mutableStateOf(false)
        private set
    private var loading = false

    fun more() {
        val from = next ?: return
        if (loading) return
        loading = true
        failed = false
        viewModelScope.launch {
            val page = Engine.searchMore(query, type, from)
            loading = false
            failed = page == null
            if (page != null) {
                results += page
                next = page.next[type]
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun ResultsScreen(
    model: ResultsModel,
    player: PlayerController,
    onBack: () -> Unit,
    onAlbum: (Album) -> Unit,
    onArtist: (ArtistInfo) -> Unit,
    onPlaylist: (Playlist) -> Unit,
    onPodcast: (Podcast) -> Unit,
) {
    val title = when (model.type) {
        "track" -> R.string.section_tracks
        "album" -> R.string.section_albums
        "artist" -> R.string.section_artists
        "playlist" -> R.string.section_playlists
        else -> R.string.podcasts_title
    }
    Scaffold(
        topBar = {
            TopAppBar(
                title = {
                    Column {
                        Text(stringResource(title))
                        Text(
                            model.query,
                            style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                },
                navigationIcon = {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = stringResource(R.string.action_back))
                    }
                },
            )
        },
    ) { padding ->
        val results = model.results
        // An artist and an album can have the same id, so the keys have the type too.
        LazyColumn(Modifier.fillMaxSize().padding(padding), contentPadding = PaddingValues(bottom = 16.dp)) {
            itemsIndexed(results.tracks, key = { _, t -> "track-${t.id}" }) { index, track ->
                TrackRow(
                    track = track,
                    player = player,
                    onClick = { player.playQueue(results.tracks, index) },
                    onStartRadio = { player.startTrackRadio(track) },
                )
            }
            items(results.albums, key = { "album-${it.id}" }) {
                MediaRow(it.name, it.artistLine, it.artworkUrl, shareKind = "album", shareId = it.id) { onAlbum(it) }
            }
            items(results.artists, key = { "artist-${it.id}" }) {
                val fans = if (it.nbFans > 0) pluralStringResource(R.plurals.n_fans, it.nbFans, it.nbFans) else ""
                MediaRow(it.name, fans, it.artworkUrl, round = true, shareKind = "artist", shareId = it.id) { onArtist(it) }
            }
            items(results.playlists, key = { "playlist-${it.id}" }) {
                MediaRow(it.name, it.owner, it.artworkUrl, shareKind = "playlist", shareId = it.id) { onPlaylist(it) }
            }
            items(results.podcasts, key = { "podcast-${it.id}" }) {
                MediaRow(it.name, episodes(it), it.artworkUrl, shareKind = "show", shareId = it.id) { onPodcast(it) }
            }
            if (model.failed) {
                item(key = "failed") {
                    Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally) {
                        CenteredMessage(stringResource(R.string.tv_load_error))
                        TextButton(onClick = model::more) { Text(stringResource(R.string.action_retry)) }
                    }
                }
            } else if (model.next != null) {
                item(key = "more") {
                    // Again for each page: the end can still be in view after one that is short.
                    LaunchedEffect(model.next) { model.more() }
                    Box(Modifier.fillMaxWidth().padding(16.dp), contentAlignment = Alignment.Center) {
                        CircularProgressIndicator()
                    }
                }
            }
        }
    }
}
