package fr.cyclooo.opendeezer.ui.screens

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.wrapContentHeight
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.navigation.NavBackStackEntry
import androidx.navigation.NavController
import fr.cyclooo.opendeezer.FileSource
import fr.cyclooo.opendeezer.LocalFileTransfers
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.Routes
import fr.cyclooo.opendeezer.engine.Album
import fr.cyclooo.opendeezer.engine.AlbumDetails
import fr.cyclooo.opendeezer.engine.Artist
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Release
import fr.cyclooo.opendeezer.engine.Track
import fr.cyclooo.opendeezer.engine.TrackDetails
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.ui.components.Artwork
import fr.cyclooo.opendeezer.ui.components.CenteredMessage
import fr.cyclooo.opendeezer.ui.components.LocalSongPlaces
import fr.cyclooo.opendeezer.ui.components.SongPlaces
import fr.cyclooo.opendeezer.ui.components.withPage
import java.text.DateFormat
import java.text.SimpleDateFormat
import java.util.Locale
import java.util.TimeZone

/** "2001-03-07" as the listener writes dates; anything else is returned as it is. */
internal fun longDate(day: String): String = runCatching {
    val utc = TimeZone.getTimeZone("UTC")
    val date = SimpleDateFormat("yyyy-MM-dd", Locale.US).apply { timeZone = utc; isLenient = false }.parse(day)
    DateFormat.getDateInstance(DateFormat.LONG).apply { timeZone = utc }.format(date!!)
}.getOrDefault(day)

/** A song on disc 2 has the number "2-3"; "" when unknown. */
internal fun trackNumber(details: TrackDetails): String = when {
    details.trackNumber <= 0 -> ""
    details.discNumber > 1 -> "${details.discNumber}-${details.trackNumber}"
    else -> "${details.trackNumber}"
}

/** The releases of one [type]. One Deezer names otherwise is among the albums. */
internal fun List<Release>.ofType(type: String): List<Release> = filter {
    it.type == type || (type == "album" && it.type !in setOf("ep", "single", "compile"))
}

@Composable
internal fun releaseTypeName(type: String): String = stringResource(
    when (type) {
        "ep" -> R.string.release_ep
        "single" -> R.string.release_single
        "compile" -> R.string.release_compilation
        else -> R.string.release_album
    },
)

/**
 * Above an album's songs: the cover, the artists, the type, the year and the
 * length. [details] come after the songs, or never.
 */
