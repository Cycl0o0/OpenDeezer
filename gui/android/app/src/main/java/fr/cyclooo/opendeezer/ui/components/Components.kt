package fr.cyclooo.opendeezer.ui.components

import fr.cyclooo.opendeezer.LocalFileTransfers
import fr.cyclooo.opendeezer.PlaylistAddition
import fr.cyclooo.opendeezer.LocalLibrary
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.PlaylistAdd
import androidx.compose.material.icons.automirrored.filled.PlaylistPlay
import androidx.compose.material.icons.automirrored.filled.VolumeUp
import androidx.compose.material.icons.filled.Album
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.DownloadDone
import androidx.compose.material.icons.filled.DownloadForOffline
import androidx.compose.material.icons.filled.Explicit
import androidx.compose.material.icons.filled.Favorite
import androidx.compose.material.icons.filled.FavoriteBorder
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.MusicNote
import androidx.compose.material.icons.filled.Person
import androidx.compose.material.icons.filled.Radio
import androidx.compose.material.icons.filled.SwapVert
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import coil.compose.SubcomposeAsyncImage
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Artist
import fr.cyclooo.opendeezer.engine.ConnectDevice
import fr.cyclooo.opendeezer.engine.Track
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.ui.DeezerLinkMenuItems
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map

/**
 * Playback controls and timelines run left to right in every language. Their
 * icons are not mirrored, so in a mirrored row "next" points back at Play.
 */
@Composable
fun LeftToRight(content: @Composable () -> Unit) =
    CompositionLocalProvider(LocalLayoutDirection provides LayoutDirection.Ltr, content = content)

