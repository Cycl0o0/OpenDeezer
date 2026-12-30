package fr.cyclooo.opendeezer.ui.screens

import android.os.SystemClock
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.BarChart
import androidx.compose.material.icons.filled.Cast
import androidx.compose.material.icons.filled.CastConnected
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Explore
import androidx.compose.material.icons.filled.Favorite
import androidx.compose.material.icons.filled.History
import androidx.compose.material.icons.filled.Podcasts
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material.icons.filled.Stream
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import fr.cyclooo.opendeezer.LocalPlaylistListener
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.Routes
import fr.cyclooo.opendeezer.engine.Album
import fr.cyclooo.opendeezer.engine.ArtistInfo
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.HomeCard
import fr.cyclooo.opendeezer.engine.HomeData
import fr.cyclooo.opendeezer.engine.HomeSection
import fr.cyclooo.opendeezer.engine.Playlist
import fr.cyclooo.opendeezer.engine.Podcast
import fr.cyclooo.opendeezer.engine.SavedSession
import fr.cyclooo.opendeezer.engine.Track
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.ui.components.CenteredMessage
import fr.cyclooo.opendeezer.ui.components.LoadError
import fr.cyclooo.opendeezer.ui.components.MediaCard
import fr.cyclooo.opendeezer.ui.components.SectionHeader
import fr.cyclooo.opendeezer.ui.components.TrackRow
import java.util.Calendar
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch

/** Keeps the page while something is open over it. */
private class HomeModel(private val language: String) : ViewModel() {
    var data by mutableStateOf<HomeData?>(null)
        private set
    /** Null until Deezer answered. */
    var sections by mutableStateOf<List<HomeSection>?>(null)
        private set
    private var sectionsReadAt = 0L

    /** The last read of [data] failed; what an earlier one brought stays. */
    var failed by mutableStateOf(false)
        private set
    private var reading: Job? = null

    /** Reads the playlists again, and the sections once they are half an hour old. */
    fun refresh() {
        if (data == null) failed = false // back to the spinner
        reading?.cancel()
        reading = viewModelScope.launch {
            // The engine hides a failed read of the charts: nothing at all is a failure.
            val found = Engine.homeOrNull()
                ?.takeUnless { it.topTracks.isEmpty() && it.topAlbums.isEmpty() && it.playlists.isEmpty() }
            failed = found == null
            if (found != null) data = found
        }
        if (sectionsReadAt != 0L && SystemClock.elapsedRealtime() - sectionsReadAt < 30 * 60_000) return
        viewModelScope.launch {
            val found = Engine.homeSections(language)
            if (found != null) sectionsReadAt = SystemClock.elapsedRealtime()
            sections = found ?: sections.orEmpty()
        }
    }
}