@Composable
fun AlbumHeader(tracks: List<Track>, details: AlbumDetails?, onArtist: (Artist) -> Unit) {
    Row(
        Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, bottom = 8.dp),
        horizontalArrangement = Arrangement.spacedBy(16.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Artwork(tracks.firstOrNull()?.artworkUrl, Modifier.size(112.dp))
        Column(Modifier.weight(1f)) {
            details?.artists.orEmpty().withPage().take(3).forEach { artist ->
                Text(
                    artist.name,
                    style = MaterialTheme.typography.titleMedium,
                    color = MaterialTheme.colorScheme.primary,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier
                        .clickable(role = Role.Button) { onArtist(artist) }
                        .heightIn(min = 48.dp)
                        .wrapContentHeight(),
                )
            }
            if (details != null) {
                Text(albumKind(details), style = MaterialTheme.typography.bodyMedium)
            }
            Text(
                albumLength(tracks),
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
}

/** "Album · 2001" */
@Composable
internal fun albumKind(details: AlbumDetails): String =
    listOf(releaseTypeName(details.type), details.releaseDate.take(4)).filter { it.isNotBlank() }.joinToString(" · ")

/** "14 tracks · 1 h 1 min" */
@Composable
internal fun albumLength(tracks: List<Track>): String {
    val seconds = tracks.sumOf { it.durationMs } / 1000
    return pluralStringResource(R.plurals.n_tracks, tracks.size, tracks.size) +
        if (seconds >= 60) " · " + formatListened(seconds) else ""
}

/** The date, the genres and the label, as far as they are known. */
internal fun albumNotes(details: AlbumDetails): List<String> =
    listOf(longDate(details.releaseDate), details.genres.joinToString(", "), details.label).filter { it.isNotBlank() }

/** Under an album's songs. */
@Composable
fun AlbumNotes(details: AlbumDetails) {
    val notes = albumNotes(details)
    if (notes.isEmpty()) return
    Text(
        notes.joinToString("\n"),
        style = MaterialTheme.typography.bodyMedium,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.padding(16.dp),
    )
}

/**
 * Gives every song menu in [content] its "Go to artist", "Go to album" and
 * "Song details", and shows the sheet.
 */
@Composable
fun SongPlacesHost(navController: NavController, content: @Composable () -> Unit) {
    var shown by remember { mutableStateOf<Track?>(null) }
    fun openArtist(artist: Artist) =
        navController.openOnce(Routes.ARTIST, artist.id, Routes.artist(artist.id, artist.name))
    val places = remember(navController) {
        SongPlaces(
            openAlbum = { track ->
                navController.openOnce(Routes.ALBUM_OF, track.id, Routes.albumOf(track.id, track.albumName))
            },
            openArtist = ::openArtist,
            showDetails = { shown = it },
        )
    }
    CompositionLocalProvider(LocalSongPlaces provides places, content = content)
    shown?.let { track ->
        SongDetailsSheet(
            track = track,
            onAlbum = {
                shown = null
                navController.openOnce(Routes.ALBUM, it.id, Routes.album(it.id, it.name))
            },
            onArtist = {
                shown = null
                openArtist(it)
            },
            onDismiss = { shown = null },
        )
    }
}

/** An album: its songs, between what is known of it. The menus of the songs do not lead here. */
@Composable
fun AlbumScreen(id: String, name: String, player: PlayerController, onBack: () -> Unit, onArtist: (Artist) -> Unit) {
    val details by produceState<AlbumDetails?>(null, id) { value = Engine.albumDetails(id) }
    // One opened by its link comes without its name.
    val title = name.ifBlank { details?.name.orEmpty() }
    val exports = LocalFileTransfers.current
    val places = LocalSongPlaces.current
    val here = remember(places) { places?.let { SongPlaces(openAlbum = null, it.openArtist, it.showDetails) } }
    CompositionLocalProvider(LocalSongPlaces provides here) {
        TrackListScreen(
            title = title,
            player = player,
            onBack = onBack,
            onBulkDownload = { exports?.open(FileSource("album", id, title)) },
            bulkDownloadLabel = stringResource(R.string.action_download_album),
            albumId = id,
            shareKind = "album",
            shareId = id,
            header = { tracks -> AlbumHeader(tracks, details, onArtist) },
            footer = { details?.let { AlbumNotes(it) } },
        ) { Engine.albumTracksOrNull(id) }
    }
}

/**
 * The album of the song in [entry]. A song in a list does not say which album
 * it is from: the page opens at once and asks. The answer stays with the
 * entry, for the way back and for [openOnce].
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AlbumOfSongScreen(
    entry: NavBackStackEntry,
    player: PlayerController,
    onBack: () -> Unit,
    onArtist: (Artist) -> Unit,
) {
    val trackId = entry.arguments?.getString("id").orEmpty()
    val name = entry.arguments?.getString("name").orEmpty()
    val albumId by entry.savedStateHandle.getStateFlow(ALBUM_FOUND, "").collectAsState()
    if (albumId.isNotEmpty()) {
        // The song may not have come with the name of its album.
        val found = entry.savedStateHandle.get<String>(ALBUM_NAME).orEmpty().ifBlank { name }
        return AlbumScreen(albumId, found, player, onBack, onArtist)
    }

    var attempt by remember { mutableIntStateOf(0) }
    val load by produceState<SongLoad?>(null, attempt) {
        value = null
        val details = Engine.trackDetails(trackId)
        details?.album?.let {
            entry.savedStateHandle[ALBUM_NAME] = it.name
            entry.savedStateHandle[ALBUM_FOUND] = it.id
        }
        value = SongLoad(details)
    }
    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(name) },
                navigationIcon = {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = stringResource(R.string.action_back))
                    }
                },
            )
        },
    ) { padding ->
        Column(
            Modifier.fillMaxSize().padding(padding),
            verticalArrangement = Arrangement.Center,
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            val answer = load
            when {
                answer == null || answer.details?.album != null -> CircularProgressIndicator()
                answer.details != null -> CenteredMessage(stringResource(R.string.song_without_album))
                else -> {
                    CenteredMessage(stringResource(R.string.album_open_failed))
                    Button(onClick = { attempt++ }) { Text(stringResource(R.string.action_retry)) }
                }
            }
        }
    }
}

private const val ALBUM_FOUND = "album"
private const val ALBUM_NAME = "album_name"

/** Opens [route], a page of [pattern] about [id], unless it is already on screen. */
private fun NavController.openOnce(pattern: String, id: String, route: String) {
    val here = currentBackStackEntry
    val shown = when (here?.destination?.route) {
        pattern -> here.arguments?.getString("id")
        Routes.ALBUM_OF -> here.savedStateHandle.get<String>(ALBUM_FOUND).takeIf { pattern == Routes.ALBUM }
        else -> null
    }
    if (shown != id) navigate(route)
}

/** Completed-load wrapper: no value yet is "loading", null details are "failed". */
private data class SongLoad(val details: TrackDetails?)

/** Where a song comes from and who made it. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun SongDetailsSheet(
    track: Track,
    onAlbum: (Album) -> Unit,
    onArtist: (Artist) -> Unit,
    onDismiss: () -> Unit,
) {
    val load by produceState<SongLoad?>(null, track.id) {
        value = SongLoad(Engine.trackDetails(track.id))
    }
    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
    ) {
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(bottom = 16.dp)) {
            Row(
                Modifier.padding(horizontal = 24.dp, vertical = 8.dp),
                horizontalArrangement = Arrangement.spacedBy(16.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Artwork(track.artworkUrl.ifBlank { load?.details?.album?.artworkUrl }, Modifier.size(56.dp))
                Column(Modifier.weight(1f)) {
                    Text(
                        track.name.ifBlank { stringResource(R.string.unknown_title) },
                        style = MaterialTheme.typography.titleLarge,
                        modifier = Modifier.semantics { heading() },
                    )
                    if (track.artistLine.isNotBlank()) {
                        Text(
                            track.artistLine,
                            style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
            }
            val details = load?.details
            when {
                load == null -> Box(Modifier.fillMaxWidth().padding(48.dp), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator()
                }
                details == null -> Text(
                    stringResource(R.string.song_details_failed),
                    style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(horizontal = 24.dp, vertical = 16.dp),
                )
                else -> SongFacts(details, onAlbum, onArtist)
            }
        }
    }
}

@Composable
private fun SongFacts(details: TrackDetails, onAlbum: (Album) -> Unit, onArtist: (Artist) -> Unit) {
    songFacts(details, onAlbum, onArtist).forEach { Fact(it) }
    if (details.credits.isEmpty()) return
    Text(
        stringResource(R.string.section_credits),
        style = MaterialTheme.typography.titleMedium,
        modifier = Modifier.padding(start = 24.dp, end = 24.dp, top = 16.dp, bottom = 4.dp).semantics { heading() },
    )
    songCredits(details).forEach { Fact(it) }
}

/** A name and its value, which leads to a page when there is an [open]. */
internal class SongFact(val name: String, val value: String, val open: (() -> Unit)? = null)

/** Where the song comes from. The credits have a heading of their own. */
@Composable
internal fun songFacts(details: TrackDetails, onAlbum: (Album) -> Unit, onArtist: (Artist) -> Unit): List<SongFact> =
    buildList {
        details.album?.let { add(SongFact(stringResource(R.string.release_album), it.name) { onAlbum(it) }) }
        for (artist in details.artists.withPage()) {
            add(SongFact(stringResource(R.string.fact_artist), artist.name) { onArtist(artist) })
        }
        if (details.releaseDate.isNotBlank()) {
            add(SongFact(stringResource(R.string.fact_release_date), longDate(details.releaseDate)))
        }
        val number = trackNumber(details)
        if (number.isNotEmpty()) add(SongFact(stringResource(R.string.fact_track_number), number))
    }

@Composable
internal fun songCredits(details: TrackDetails): List<SongFact> =
    details.credits.map { SongFact(creditName(it.role), it.names.joinToString(", ")) }

@Composable
private fun Fact(fact: SongFact) {
    Column(
        Modifier
            .fillMaxWidth()
            .then(
                if (fact.open != null) Modifier.clickable(role = Role.Button, onClick = fact.open)
                else Modifier.semantics(mergeDescendants = true) {},
            )
            .padding(horizontal = 24.dp, vertical = 8.dp),
    ) {
        Text(
            fact.name,
            style = MaterialTheme.typography.labelMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Text(
            fact.value,
            style = MaterialTheme.typography.bodyLarge,
            color = if (fact.open != null) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
        )
    }
}

@Composable
private fun creditName(role: String): String = when (role) {
    "composer" -> stringResource(R.string.credit_composer)
    "author" -> stringResource(R.string.credit_lyricist)
    "producer" -> stringResource(R.string.credit_producer)
    "vocals" -> stringResource(R.string.credit_vocals)
    "mixing" -> stringResource(R.string.credit_mixing)
    "mastering" -> stringResource(R.string.credit_mastering)
    else -> role
}
