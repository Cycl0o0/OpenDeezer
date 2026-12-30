package fr.cyclooo.opendeezer.ui.screens

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import fr.cyclooo.opendeezer.LibraryAction
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Album
import fr.cyclooo.opendeezer.engine.ArtistInfo
import fr.cyclooo.opendeezer.engine.Playlist
import fr.cyclooo.opendeezer.engine.Podcast
import fr.cyclooo.opendeezer.engine.SearchResults
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.rememberLibrary
import fr.cyclooo.opendeezer.ui.components.MediaCard
import fr.cyclooo.opendeezer.ui.components.SectionHeader
import fr.cyclooo.opendeezer.ui.components.TrackRow

/**
 * Renders a [SearchResults] (also reused for Charts): track rows plus horizontal
 * carousels of albums, artists, playlists and, with [onPodcast], podcasts. With
 * [onSeeAll], a type that has more results leads to all of them.
 */
@Composable
fun SearchResultsList(
    results: SearchResults,
    player: PlayerController,
    onAlbum: (Album) -> Unit,
    onArtist: (ArtistInfo) -> Unit,
    onPlaylist: (Playlist) -> Unit,
    modifier: Modifier = Modifier,
    onTrack: (Int) -> Unit = { player.playQueue(results.tracks, it) },
    onPodcast: ((Podcast) -> Unit)? = null,
    onSeeAll: ((String) -> Unit)? = null,
    state: LazyListState = rememberLazyListState(),
) {
    val header = @Composable { type: String, title: String ->
        ResultsHeader(title, onSeeAll?.takeIf { type in results.next }?.let { { it(type) } })
    }
    val library = rememberLibrary()
    LazyColumn(
        modifier = modifier,
        state = state,
        contentPadding = PaddingValues(bottom = 16.dp),
    ) {
        if (library.unavailable) {
            item {
                TextButton(onClick = { library.load(retry = true) }) {
                    Text(stringResource(R.string.action_retry))
                }
            }
        }
        if (results.tracks.isNotEmpty()) {
            item { header("track", stringResource(R.string.section_tracks)) }
            itemsIndexed(results.tracks, key = { i, t -> "t-$i-${t.id}" }) { index, track ->
                TrackRow(
                    track = track,
                    player = player,
                    onClick = { onTrack(index) },
                    onStartRadio = if (track.isEpisode) null else { { player.startTrackRadio(track) } },
                )
            }
        }
        if (results.albums.isNotEmpty()) {
            item { header("album", stringResource(R.string.section_albums)) }
            item {
                LazyRow(contentPadding = PaddingValues(horizontal = 8.dp)) {
                    items(results.albums, key = { "a-${it.id}" }) { album ->
                        Column(horizontalAlignment = Alignment.CenterHorizontally) {
                            MediaCard(
                                album.name,
                                album.artistLine,
                                album.artworkUrl,
                                { onAlbum(album) },
                                shareKind = "album",
                                shareId = album.id,
                            )
                            LibraryAction("album", album.id)
                        }
                    }
                }
            }
        }
        if (results.artists.isNotEmpty()) {
            item { header("artist", stringResource(R.string.section_artists)) }
            item {
                LazyRow(contentPadding = PaddingValues(horizontal = 8.dp)) {
                    items(results.artists, key = { "ar-${it.id}" }) { artist ->
                        Column(horizontalAlignment = Alignment.CenterHorizontally) {
                            MediaCard(
                                artist.name,
                                if (artist.nbFans > 0) pluralStringResource(R.plurals.n_fans, artist.nbFans, artist.nbFans) else "",
                                artist.artworkUrl,
                                { onArtist(artist) },
                                round = true,
                                shareKind = "artist",
                                shareId = artist.id,
                            )
                            LibraryAction("artist", artist.id)
                        }
                    }
                }
            }
        }
        if (results.playlists.isNotEmpty()) {
            item { header("playlist", stringResource(R.string.section_playlists)) }
            item {
                LazyRow(contentPadding = PaddingValues(horizontal = 8.dp)) {
                    items(results.playlists, key = { "p-${it.id}" }) { pl ->
                        Column(horizontalAlignment = Alignment.CenterHorizontally) {
                            MediaCard(
                                pl.name,
                                pl.owner,
                                pl.artworkUrl,
                                { onPlaylist(pl) },
                                shareKind = "playlist",
                                shareId = pl.id,
                            )
                            LibraryAction("playlist", pl.id)
                        }
                    }
                }
            }
        }
        if (onPodcast != null && results.podcasts.isNotEmpty()) {
            item { header("podcast", stringResource(R.string.podcasts_title)) }
            item {
                LazyRow(contentPadding = PaddingValues(horizontal = 8.dp)) {
                    items(results.podcasts, key = { "po-${it.id}" }) { podcast ->
                        MediaCard(
                            podcast.name,
                            episodes(podcast),
                            podcast.artworkUrl,
                            { onPodcast(podcast) },
                            shareKind = "show",
                            shareId = podcast.id,
                        )
                    }
                }
            }
        }
    }
}

@Composable
internal fun episodes(podcast: Podcast): String =
    if (podcast.episodeCount > 0) {
        pluralStringResource(R.plurals.n_episodes, podcast.episodeCount, podcast.episodeCount)
    } else {
        ""
    }

/** The name of a section, with a button at its end when there is an [onAction]. */
@Composable
internal fun ResultsHeader(
    title: String,
    onAction: (() -> Unit)?,
    action: String = stringResource(R.string.action_see_all),
) {
    Row(Modifier.fillMaxWidth().padding(end = 8.dp), verticalAlignment = Alignment.CenterVertically) {
        SectionHeader(title, Modifier.weight(1f).semantics { heading() })
        if (onAction != null) {
            TextButton(onClick = onAction) {
                Text(action, Modifier.semantics { contentDescription = "$action, $title" })
            }
        }
    }
}