private data class QuickPick(val label: String, val icon: ImageVector, val route: String)

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun HomeScreen(
    accountName: String,
    connected: Boolean,
    player: PlayerController,
    onNavigate: (String) -> Unit,
    onAlbum: (Album) -> Unit,
    onArtist: (ArtistInfo) -> Unit,
    onPlaylist: (Playlist) -> Unit,
    onPodcast: (Podcast) -> Unit,
    onCast: () -> Unit,
    onSettings: () -> Unit,
) {
    val language = stringResource(R.string.content_language)
    val model = viewModel(key = "home $language") { HomeModel(language) }
    LaunchedEffect(model) { model.refresh() }
    val saved by produceState<SavedSession?>(initialValue = null) {
        value = Engine.savedSession()
    }
    var resumeError by remember { mutableStateOf<Int?>(null) }
    var dismissed by remember { mutableStateOf(false) }
    val owner = LocalPlaylistListener.current // null while the profile changes
    val playing by remember(player) { player.state.map { it.current != null }.distinctUntilChanged() }
        .collectAsState(player.state.value.current != null)

    val hour = Calendar.getInstance().get(Calendar.HOUR_OF_DAY)
    val timeGreeting = when {
        hour < 12 -> stringResource(R.string.greeting_morning)
        hour < 17 -> stringResource(R.string.greeting_afternoon)
        else -> stringResource(R.string.greeting_evening)
    }
    val greeting = if (accountName.isNotBlank()) {
        stringResource(R.string.greeting_named, timeGreeting, accountName)
    } else {
        timeGreeting
    }

    val quickPicks = listOf(
        QuickPick(stringResource(R.string.home_liked), Icons.Filled.Favorite, Routes.LIKED),
        QuickPick("Flow", Icons.Filled.Stream, Routes.FLOW),
        QuickPick(stringResource(R.string.explore_title), Icons.Filled.Explore, Routes.EXPLORE),
        QuickPick(stringResource(R.string.charts_title), Icons.Filled.BarChart, Routes.CHARTS),
        QuickPick(stringResource(R.string.podcasts_title), Icons.Filled.Podcasts, Routes.PODCASTS),
    )

    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(stringResource(R.string.app_name)) },
                actions = {
                    IconButton(onClick = { onNavigate(Routes.HISTORY) }) {
                        Icon(Icons.Filled.History, contentDescription = stringResource(R.string.history_title))
                    }
                    IconButton(onClick = onCast) {
                        Icon(
                            if (connected) Icons.Filled.CastConnected else Icons.Filled.Cast,
                            contentDescription = stringResource(R.string.cd_connect),
                            tint = if (connected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
                        )
                    }
                    IconButton(onClick = onSettings) {
                        Icon(Icons.Filled.Settings, contentDescription = stringResource(R.string.settings_title))
                    }
                },
            )
        },
    ) { padding ->
        // Snapshot read in composable scope so LazyColumn recomposes on data arrival.
        val data = model.data
        val sections = model.sections

        LazyColumn(
            Modifier.fillMaxSize().padding(padding),
            contentPadding = PaddingValues(bottom = 16.dp),
        ) {
            // Search is a first-viewport action; the dedicated screen owns input
            // focus and results so returning home preserves the browse position.
            item {
                Surface(
                    onClick = { onNavigate(Routes.SEARCH) },
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 16.dp, vertical = 8.dp),
                    shape = RoundedCornerShape(28.dp),
                    color = MaterialTheme.colorScheme.surfaceVariant,
                ) {
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .heightIn(min = 56.dp)
                            .padding(horizontal = 16.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Icon(
                            Icons.Filled.Search,
                            contentDescription = null,
                            tint = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        Text(
                            stringResource(R.string.search_hint),
                            style = MaterialTheme.typography.bodyLarge,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }

            // 1. Time-based greeting
            item {
                Text(
                    greeting,
                    style = MaterialTheme.typography.headlineMedium,
                    modifier = Modifier.padding(horizontal = 16.dp, vertical = 12.dp),
                )
            }

            // Resume is an explicit action. It never starts on its own, and it
            // never reads the unowned legacy resume.json.
            saved?.takeUnless { dismissed || playing }?.let { session ->
                val trackName = session.tracks.getOrNull(session.index)?.name.orEmpty()
                item {
                    val resumeLabel = if (trackName.isNotBlank()) {
                        stringResource(R.string.resume_named, trackName)
                    } else {
                        stringResource(R.string.action_resume)
                    }
                    Column(Modifier.padding(horizontal = 16.dp, vertical = 4.dp)) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Button(
                                onClick = {
                                    resumeError = null
                                    owner?.takeIf { it.current() }?.let {
                                        player.resumeSavedSession(it.key) { ok ->
                                            if (!ok) resumeError = R.string.resume_failed
                                        }
                                    }
                                },
                                modifier = Modifier
                                    .weight(1f, fill = false)
                                    .semantics { contentDescription = resumeLabel },
                            ) {
                                Text(resumeLabel)
                            }
                            IconButton(
                                onClick = {
                                    owner?.takeIf { it.current() }?.let {
                                        player.dismissSavedSession(it.key) { ok ->
                                            if (ok) dismissed = true else resumeError = R.string.resume_dismiss_failed
                                        }
                                    }
                                },
                            ) {
                                Icon(Icons.Filled.Close, contentDescription = stringResource(R.string.cd_dismiss))
                            }
                        }
                        resumeError?.let { error ->
                            Text(
                                stringResource(error),
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.error,
                                modifier = Modifier.padding(top = 4.dp),
                            )
                        }
                    }
                }
            }

            // 2. Quick-pick cards: Liked Songs · Flow · Explore · Charts · Podcasts.
            // They scroll where it is too narrow for them.
            item {
                LazyRow(
                    contentPadding = PaddingValues(horizontal = 16.dp),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    items(quickPicks, key = { it.route }) { qp ->
                        Card(
                            onClick = { onNavigate(qp.route) },
                            modifier = Modifier.width(148.dp),
                        ) {
                            Column(
                                Modifier
                                    .fillMaxWidth()
                                    .padding(vertical = 12.dp, horizontal = 12.dp),
                                horizontalAlignment = Alignment.CenterHorizontally,
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                Icon(
                                    qp.icon,
                                    contentDescription = null,
                                    tint = MaterialTheme.colorScheme.primary,
                                    modifier = Modifier.size(24.dp),
                                )
                                Text(
                                    qp.label,
                                    style = MaterialTheme.typography.labelMedium,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                    textAlign = TextAlign.Center,
                                )
                            }
                        }
                    }
                }
            }

            item { Spacer(Modifier.height(16.dp)) }

            // 3. What Deezer picks for the listener
            sections?.forEach { section ->
                item { SectionHeader(section.title) }
                item { HomeRail(section.cards, player, onAlbum, onArtist, onPlaylist, onPodcast) }
            }

            // Show spinner until data arrives
            if (sections == null || data == null && !model.failed) {
                item {
                    Box(
                        Modifier
                            .fillMaxWidth()
                            .height(120.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        CircularProgressIndicator()
                    }
                }
            }
            if (model.failed) {
                item {
                    LoadError(
                        onRetry = model::refresh,
                        modifier = Modifier.fillMaxWidth().height(if (data == null) 160.dp else 120.dp),
                    )
                }
            }
            if (data != null) {
                // 4. Top Tracks horizontal rail, when Deezer has nothing for the listener
                if (sections?.isEmpty() == true && data.topTracks.isEmpty() && data.playlists.isEmpty()) {
                    item { CenteredMessage(stringResource(R.string.tracklist_empty)) }
                }
                if (sections?.isEmpty() == true && data.topTracks.isNotEmpty()) {
                    item { SectionHeader(stringResource(R.string.section_top_tracks)) }
                    item {
                        TrackRail(data.topTracks, player)
                    }
                }

                // 5. Library shortcut and playlist previews
                item {
                    Row(
                        Modifier.fillMaxWidth().padding(end = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        SectionHeader(stringResource(R.string.nav_library), Modifier.weight(1f))
                        TextButton(onClick = { onNavigate(Routes.PLAYLISTS) }) {
                            Text(stringResource(R.string.action_see_all))
                        }
                    }
                }
                if (data.playlists.isNotEmpty()) {
                    item {
                        LazyRow(contentPadding = PaddingValues(horizontal = 8.dp)) {
                            items(data.playlists, key = { "hp-${it.id}" }) { pl ->
                                PlaylistCard(pl, onPlaylist)
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun HomeRail(
    cards: List<HomeCard>,
    player: PlayerController,
    onAlbum: (Album) -> Unit,
    onArtist: (ArtistInfo) -> Unit,
    onPlaylist: (Playlist) -> Unit,
    onPodcast: (Podcast) -> Unit,
) {
    val songs = remember(cards) { cards.mapNotNull { card -> card.track.takeIf { !card.mix } } }
    if (songs.size == cards.size) {
        TrackRail(songs, player)
        return
    }
    LazyRow(contentPadding = PaddingValues(horizontal = 8.dp)) {
        items(cards) { card ->
            card.track?.let {
                MediaCard(
                    it.name,
                    it.artistLine,
                    it.artworkUrl,
                    { if (card.mix) player.startTrackRadio(it) else player.playQueue(songs, songs.indexOf(it)) },
                    shareKind = "track",
                    shareId = it.id,
                )
            }
            card.album?.let {
                MediaCard(it.name, it.artistLine, it.artworkUrl, { onAlbum(it) }, shareKind = "album", shareId = it.id)
            }
            card.artist?.let {
                val fans = if (it.nbFans > 0) pluralStringResource(R.plurals.n_fans, it.nbFans, it.nbFans) else ""
                MediaCard(
                    it.name,
                    fans,
                    it.artworkUrl,
                    { onArtist(it) },
                    round = true,
                    shareKind = "artist",
                    shareId = it.id,
                )
            }
            card.playlist?.let { PlaylistCard(it, onPlaylist) }
            card.podcast?.let {
                MediaCard(it.name, it.description, it.artworkUrl, { onPodcast(it) }, shareKind = "show", shareId = it.id)
            }
        }
    }
}

@Composable
private fun TrackRail(tracks: List<Track>, player: PlayerController) {
    LazyRow(contentPadding = PaddingValues(horizontal = 8.dp)) {
        itemsIndexed(tracks, key = { i, t -> "ht-$i-${t.id}" }) { index, track ->
            // Constrain TrackRow to a fixed width so it works inside LazyRow.
            Box(Modifier.width(280.dp)) {
                TrackRow(track = track, player = player, onClick = { player.playQueue(tracks, index) })
            }
        }
    }
}

@Composable
private fun PlaylistCard(playlist: Playlist, onOpen: (Playlist) -> Unit) = MediaCard(
    title = playlist.name,
    subtitle = if (playlist.trackCount > 0) {
        pluralStringResource(R.plurals.n_tracks, playlist.trackCount, playlist.trackCount)
    } else {
        playlist.owner
    },
    artworkUrl = playlist.artworkUrl,
    onClick = { onOpen(playlist) },
    shareKind = "playlist",
    shareId = playlist.id,
)