@Composable
fun Artwork(
    url: String?,
    modifier: Modifier = Modifier,
    corner: Int = 8,
) {
    val shape = RoundedCornerShape(corner.dp)
    Box(
        modifier
            .clip(shape)
            .background(MaterialTheme.colorScheme.surfaceVariant),
        contentAlignment = Alignment.Center,
    ) {
        val clean = url?.takeIf { it.isNotBlank() }
        if (clean == null) {
            Icon(
                Icons.Filled.MusicNote,
                contentDescription = null,
                tint = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        } else {
            SubcomposeAsyncImage(
                model = clean,
                contentDescription = null,
                contentScale = ContentScale.Crop,
                modifier = Modifier.fillMaxWidth().aspectRatio(1f),
                loading = {
                    Icon(
                        Icons.Filled.MusicNote,
                        contentDescription = null,
                        tint = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                },
                error = {
                    Icon(
                        Icons.Filled.MusicNote,
                        contentDescription = null,
                        tint = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                },
            )
        }
    }
}

/**
 * The pages every song menu leads to; null on Android TV, where the details have
 * a button. [openAlbum] is null for the songs of an album's own page.
 */
class SongPlaces(
    val openAlbum: ((Track) -> Unit)?,
    val openArtist: (Artist) -> Unit,
    val showDetails: (Track) -> Unit,
)

val LocalSongPlaces = staticCompositionLocalOf<SongPlaces?> { null }

/** The artists that have a page: an uploaded song names one that has none. */
internal fun List<Artist>.withPage() = filter { it.id.isNotBlank() && it.id != "0" }

/** The entries [LocalSongPlaces] adds to a song's menu; none for an episode. */
@Composable
fun SongPlaceItems(track: Track, closeMenu: () -> Unit) {
    val places = LocalSongPlaces.current
    if (places == null || track.isEpisode) return
    val artist = track.artists.withPage().firstOrNull()
    if (artist != null) {
        DropdownMenuItem(
            text = { Text(stringResource(R.string.action_go_to_artist)) },
            leadingIcon = { Icon(Icons.Filled.Person, contentDescription = null) },
            onClick = {
                closeMenu()
                places.openArtist(artist)
            },
        )
    }
    places.openAlbum?.let { openAlbum ->
        DropdownMenuItem(
            text = { Text(stringResource(R.string.action_go_to_album)) },
            leadingIcon = { Icon(Icons.Filled.Album, contentDescription = null) },
            onClick = {
                closeMenu()
                openAlbum(track)
            },
        )
    }
    DropdownMenuItem(
        text = { Text(stringResource(R.string.song_details)) },
        leadingIcon = { Icon(Icons.Filled.Info, contentDescription = null) },
        onClick = {
            closeMenu()
            places.showDetails(track)
        },
    )
}

/**
 * Convenience [TrackRow] wired to a [PlayerController]: fills in the standard
 * menu (Play next / Add to queue / Add to playlist / Download / Download for
 * offline) and the "downloaded" badge from the player's premium flag and
 * offline-id set. Episodes are not playlist tracks, so they get no add action.
 * [onStartRadio], [onMoveSong], [onRemoveFromPlaylist] and [trailing] stay caller-supplied.
 */
@Composable
fun TrackRow(
    track: Track,
    player: PlayerController,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    trailing: @Composable (() -> Unit)? = null,
    onStartRadio: (() -> Unit)? = null,
    onRemoveFromPlaylist: (() -> Unit)? = null,
    onMoveSong: (() -> Unit)? = null,
) {
    val listener = LocalLibrary.current.listener
    val offlineIds by player.offlineIds.collectAsState()
    val likedIds by player.likedIds.collectAsState()
    // only the song: the position changes several times a second
    val nowId by remember(player) { player.state.map { it.current?.id }.distinctUntilChanged() }
        .collectAsState(player.state.value.current?.id)
    val exports = LocalFileTransfers.current
    TrackRow(
        track = track,
        onClick = onClick,
        modifier = modifier,
        trailing = trailing,
        onDownload = exports?.let { { it.track(track) } },
        downloadEnabled = player.premium,
        onStartRadio = onStartRadio,
        onPlayNext = { player.playNext(track) },
        onAddToQueue = { player.addToQueue(track) },
        onDownloadOffline = { player.downloadForOffline(track) },
        downloadOfflineEnabled = player.premium,
        offlineDownloaded = offlineIds.contains(track.id),
        onRemoveFromPlaylist = onRemoveFromPlaylist,
        onMoveSong = onMoveSong,
        playing = nowId == track.id,
        liked = !track.isEpisode && likedIds.contains(track.id),
        onToggleLike = if (track.isEpisode) null else ({ player.toggleFavorite(track, listener) }),
    )
}

/**
 * A track list row. Tapping runs [onClick]. When any menu callback is supplied
 * the row shows a More button and still opens the same menu on a long-press.
 * The Download items are enabled only when their
 * *_Enabled flag is set (premium), otherwise shown disabled with a hint —
 * downloads are premium-only. [offlineDownloaded] renders a "downloaded" badge
 * for cache-available tracks. [onStartRadio] seeds a "song radio" from this
 * track. [onMoveSong] and [onRemoveFromPlaylist] are offered only on a playlist the
 * listener owns.
 * [playing] marks the song in the player, [liked] one in Liked Songs, which
 * [onToggleLike] adds or removes.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun TrackRow(
    track: Track,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    trailing: @Composable (() -> Unit)? = null,
    onDownload: (() -> Unit)? = null,
    downloadEnabled: Boolean = true,
    onStartRadio: (() -> Unit)? = null,
    onPlayNext: (() -> Unit)? = null,
    onAddToQueue: (() -> Unit)? = null,
    onDownloadOffline: (() -> Unit)? = null,
    downloadOfflineEnabled: Boolean = true,
    offlineDownloaded: Boolean = false,
    onRemoveFromPlaylist: (() -> Unit)? = null,
    onMoveSong: (() -> Unit)? = null,
    playing: Boolean = false,
    liked: Boolean = false,
    onToggleLike: (() -> Unit)? = null,
) {
    val linkKind = if (track.isEpisode) "episode" else "track"
    val library = LocalLibrary.current
    val hasMenu = !track.isEpisode || onDownload != null || onStartRadio != null ||
        onPlayNext != null || onAddToQueue != null || onDownloadOffline != null ||
        onMoveSong != null || onRemoveFromPlaylist != null || onToggleLike != null || track.id.isNotBlank()
    var menuOpen by remember { mutableStateOf(false) }
    val clickModifier =
        if (hasMenu) {
            Modifier.combinedClickable(onClick = onClick, onLongClick = { menuOpen = true })
        } else {
            Modifier.clickable(onClick = onClick)
        }
    Box {
        Row(
            modifier
                .fillMaxWidth()
                .then(clickModifier)
                .padding(horizontal = 16.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Artwork(track.artworkUrl, Modifier.size(52.dp), corner = 6)
            Spacer(Modifier.width(12.dp))
            Column(Modifier.weight(1f)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(
                        track.name.ifBlank { stringResource(R.string.unknown_title) },
                        style = MaterialTheme.typography.bodyLarge,
                        color = if (playing) MaterialTheme.colorScheme.primary else Color.Unspecified,
                        fontWeight = if (playing) FontWeight.Bold else null,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f, fill = false),
                    )
                    if (track.explicit) {
                        Spacer(Modifier.width(4.dp))
                        Icon(
                            Icons.Filled.Explicit,
                            contentDescription = stringResource(R.string.cd_explicit),
                            modifier = Modifier.size(16.dp),
                            tint = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
                val sub = track.artistLine.ifBlank { track.albumName }
                if (sub.isNotBlank()) {
                    Text(
                        sub,
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            if (playing) {
                Spacer(Modifier.width(8.dp))
                Icon(
                    Icons.AutoMirrored.Filled.VolumeUp,
                    contentDescription = stringResource(R.string.cd_now_playing),
                    modifier = Modifier.size(18.dp),
                    tint = MaterialTheme.colorScheme.primary,
                )
            }
            if (liked) {
                Spacer(Modifier.width(8.dp))
                Icon(
                    Icons.Filled.Favorite,
                    contentDescription = stringResource(R.string.home_liked),
                    modifier = Modifier.size(16.dp),
                    tint = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            if (offlineDownloaded) {
                Spacer(Modifier.width(8.dp))
                Icon(
                    Icons.Filled.DownloadDone,
                    contentDescription = stringResource(R.string.cd_downloaded),
                    modifier = Modifier.size(18.dp),
                    tint = MaterialTheme.colorScheme.primary,
                )
            }
            if (trailing != null) {
                Spacer(Modifier.width(8.dp))
                trailing()
            } else if (track.durationMs > 0) {
                Spacer(Modifier.width(8.dp))
                Text(
                    formatDuration(track.durationMs),
                    style = MaterialTheme.typography.labelMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            if (hasMenu) {
                Box {
                    IconButton(onClick = { menuOpen = true }) {
                        Icon(Icons.Filled.MoreVert, contentDescription = stringResource(R.string.cd_more))
                    }
                    DropdownMenu(expanded = menuOpen, onDismissRequest = { menuOpen = false }) {
                        if (!track.isEpisode && library.listener.isNotBlank()) {
                            DropdownMenuItem(
                                text = { Text(stringResource(R.string.playlist_add)) },
                                leadingIcon = { Icon(Icons.AutoMirrored.Filled.PlaylistAdd, contentDescription = null) },
                                onClick = {
                                    menuOpen = false
                                    library.startAddition(PlaylistAddition.music(library.listener, listOf(track)))
                                },
                            )
                        }
                        if (onPlayNext != null) {
                            DropdownMenuItem(
                                text = { Text(stringResource(R.string.action_play_next)) },
                                leadingIcon = { Icon(Icons.AutoMirrored.Filled.PlaylistPlay, contentDescription = null) },
                                onClick = {
                                    menuOpen = false
                                    onPlayNext()
                                },
                            )
                        }
                        if (onAddToQueue != null) {
                            DropdownMenuItem(
                                text = { Text(stringResource(R.string.action_add_to_queue)) },
                                leadingIcon = { Icon(Icons.AutoMirrored.Filled.PlaylistAdd, contentDescription = null) },
                                onClick = {
                                    menuOpen = false
                                    onAddToQueue()
                                },
                            )
                        }
                        if (onToggleLike != null) {
                            DropdownMenuItem(
                                text = { Text(stringResource(if (liked) R.string.action_unlike else R.string.cd_like)) },
                                leadingIcon = {
                                    Icon(
                                        if (liked) Icons.Filled.Favorite else Icons.Filled.FavoriteBorder,
                                        contentDescription = null,
                                    )
                                },
                                onClick = {
                                    menuOpen = false
                                    onToggleLike()
                                },
                            )
                        }
                        if (onStartRadio != null) {
                            DropdownMenuItem(
                                text = { Text(stringResource(R.string.action_start_radio)) },
                                leadingIcon = { Icon(Icons.Filled.Radio, contentDescription = null) },
                                onClick = {
                                    menuOpen = false
                                    onStartRadio()
                                },
                            )
                        }
                        if (onDownloadOffline != null) {
                            DropdownMenuItem(
                                text = {
                                    if (downloadOfflineEnabled) {
                                        Text(stringResource(R.string.action_download_offline))
                                    } else {
                                        Column {
                                            Text(stringResource(R.string.action_download_offline))
                                            Text(
                                                stringResource(R.string.download_requires_premium),
                                                style = MaterialTheme.typography.bodySmall,
                                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                            )
                                        }
                                    }
                                },
                                leadingIcon = { Icon(Icons.Filled.DownloadForOffline, contentDescription = null) },
                                enabled = downloadOfflineEnabled,
                                onClick = {
                                    menuOpen = false
                                    onDownloadOffline()
                                },
                            )
                        }
                        if (onDownload != null) {
                            DropdownMenuItem(
                                text = {
                                    if (downloadEnabled) {
                                        Text(stringResource(R.string.action_download))
                                    } else {
                                        Column {
                                            Text(stringResource(R.string.action_download))
                                            Text(
                                                stringResource(R.string.download_requires_premium),
                                                style = MaterialTheme.typography.bodySmall,
                                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                            )
                                        }
                                    }
                                },
                                leadingIcon = { Icon(Icons.Filled.Download, contentDescription = null) },
                                enabled = downloadEnabled,
                                onClick = {
                                    menuOpen = false
                                    onDownload()
                                },
                            )
                        }
                        SongPlaceItems(track) { menuOpen = false }
                        if (onMoveSong != null) {
                            DropdownMenuItem(
                                text = { Text(stringResource(R.string.playlist_move_menu)) },
                                leadingIcon = { Icon(Icons.Filled.SwapVert, contentDescription = null) },
                                onClick = {
                                    menuOpen = false
                                    onMoveSong()
                                },
                            )
                        }
                        if (onRemoveFromPlaylist != null) {
                            DropdownMenuItem(
                                text = { Text(stringResource(R.string.action_remove_from_playlist)) },
                                leadingIcon = {
                                    Icon(
                                        Icons.Filled.Delete,
                                        contentDescription = stringResource(R.string.action_remove_from_playlist),
                                    )
                                },
                                onClick = {
                                    menuOpen = false
                                    onRemoveFromPlaylist()
                                },
                            )
                        }
                        DeezerLinkMenuItems(linkKind, track.id) { menuOpen = false }
                    }
                }
            }
        }
    }
}

@Composable
fun MediaCard(
    title: String,
    subtitle: String,
    artworkUrl: String?,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    round: Boolean = false,
    titleLines: Int = 1,
    shareKind: String = "",
    shareId: String = "",
) {
    Box(modifier.width(150.dp)) {
        Column(
            Modifier
                .fillMaxWidth()
                .clickable(onClick = onClick)
                .padding(8.dp),
        ) {
            Artwork(
                artworkUrl,
                Modifier.fillMaxWidth().aspectRatio(1f),
                corner = if (round) 75 else 8,
            )
            Spacer(Modifier.padding(top = 6.dp))
            Text(
                title.ifBlank { stringResource(R.string.unknown_title) },
                style = MaterialTheme.typography.bodyMedium,
                maxLines = titleLines,
                overflow = TextOverflow.Ellipsis,
            )
            if (subtitle.isNotBlank()) {
                Text(
                    subtitle,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        ItemMenu(shareKind, shareId, Modifier.align(Alignment.TopEnd))
    }
}

/** The menu of an album, an artist, a playlist or a podcast in a list. */
@Composable
private fun ItemMenu(kind: String, id: String, modifier: Modifier = Modifier) {
    if (kind.isBlank() || id.isBlank()) return
    val library = LocalLibrary.current
    var open by remember(kind, id) { mutableStateOf(false) }
    Box(modifier) {
        IconButton(onClick = { open = true }) {
            Icon(Icons.Filled.MoreVert, contentDescription = stringResource(R.string.cd_more))
        }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            if (kind == "album") {
                DropdownMenuItem(
                    text = { Text(stringResource(R.string.playlist_add)) },
                    leadingIcon = { Icon(Icons.AutoMirrored.Filled.PlaylistAdd, contentDescription = null) },
                    onClick = {
                        open = false
                        library.startAddition(PlaylistAddition.album(library.listener, id))
                    },
                )
            }
            DeezerLinkMenuItems(kind, id) { open = false }
        }
    }
}

/** An album, an artist, a playlist or a podcast in a list. */
@Composable
fun MediaRow(
    title: String,
    subtitle: String,
    artworkUrl: String?,
    round: Boolean = false,
    shareKind: String = "",
    shareId: String = "",
    onClick: () -> Unit,
) {
    Row(
        Modifier
            .fillMaxWidth()
            .clickable(onClick = onClick)
            .padding(horizontal = 16.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Artwork(artworkUrl, Modifier.size(56.dp), corner = if (round) 28 else 6)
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
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        ItemMenu(shareKind, shareId)
    }
}

@Composable
fun SectionHeader(text: String, modifier: Modifier = Modifier) {
    Text(
        text,
        style = MaterialTheme.typography.titleMedium,
        color = MaterialTheme.colorScheme.onBackground,
        modifier = modifier.padding(horizontal = 16.dp, vertical = 8.dp),
    )
}

@Composable
fun CenteredMessage(text: String, modifier: Modifier = Modifier) {
    Box(modifier.fillMaxWidth().padding(32.dp), contentAlignment = Alignment.Center) {
        Text(
            text,
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

/** A failed load, distinct from an empty list. Reuses the TV sentence and Retry. */
@Composable
fun LoadError(onRetry: () -> Unit, modifier: Modifier = Modifier.fillMaxSize()) {
    Column(
        modifier,
        verticalArrangement = Arrangement.Center,
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Text(
            stringResource(R.string.tv_load_error),
            modifier = Modifier.padding(horizontal = 32.dp),
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            textAlign = TextAlign.Center,
        )
        TextButton(onClick = onRetry) {
            Text(stringResource(R.string.action_retry))
        }
    }
}

/** Localized device-type label for a Connect peer (mirrors the desktop GUIs). */
@Composable
fun deviceTypeLabel(device: ConnectDevice): String = when (device.client.lowercase()) {
    "tui" -> stringResource(R.string.device_type_terminal)
    "darwin", "macos" -> "macOS"
    "windows" -> "Windows"
    "linux", "gnome", "kde" -> "Linux"
    "android" -> "Android"
    "" -> stringResource(R.string.device_type_generic)
    else -> device.client
}

fun formatDuration(ms: Long): String {
    if (ms <= 0) return "0:00"
    val totalSec = ms / 1000
    val m = totalSec / 60
    val s = totalSec % 60
    return "%d:%02d".format(m, s)
}

// Subtle row divider colour used across lists.
val dividerColor: Color
    @Composable get() = MaterialTheme.colorScheme.outlineVariant
