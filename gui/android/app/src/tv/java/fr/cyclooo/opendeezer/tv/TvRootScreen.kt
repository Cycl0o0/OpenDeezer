package fr.cyclooo.opendeezer.tv

import fr.cyclooo.opendeezer.LocalFileTransfers
import fr.cyclooo.opendeezer.FileSource
import android.widget.Toast
import fr.cyclooo.opendeezer.MixDialogs
import fr.cyclooo.opendeezer.MixPicker
import fr.cyclooo.opendeezer.MixProgress
import fr.cyclooo.opendeezer.rememberFlowBrowser
import androidx.activity.compose.BackHandler
import fr.cyclooo.opendeezer.LocalShelf
import fr.cyclooo.opendeezer.engine.ShelfSource
import fr.cyclooo.opendeezer.RecommendationButton
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.focusGroup
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.relocation.BringIntoViewResponder
import androidx.compose.foundation.relocation.bringIntoViewResponder
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.PlaylistAdd
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.DeleteSweep
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.DownloadDone
import androidx.compose.material.icons.filled.DownloadForOffline
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material.icons.filled.Pause
import androidx.compose.material.icons.filled.Person
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.Radio
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.SkipNext
import androidx.compose.material.icons.filled.SkipPrevious
import androidx.compose.material.icons.filled.SwapVert
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusProperties
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.geometry.toRect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.layout
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.toSize
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import fr.cyclooo.opendeezer.AppViewModel
import fr.cyclooo.opendeezer.LocalPlaylistListener
import fr.cyclooo.opendeezer.PlaylistListener
import fr.cyclooo.opendeezer.playlistMoveAction
import fr.cyclooo.opendeezer.PlaylistAddition
import fr.cyclooo.opendeezer.LocalLibrary
import fr.cyclooo.opendeezer.AutoplayOfferDialog
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Album
import fr.cyclooo.opendeezer.engine.AlbumDetails
import fr.cyclooo.opendeezer.engine.Artist
import fr.cyclooo.opendeezer.engine.ArtistInfo
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.HistoryEntry
import fr.cyclooo.opendeezer.engine.HistoryStats
import fr.cyclooo.opendeezer.engine.HomeData
import fr.cyclooo.opendeezer.engine.Playlist
import fr.cyclooo.opendeezer.engine.Release
import fr.cyclooo.opendeezer.engine.SearchResults
import fr.cyclooo.opendeezer.engine.Track
import fr.cyclooo.opendeezer.engine.TrackStat
import fr.cyclooo.opendeezer.libraryLabel
import fr.cyclooo.opendeezer.player.DownloadEvent
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.rememberLibrary
import fr.cyclooo.opendeezer.ui.components.Artwork
import fr.cyclooo.opendeezer.ui.components.LeftToRight
import fr.cyclooo.opendeezer.ui.components.withPage
import fr.cyclooo.opendeezer.ui.nextEpisodeSpeed
import fr.cyclooo.opendeezer.ui.screens.albumKind
import fr.cyclooo.opendeezer.ui.screens.albumLength
import fr.cyclooo.opendeezer.ui.screens.albumNotes
import fr.cyclooo.opendeezer.ui.screens.ofType
import fr.cyclooo.opendeezer.ui.speedText
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import java.util.UUID

/** What an album's or an artist's page says besides its songs. */
private class TvAbout {
    var album by mutableStateOf<AlbumDetails?>(null)
    var artist by mutableStateOf<ArtistInfo?>(null)
    var releases by mutableStateOf<List<Release>>(emptyList())
}

/** A pushed album/artist/playlist detail view, shown as an overlay over the content. */
private data class TvDetailData(
    val title: String,
    val subtitle: String,
    val artworkUrl: String,
    val tracks: List<Track>,
    // Source ids for the detail actions: batch-download (album/playlist) and
    // artist radio. Null when not applicable to this detail's origin.
    val albumId: String? = null,
    val playlistId: String? = null,
    val orderOwner: PlaylistListener? = null,
    // A replacement with the same tracks still retires pending D-pad actions.
    val page: Any = Any(),
    val artistId: String? = null,
    val about: TvAbout = TvAbout(),
    // The page's place in its list is kept under this while another one covers it.
    val key: String = UUID.randomUUID().toString(),
)

@Composable
fun TvRootScreen(vm: AppViewModel) {
    var nav by remember { mutableStateOf(TvNav.Home) }
    // An album opened from an artist's page covers it: Back returns there.
    var details by remember { mutableStateOf(emptyList<TvDetailData>()) }
    val places = rememberSaveableStateHolder()
    var songShown by remember { mutableStateOf<Track?>(null) }
    val library = LocalLibrary.current
    val orderOwner = LocalPlaylistListener.current
    val exports = LocalFileTransfers.current
    var opening by remember { mutableStateOf<Job?>(null) }
    val detailBusy = opening != null
    var detailRetry by remember { mutableStateOf<(() -> Unit)?>(null) }
    val player = vm.player
    val playerState by player.state.collectAsStateWithLifecycle()
    val context = LocalContext.current
    AutoplayOfferDialog(player)
    LaunchedEffect(player) {
        player.messages.collect { id ->
            Toast.makeText(context, context.getString(id), Toast.LENGTH_SHORT).show()
        }
    }
    val scope = rememberCoroutineScope()

    fun stopOpening() {
        opening?.cancel()
        opening = null
        detailRetry = null
    }
    fun close(count: Int = 1) {
        details.takeLast(count).forEach { places.removeState(it.key) }
        details = details.dropLast(count)
    }

    // Remote/hardware BACK: close the unsaved-profile notice, a page that is still
    // loading or the detail overlay first, then fall back to Home; disabled on Home
    // with none of them so BACK exits the app as expected.
    BackHandler(
        enabled = vm.unsavedProfileId != null || details.isNotEmpty() || detailBusy || detailRetry != null ||
            nav != TvNav.Home,
    ) {
        when {
            vm.unsavedProfileId != null -> vm.dismissUnsavedProfileWarning()
            detailBusy || detailRetry != null -> stopOpening()
            details.isNotEmpty() -> close()
            else -> nav = TvNav.Home
        }
    }

    // The page [load] returns, or [failed] without one. The last page asked for wins.
    fun open(failed: () -> Unit, load: suspend () -> TvDetailData?) {
        stopOpening()
        opening = scope.launch {
            val page = load()
            opening = null
            when {
                page == null -> failed()
                page.orderOwner?.current?.invoke() != false -> details = details + page
            }
        }
    }
    // What [about] holds comes with the songs. When it is slow it does not hold them back.
    suspend fun ready(work: Job) = withTimeoutOrNull(2_000) { work.join() }

    fun openAlbum(a: Album) {
        if (details.lastOrNull()?.albumId == a.id) return stopOpening()
        open({ detailRetry = { openAlbum(a) } }) {
            val about = TvAbout()
            val work = scope.launch { about.album = Engine.albumDetails(a.id) }
            Engine.albumTracksOrNull(a.id)?.let { tracks ->
                ready(work)
                TvDetailData(a.name, a.artistLine, a.artworkUrl, tracks, albumId = a.id, about = about)
            }
        }
    }
    fun openArtist(a: ArtistInfo) {
        if (details.lastOrNull()?.artistId == a.id) return stopOpening()
        open({ detailRetry = { openArtist(a) } }) {
            val about = TvAbout()
            val work = scope.launch {
                // One opened from a song or by its link comes without its picture.
                if (a.name.isBlank() || a.artworkUrl.isBlank()) {
                    launch { about.artist = Engine.artistProfile(a.id)?.artist }
                }
                about.releases = Engine.discography(a.id)
            }
            Engine.artistTopOrNull(a.id)?.let { tracks ->
                ready(work)
                TvDetailData(a.name, "", a.artworkUrl, tracks, artistId = a.id, about = about)
            }
        }
    }
    fun openPlaylist(p: Playlist): Unit = open({ detailRetry = { openPlaylist(p) } }) {
        library.load()
        Engine.playlistTracksOrNull(p.id)?.let { tracks ->
            TvDetailData(p.name, p.owner, p.artworkUrl, tracks, playlistId = p.id, orderOwner = orderOwner)
        }
    }
    // A show link has only an id. A failed fetch says so and does not open a screen.
    fun openShow(id: String) = open({
        Toast.makeText(context, context.getString(R.string.link_open_failed), Toast.LENGTH_SHORT).show()
    }) {
        Engine.podcastEpisodesOrNull(id)?.let { episodes ->
            TvDetailData(
                title = "",
                subtitle = "",
                artworkUrl = episodes.firstOrNull()?.artworkUrl.orEmpty(),
                tracks = episodes.map { it.asTrack() },
            )
        }
    }
    val playTracks = { list: List<Track>, i: Int -> player.playQueue(list, i) }

    // Offline pins report outcomes here. File jobs have their own view.
    LaunchedEffect(player) {
        player.downloadEvents.collect { event ->
            val msg = when (event) {
                is DownloadEvent.Started -> context.getString(R.string.download_started, event.trackName)
                is DownloadEvent.OfflineReady ->
                    if (event.alreadyCached) context.getString(R.string.offline_already, event.trackName)
                    else context.getString(R.string.offline_ready, event.trackName)
                is DownloadEvent.OfflineFailed ->
                    event.messageRes?.let { context.getString(it) }
                        ?: context.getString(R.string.download_failed, event.error)
            }
            Toast.makeText(context, msg, Toast.LENGTH_SHORT).show()
        }
    }

    // A failed optimistic Like toggle was reverted — surface it as a Toast on TV.
    LaunchedEffect(player) {
        player.favoriteFailures.collect {
            Toast.makeText(context, context.getString(R.string.favorite_update_failed), Toast.LENGTH_SHORT).show()
        }
    }

    Box(Modifier.fillMaxSize().background(TvPalette.Ground)) {
        val modalOpen = vm.unsavedProfileId != null
        // Below, canFocus is never set to true: that would reach the groups inside too, the
        // side menu for one, and they would take the focus in place of their entries.
        Row(
            Modifier
                .fillMaxSize()
                .focusProperties { if (modalOpen) canFocus = false }
                .padding(bottom = if (playerState.current != null) 108.dp else 0.dp),
        ) {
            TvNavRail(
                selected = nav,
                onSelect = {
                    nav = it
                    stopOpening()
                    close(details.size)
                },
            )
            Box(Modifier.weight(1f).fillMaxSize()) {
                // The page under the details keeps what it has loaded, but it is not placed:
                // focusProperties stops at its lists, and the D-pad went on to the hidden
                // cards inside them.
                Box(
                    Modifier.fillMaxSize().layout { page, room ->
                        val it = page.measure(room)
                        layout(it.width, it.height) {
                            if (details.isEmpty() && detailRetry == null) it.place(0, 0)
                        }
                    },
                ) {
                    when (nav) {
                        TvNav.Home -> TvBrowse(
                            player = player,
                            onOpenSearch = { nav = TvNav.Search },
                            onPlayTracks = playTracks,
                            onOpenAlbum = { openAlbum(it) },
                            onOpenPlaylist = { openPlaylist(it) },
                        )
                        TvNav.Search -> TvSearch(
                            onPlayTracks = playTracks,
                            onOpenAlbum = { openAlbum(it) },
                            onOpenArtist = { openArtist(it) },
                            onOpenPlaylist = { openPlaylist(it) },
                            onOpenShow = { openShow(it) },
                        )
                        TvNav.Library -> TvLibrary(
                            premium = player.premium,
                            onOpenAlbum = { openAlbum(it) },
                            onOpenArtist = { openArtist(it) },
                            onPlayTracks = playTracks,
                            onOpenPlaylist = { openPlaylist(it) },
                        )
                        TvNav.Podcasts -> TvPodcasts(player)
                        TvNav.History -> TvHistory(onPlay = { track -> player.playQueue(listOf(track), 0) })
                        TvNav.Queue -> TvQueue(player, onSongDetails = { songShown = it })
                        TvNav.Settings -> TvSettingsScreen(
                            vm = vm,
                            player = player,
                        )
                    }
                }

                if (detailRetry != null) {
                    Box(Modifier.fillMaxSize().background(TvPalette.Ground).focusGroup()) {
                        TvLoadError(onRetry = { detailRetry?.invoke() })
                    }
                } else details.lastOrNull()?.let { d ->
                    // An album opened by its link comes without its name, artist and cover.
                    val title = d.title.ifBlank { d.about.album?.name ?: d.about.artist?.name.orEmpty() }
                    val artwork = d.artworkUrl.ifBlank {
                        d.about.artist?.artworkUrl.orEmpty().ifBlank { d.tracks.firstOrNull()?.artworkUrl.orEmpty() }
                    }
                    Box(Modifier.fillMaxSize().focusGroup()) { places.SaveableStateProvider(d.key) {
                        TvDetail(
                            albumId = d.albumId,
                            title = title,
                            subtitle = d.subtitle.ifBlank {
                                d.about.album?.artists.orEmpty().joinToString(", ") { it.name }
                            },
                            artworkUrl = artwork,
                            tracks = d.tracks,
                            about = d.about,
                            onOpenAlbum = { openAlbum(it) },
                            onOpenArtist = { openArtist(ArtistInfo(it.id, it.name, "", 0)) },
                            onSongDetails = { songShown = it },
                            premium = player.premium,
                            onBack = { close() },
                            onPlayAll = { player.playQueue(d.tracks, 0) },
                            onPlay = { i -> player.playQueue(d.tracks, i) },
                            // Radio: seed from the artist when known, else the first track.
                            onRadio = d.artistId?.let { id -> ({ player.startArtistRadio(id) }) }
                                ?: d.tracks.firstOrNull()?.let { t -> ({ player.startTrackRadio(t) }) },
                            // Batch download only for album/playlist detail origins.
                            savedSource = d.albumId?.let { ShelfSource("album", it, title, artwork) }
                                ?: d.playlistId?.let { ShelfSource("playlist", it, d.title, d.artworkUrl) },
                            onDownload = d.albumId?.let { id -> ({ exports?.open(FileSource("album", id, title)); Unit }) }
                                ?: d.playlistId?.let { id -> ({ exports?.open(FileSource("playlist", id, d.title)); Unit }) },
                            playlistId = d.playlistId?.takeIf { d.orderOwner === orderOwner && !detailBusy },
                            visible = { details.lastOrNull() === d && opening == null },
                            replace = { updated, verified ->
                                if (details.lastOrNull() === d) {
                                    if (updated == null) close()
                                    else details = details.dropLast(1) + d.copy(
                                        tracks = updated, page = Any(), orderOwner = orderOwner?.takeIf { verified },
                                    )
                                }
                            },
                            onRemoveFromPlaylist = if (d.playlistId != null && d.orderOwner === orderOwner && !detailBusy && !library.loading && library.rows?.editable(d.playlistId) == true) {
                                { track ->
                                    scope.launch {
                                        if (details.lastOrNull() !== d || opening != null || orderOwner?.current?.invoke() != true) return@launch
                                        val pid = d.playlistId
                                        if (!Engine.removeLibraryTrack(library.listener, pid, track.id)) return@launch
                                        // Another page can cover it by now.
                                        if (details.none { it === d }) return@launch
                                        library.playlistChanged()
                                        val left = d.copy(tracks = d.tracks.filterNot { it.id == track.id })
                                        details = details.map { if (it === d) left else it }
                                    }
                                }
                            } else {
                                null
                            },
                        )
                    } }
                }
                if (detailBusy) {
                    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                        CircularProgressIndicator(color = TvPalette.Purple)
                    }
                }
            }
        }

        playerState.current?.let { cur ->
            // A connected device with a queue of its own takes only previous and next.
            val episodeSkip = cur.isEpisode && !playerState.ownMusic
            TvNowPlayingBar(
                track = cur,
                isPlaying = playerState.isPlaying,
                errored = playerState.state == Engine.ERROR,
                positionMs = playerState.positionMs,
                durationMs = playerState.durationMs,
                onPlayPause = { player.togglePause() },
                episodeSkip = episodeSkip,
                episodeSeekEnabled = playerState.connectedDevice.isBlank() && playerState.durationMs > 0,
                onNext = {
                    if (episodeSkip) player.seek((player.state.value.positionMs + 30_000).coerceAtMost(playerState.durationMs))
                    else player.next()
                },
                onPrev = {
                    if (episodeSkip) player.seek((player.state.value.positionMs - 15_000).coerceAtLeast(0))
                    else player.prev()
                },
                onDetails = { songShown = cur },
                speed = playerState.episodeSpeed.takeIf { playerState.hasEpisodeSpeed },
                onSpeed = { player.setEpisodeSpeed(nextEpisodeSpeed(playerState.episodeSpeed)) },
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .focusProperties { if (modalOpen) canFocus = false },
            )
        }

        songShown?.let { song ->
            TvSongDetails(
                song,
                onAlbum = { songShown = null; openAlbum(it) },
                onArtist = { songShown = null; openArtist(ArtistInfo(it.id, it.name, "", 0)) },
                onDismiss = { songShown = null },
            )
        }

        if (modalOpen) {
            val retryFocus = remember { FocusRequester() }
            LaunchedEffect(vm.unsavedProfileId) { runCatching { retryFocus.requestFocus() } }
            Box(
                Modifier
                    .fillMaxSize()
                    .background(Color.Black.copy(alpha = 0.72f))
                    .focusGroup(),
                contentAlignment = Alignment.Center,
            ) {
                Column(
                    Modifier
                        .width(560.dp)
                        .clip(RoundedCornerShape(18.dp))
                        .background(TvPalette.CardIdle)
                        .padding(32.dp),
                    verticalArrangement = Arrangement.spacedBy(16.dp),
                ) {
                    Text(
                        stringResource(R.string.profile_not_saved_title),
                        style = MaterialTheme.typography.headlineSmall,
                        fontWeight = FontWeight.Bold,
                        color = Color.White,
                    )
                    Text(
                        stringResource(R.string.profile_not_saved_body),
                        style = MaterialTheme.typography.bodyLarge,
                        color = TvPalette.TextDim,
                    )
                    Row(horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                        TvPill(
                            stringResource(R.string.action_retry),
                            onClick = vm::retrySaveProfile,
                            focusRequester = retryFocus,
                        )
                        TvPill(
                            stringResource(R.string.action_close),
                            onClick = vm::dismissUnsavedProfileWarning,
                        )
                    }
                }
            }
        }
    }
}

/** Shared inline error + retry used by the data-loading screens. */
@Composable
private fun TvLoadError(onRetry: () -> Unit) {
    Column(
        Modifier.fillMaxSize(),
        verticalArrangement = Arrangement.spacedBy(16.dp, Alignment.CenterVertically),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Text(stringResource(R.string.tv_load_error), color = TvPalette.TextDim, style = MaterialTheme.typography.titleMedium)
        TvPill(stringResource(R.string.action_retry), onClick = onRetry)
    }
}

@Composable
private fun TvBrowse(
    player: PlayerController,
    onOpenSearch: () -> Unit,
    onPlayTracks: (List<Track>, Int) -> Unit,
    onOpenAlbum: (Album) -> Unit,
    onOpenPlaylist: (Playlist) -> Unit,
) {
    var home by remember { mutableStateOf<HomeData?>(null) }
    var charts by remember { mutableStateOf<SearchResults?>(null) }
    val mixes = rememberFlowBrowser(player)
    MixDialogs(mixes)
    var failed by remember { mutableStateOf(false) }
    var reload by remember { mutableStateOf(0) }
    var saved by remember { mutableStateOf<fr.cyclooo.opendeezer.engine.SavedSession?>(null) }
    var resumeError by remember { mutableStateOf<Int?>(null) }
    val owner = LocalPlaylistListener.current // null while the profile changes
    val playFocus = remember { FocusRequester() }

    LaunchedEffect(reload) {
        saved = Engine.savedSession()
        resumeError = null
        failed = false
        // The engine reports failures as error payloads (the calls never throw),
        // so use the null-on-error variants; the hero/shelves need home data.
        // Odmobile.Home() additionally swallows the underlying Charts error and
        // returns an empty payload with no "error" key, so an all-empty home is
        // also a failure: global charts are never legitimately empty for a
        // logged-in account.
        val h = Engine.homeOrNull()
        if (h == null || (h.topTracks.isEmpty() && h.topAlbums.isEmpty() && h.playlists.isEmpty())) {
            failed = true
        } else {
            home = h
            charts = Engine.chartsOrNull()
        }
    }

    if (failed && home == null) { TvLoadError { reload++ }; return }
    val h = home
    if (h == null) {
        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            CircularProgressIndicator()
        }
        return
    }

    LaunchedEffect(h.topTracks.isNotEmpty()) {
        if (h.topTracks.isNotEmpty()) runCatching { playFocus.requestFocus() }
    }

    // The focused button goes away with the row: move the focus to Play.
    fun hideResume() {
        runCatching { playFocus.requestFocus() }
        saved = null
    }

    LazyColumn(
        Modifier.fillMaxSize(),
        contentPadding = PaddingValues(start = 40.dp, end = 40.dp, top = 40.dp, bottom = 40.dp),
        verticalArrangement = Arrangement.spacedBy(30.dp),
    ) {
        saved?.let { session ->
            val trackName = session.tracks.getOrNull(session.index)?.name.orEmpty()
            item {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Row(horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                        TvPill(
                            if (trackName.isNotBlank()) stringResource(R.string.resume_named, trackName)
                            else stringResource(R.string.action_resume),
                            onClick = {
                                resumeError = null
                                owner?.takeIf { it.current() }?.let {
                                    player.resumeSavedSession(it.key) { ok ->
                                        if (ok) hideResume() else resumeError = R.string.resume_failed
                                    }
                                }
                            },
                            modifier = Modifier.weight(1f, fill = false),
                            leadingIcon = Icons.Filled.PlayArrow,
                        )
                        TvPill(
                            stringResource(R.string.cd_dismiss),
                            onClick = {
                                owner?.takeIf { it.current() }?.let {
                                    player.dismissSavedSession(it.key) { ok ->
                                        if (ok) hideResume() else resumeError = R.string.resume_dismiss_failed
                                    }
                                }
                            },
                            leadingIcon = Icons.Filled.Close,
                        )
                    }
                    resumeError?.let { Text(stringResource(it), color = TvPalette.TextDim) }
                }
            }
        }
        h.topTracks.firstOrNull()?.let { feat ->
            item {
                TvHero(
                    title = feat.name,
                    subtitle = feat.artistLine,
                    artworkUrl = feat.artworkUrl,
                    onPlay = { onPlayTracks(h.topTracks, 0) },
                    onSearch = onOpenSearch,
                    playFocus = playFocus,
                    playIcon = Icons.Filled.PlayArrow,
                )
            }
        }
        item {
            Column(Modifier.fillMaxWidth().padding(horizontal = 20.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                MixProgress(mixes)
                RecommendationButton(tv = true)
                val mix = mixes.page
                if (mix != null) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(18.dp)) {
                        TvPill(stringResource(R.string.mix_new), onClick = { mixes.open(mix) }, enabled = mixes.enabled)
                        if (mix.choices.isNotEmpty()) MixPicker(mixes, mix)
                    }
                } else if (!mixes.loading) {
                    TvPill(stringResource(R.string.action_retry), onClick = { mixes.open() })
                }
            }
        }
        mixes.page?.let { mix ->
            item {
                TvRow(mix.title.ifBlank { stringResource(R.string.tv_flow_mix) }, mix.rows) { i, t ->
                    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        TvCard(t.name, t.artistLine, t.artworkUrl, onClick = { mixes.play(mix, i) })
                        TvPill(stringResource(R.string.mix_feedback), onClick = { mixes.propose(mix, track = t) }, enabled = mixes.controlsEnabled)
                    }
                }
            }
        }
        item {
            TvRow(stringResource(R.string.tv_made_for_you), h.topTracks) { i, t ->
                TvCard(t.name, t.artistLine, t.artworkUrl, onClick = { onPlayTracks(h.topTracks, i) })
            }
        }
        charts?.let { c ->
            item {
                TvRow(stringResource(R.string.charts_title), c.tracks) { i, t ->
                    TvCard(t.name, t.artistLine, t.artworkUrl, onClick = { onPlayTracks(c.tracks, i) })
                }
            }
        }
        item {
            TvRow(stringResource(R.string.section_albums), h.topAlbums) { _, a ->
                TvCard(a.name, a.artistLine, a.artworkUrl, onClick = { onOpenAlbum(a) })
            }
        }
        item {
            TvRow(stringResource(R.string.section_playlists), h.playlists) { _, p ->
                TvCard(p.name, p.owner, p.artworkUrl, onClick = { onOpenPlaylist(p) })
            }
        }
    }
}

@Composable
private fun TvSearch(
    onPlayTracks: (List<Track>, Int) -> Unit,
    onOpenAlbum: (Album) -> Unit,
    onOpenArtist: (ArtistInfo) -> Unit,
    onOpenPlaylist: (Playlist) -> Unit,
    onOpenShow: (String) -> Unit,
) {
    val library = rememberLibrary()
    var query by remember { mutableStateOf("") }
    var results by remember { mutableStateOf<SearchResults?>(null) }
    var searching by remember { mutableStateOf(false) }
    var searchFailed by remember { mutableStateOf(false) }
    var searchGeneration by remember { mutableStateOf(0) }
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    val fieldFocus = remember { FocusRequester() }
    LaunchedEffect(Unit) { runCatching { fieldFocus.requestFocus() } }

    fun linkMissed() {
        Toast.makeText(context, context.getString(R.string.link_open_failed), Toast.LENGTH_SHORT).show()
    }

    val runSearch = {
        val q = query.trim()
        if (q.isNotEmpty()) {
            searchGeneration += 1
            val generation = searchGeneration
            searching = true
            searchFailed = false
            scope.launch {
                if (Engine.looksLikeLink(q)) {
                    val link = Engine.resolveLink(q)
                    if (generation != searchGeneration) return@launch
                    searching = false
                    if (link == null) {
                        linkMissed()
                        return@launch
                    }
                    when (link.kind) {
                        "track" -> onPlayTracks(
                            listOf(Track(link.id, "", 0, emptyList(), "", "", "", false)),
                            0,
                        )
                        "episode" -> onPlayTracks(
                            listOf(Track(link.id, "", 0, emptyList(), "", "", "", false, isEpisode = true)),
                            0,
                        )
                        "album" -> onOpenAlbum(Album(link.id, "", "", ""))
                        "playlist" -> onOpenPlaylist(Playlist(link.id, "", "", 0, ""))
                        "artist" -> onOpenArtist(ArtistInfo(link.id, "", "", 0))
                        "show" -> onOpenShow(link.id)
                        else -> linkMissed()
                    }
                    return@launch
                }
                val searchResults = Engine.searchOrNull(q)
                if (generation == searchGeneration) {
                    results = searchResults
                    searchFailed = searchResults == null
                    searching = false
                }
            }
        }
    }

    Column(
        Modifier.fillMaxSize().padding(48.dp),
        verticalArrangement = Arrangement.spacedBy(28.dp),
    ) {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            androidx.compose.material3.OutlinedTextField(
                value = query,
                onValueChange = { value ->
                    query = value
                    // An explicit TV search may still be running in the Go
                    // engine. Editing invalidates that response so results for
                    // the previous text never appear under the new query.
                    searchGeneration += 1
                    searching = false
                    searchFailed = false
                    results = null
                },
                singleLine = true,
                label = { Text(stringResource(R.string.tv_search_hint)) },
                leadingIcon = { Icon(Icons.Filled.Search, contentDescription = null, tint = TvPalette.Accent) },
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                keyboardActions = KeyboardActions(onSearch = { runSearch() }),
                modifier = Modifier.weight(1f).focusRequester(fieldFocus),
            )
            TvPill(stringResource(R.string.search_title), onClick = runSearch, leadingIcon = Icons.Filled.Search)
        }

        when {
            searching -> Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                CircularProgressIndicator()
            }
            searchFailed -> Column(
                Modifier.fillMaxWidth(),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(16.dp),
            ) {
                Text(stringResource(R.string.tv_load_error), color = TvPalette.TextDim)
                TvPill(stringResource(R.string.action_retry), onClick = runSearch)
            }
            results?.isEmpty == true -> Text(
                stringResource(R.string.search_no_results),
                color = TvPalette.TextDim,
                style = MaterialTheme.typography.titleMedium,
            )
            results == null -> Text(
                stringResource(R.string.search_empty_prompt),
                color = TvPalette.TextDim,
                style = MaterialTheme.typography.titleMedium,
            )
            else -> results?.let { r ->
                LazyColumn(verticalArrangement = Arrangement.spacedBy(30.dp)) {
                    if (library.unavailable) item { LibraryRetry() }
                    if (r.tracks.isNotEmpty()) item {
                        TvRow(stringResource(R.string.section_tracks), r.tracks) { i, t ->
                            TvCard(t.name, t.artistLine, t.artworkUrl, onClick = { onPlayTracks(r.tracks, i) })
                        }
                    }
                    if (r.albums.isNotEmpty()) item {
                        TvRow(stringResource(R.string.section_albums), r.albums) { _, a ->
                            TvLibraryCard("album", a.id) {
                                TvCard(a.name, a.artistLine, a.artworkUrl, onClick = { onOpenAlbum(a) })
                            }
                        }
                    }
                    if (r.artists.isNotEmpty()) item {
                        TvRow(stringResource(R.string.section_artists), r.artists) { _, a ->
                            TvLibraryCard("artist", a.id) {
                                TvCard(
                                    a.name,
                                    if (a.nbFans > 0) {
                                        pluralStringResource(R.plurals.n_fans, a.nbFans, a.nbFans)
                                    } else {
                                        ""
                                    },
                                    a.artworkUrl,
                                    onClick = { onOpenArtist(a) },
                                )
                            }
                        }
                    }
                    if (r.playlists.isNotEmpty()) item {
                        TvRow(stringResource(R.string.section_playlists), r.playlists) { _, p ->
                            TvLibraryCard("playlist", p.id) {
                                TvCard(p.name, p.owner, p.artworkUrl, onClick = { onOpenPlaylist(p) })
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun TvLibraryCard(kind: String, id: String, open: @Composable () -> Unit) {
    val library = LocalLibrary.current
    Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(14.dp)) {
        open()
        val saved = library.saved(kind, id)
        if (saved != null) {
            // Keep the action in the focus tree while the change is confirmed.
            TvPill(
                label = stringResource(libraryLabel(kind, saved)),
                onClick = { library.toggle(kind, id, saved) },
            )
        }
    }
}

@Composable
private fun LibraryRetry(alsoRetry: () -> Unit = {}) {
    val library = LocalLibrary.current
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(20.dp)) {
        Text(stringResource(R.string.tv_load_error), color = TvPalette.TextDim, modifier = Modifier.weight(1f))
        TvPill(stringResource(R.string.action_retry), onClick = { library.load(retry = true); alsoRetry() })
    }
}

@Composable
private fun TvLibrary(
    premium: Boolean,
    onPlayTracks: (List<Track>, Int) -> Unit,
    onOpenPlaylist: (Playlist) -> Unit,
    onOpenAlbum: (Album) -> Unit,
    onOpenArtist: (ArtistInfo) -> Unit,
) {
    val library = rememberLibrary()
    val exports = LocalFileTransfers.current
    val rows = library.rows
    var liked by remember { mutableStateOf<List<Track>?>(null) }
    var loadingLikes by remember { mutableStateOf(true) }
    var reload by remember { mutableStateOf(0) }

    LaunchedEffect(reload) {
        loadingLikes = true
        liked = Engine.favoritesOrNull()
        loadingLikes = false
    }
    val likedList = liked.orEmpty()
    val shelf = LocalShelf.current
    val likedTitle = stringResource(R.string.tv_liked_songs)
    LazyColumn(
        Modifier.fillMaxSize(),
        contentPadding = PaddingValues(start = 40.dp, end = 40.dp, top = 40.dp, bottom = 40.dp),
        verticalArrangement = Arrangement.spacedBy(30.dp),
    ) {
        item {
            Text(stringResource(R.string.tv_your_library), style = MaterialTheme.typography.headlineMedium, fontWeight = FontWeight.Black, color = Color.White)
        }
        if (exports != null) item {
            TvPill(stringResource(R.string.settings_downloads), onClick = { exports.open() }, leadingIcon = Icons.Filled.Download)
        }
        if (shelf != null) item {
            TvPill(stringResource(R.string.shelf_title), onClick = { shelf.show(null) })
        }
        if (library.listener.isNotBlank()) item {
            TvPill(stringResource(R.string.playlist_new), onClick = { library.openForm() })
        }
        if (library.loading || loadingLikes) item { CircularProgressIndicator(color = TvPalette.Purple) }
        if (library.unavailable || !loadingLikes && liked == null) item {
            LibraryRetry { reload++ }
        }
        if (shelf != null && premium) item {
            TvPill(stringResource(R.string.shelf_save_liked),
                enabled = !loadingLikes && liked != null,
                onClick = { shelf.show(ShelfSource("liked", "", likedTitle)) })
        }
        item {
            TvRow(likedTitle, likedList) { i, t ->
                TvCard(t.name, t.artistLine, t.artworkUrl, onClick = { onPlayTracks(likedList, i) })
            }
        }
        item {
            TvRow(stringResource(R.string.section_albums), rows?.albums.orEmpty()) { _, a ->
                TvLibraryCard("album", a.id) {
                    TvCard(a.name, a.artistLine, a.artworkUrl, onClick = { onOpenAlbum(a) })
                }
            }
        }
        item {
            TvRow(stringResource(R.string.section_artists), rows?.artists.orEmpty()) { _, a ->
                TvLibraryCard("artist", a.id) {
                    TvCard(a.name, "", a.artworkUrl, onClick = { onOpenArtist(a) })
                }
            }
        }
        item {
            TvRow(stringResource(R.string.tv_your_playlists), rows?.playlists.orEmpty()) { _, p ->
                if (library.owns(p)) {
                    Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(14.dp)) {
                        TvCard(p.name, p.owner, p.artworkUrl, onClick = { onOpenPlaylist(p) })
                        TvPill(stringResource(R.string.playlist_edit), onClick = { library.openForm(p) })
                    }
                } else {
                    TvLibraryCard("playlist", p.id) {
                        TvCard(p.name, p.owner, p.artworkUrl, onClick = { onOpenPlaylist(p) })
                    }
                }
            }
        }
        if (!library.loading && !loadingLikes && liked != null && rows?.incomplete == false &&
            likedList.isEmpty() && rows.albums.orEmpty().isEmpty() && rows.artists.orEmpty().isEmpty() &&
            rows.playlists.orEmpty().isEmpty()
        ) {
            item { Text(stringResource(R.string.tv_nothing_saved), color = TvPalette.TextDim, style = MaterialTheme.typography.titleMedium) }
        }
    }
}

@Composable
private fun TvHistory(onPlay: (Track) -> Unit) {
    var recent by remember { mutableStateOf<List<HistoryEntry>?>(null) }
    var stats by remember { mutableStateOf(HistoryStats.EMPTY) }

    LaunchedEffect(Unit) {
        stats = Engine.historyStats(30)
        recent = Engine.historyRecent(50)
    }

    val recentList = recent
    if (recentList == null) {
        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            CircularProgressIndicator()
        }
        return
    }

    LazyColumn(
        Modifier.fillMaxSize(),
        contentPadding = PaddingValues(start = 40.dp, end = 40.dp, top = 40.dp, bottom = 40.dp),
        verticalArrangement = Arrangement.spacedBy(30.dp),
    ) {
        item {
            Text(
                stringResource(R.string.history_title),
                style = MaterialTheme.typography.headlineMedium,
                fontWeight = FontWeight.Black,
                color = Color.White,
            )
        }
        if (stats.totalSeconds > 0) {
            item {
                val minutes = stats.totalSeconds / 60
                val h = minutes / 60
                val m = minutes % 60
                val dur = if (h > 0) stringResource(R.string.dur_hm, h, m) else stringResource(R.string.dur_m, m)
                Text(
                    stringResource(R.string.history_stats_section) + " · " + stringResource(R.string.history_total, dur),
                    style = MaterialTheme.typography.titleMedium,
                    color = TvPalette.TextDim,
                )
            }
        }
        if (stats.topTracks.isNotEmpty()) {
            item {
                TvRow(stringResource(R.string.section_top_tracks), stats.topTracks) { _, t ->
                    val track = t.asHistoryTrack()
                    TvCard(track.name, track.artistLine, track.artworkUrl, onClick = { onPlay(track) })
                }
            }
        }
        if (stats.topArtists.isNotEmpty()) {
            item {
                TvRow(stringResource(R.string.history_top_artists), stats.topArtists) { _, a ->
                    TvCard(a.artist, "", "", onClick = {})
                }
            }
        }
        item {
            TvRow(stringResource(R.string.history_title), recentList) { _, e ->
                val track = e.asHistoryTrack()
                TvCard(track.name, track.artistLine, track.artworkUrl, onClick = { onPlay(track) })
            }
        }
        if (recentList.isEmpty() && stats.topTracks.isEmpty()) {
            item { Text(stringResource(R.string.history_empty), color = TvPalette.TextDim, style = MaterialTheme.typography.titleMedium) }
        }
    }
}

// History carries only id/title/artist; synthesise a minimal Track and let the
// engine resolve the full stream on play (durationMs unknown = 0). B14: episode
// rows (kind=="episode") route replay to the podcast play path.
private fun HistoryEntry.asHistoryTrack(): Track = Track(
    id = trackId, name = title, durationMs = 0L, artists = emptyList(),
    artistLine = artist, albumName = album, artworkUrl = "", explicit = false,
    isEpisode = kind == "episode",
)

private fun TrackStat.asHistoryTrack(): Track = Track(
    id = trackId, name = title, durationMs = 0L, artists = emptyList(),
    artistLine = artist, albumName = "", artworkUrl = "", explicit = false,
)

/** A button of the header that takes the focus shows all of the header, its title too. */
@OptIn(ExperimentalFoundationApi::class)
private class WholeHeader : BringIntoViewResponder {
    var size = Size.Zero
    override fun calculateRectForParent(localRect: Rect) = size.toRect()
    override suspend fun bringChildIntoView(localRect: () -> Rect?) = Unit
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun TvDetail(
    albumId: String?,
    title: String,
    subtitle: String,
    artworkUrl: String,
    tracks: List<Track>,
    premium: Boolean,
    about: TvAbout,
    onOpenAlbum: (Album) -> Unit,
    onOpenArtist: (Artist) -> Unit,
    onSongDetails: (Track) -> Unit,
    onBack: () -> Unit,
    onPlayAll: () -> Unit,
    onPlay: (Int) -> Unit,
    onRadio: (() -> Unit)? = null,
    savedSource: ShelfSource? = null,
    onDownload: (() -> Unit)? = null,
    playlistId: String?,
    visible: () -> Boolean,
    replace: (List<Track>?, Boolean) -> Unit,
    onRemoveFromPlaylist: ((Track) -> Unit)? = null,
) {
    val library = LocalLibrary.current
    val shelf = LocalShelf.current
    // The first button takes the focus, or the line that led to the page this one comes back from.
    val start = remember { FocusRequester() }
    val back = remember { FocusRequester() }
    var left by rememberSaveable { mutableStateOf("") }
    val header = remember { WholeHeader() }
    fun Modifier.returnsTo(line: String) = if (line == left) focusRequester(back) else this
    LaunchedEffect(Unit) {
        withFrameNanos { } // the page before this one gives the focus up first, to the side menu
        if (left.isEmpty() || runCatching { back.requestFocus() }.isFailure) runCatching { start.requestFocus() }
    }

    Column(Modifier.fillMaxSize().background(TvPalette.Ground).padding(start = 32.dp, end = 32.dp, top = 24.dp)) {
        val move = playlistMoveAction(playlistId, tracks, visible, replace, tv = true)
        // The header scrolls with the songs: together with the bar it leaves them little room.
        LazyColumn(
            contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 24.dp, bottom = 48.dp),
            verticalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            item(key = "header") {
                Row(
                    Modifier
                        .onSizeChanged { header.size = it.toSize() }
                        .bringIntoViewResponder(header)
                        .padding(bottom = 22.dp),
                    horizontalArrangement = Arrangement.spacedBy(24.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Box(Modifier.size(180.dp).clip(RoundedCornerShape(16.dp))) {
                        Artwork(artworkUrl, Modifier.fillMaxSize(), corner = 16)
                    }
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Text(title, style = MaterialTheme.typography.headlineMedium, fontWeight = FontWeight.Bold, color = Color.White, maxLines = 2, overflow = TextOverflow.Ellipsis)
                        if (subtitle.isNotBlank()) {
                            Text(subtitle, style = MaterialTheme.typography.titleMedium, color = TvPalette.TextDim)
                        }
                        val album = about.album
                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Text(
                                when {
                                    tracks.isEmpty() -> stringResource(R.string.tracklist_empty)
                                    album != null -> albumKind(album) + " · " + albumLength(tracks)
                                    albumId != null -> albumLength(tracks)
                                    else -> pluralStringResource(R.plurals.n_tracks, tracks.size, tracks.size)
                                },
                                style = MaterialTheme.typography.bodyMedium,
                                color = TvPalette.TextDim,
                            )
                            val notes = album?.let(::albumNotes).orEmpty()
                            if (notes.isNotEmpty()) {
                                Text(
                                    notes.joinToString(" · "),
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = TvPalette.TextDim,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                        // Keys: the artists come later than the rest when Deezer is slow.
                        androidx.compose.foundation.lazy.LazyRow(horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                            if (tracks.isNotEmpty()) item(key = "play") {
                                TvPill(stringResource(R.string.action_play_all), onClick = onPlayAll, focusRequester = start, leadingIcon = Icons.Filled.PlayArrow)
                            }
                            if (onRadio != null) item(key = "radio") {
                                TvPill(stringResource(R.string.action_start_radio), onClick = onRadio, leadingIcon = Icons.Filled.Radio)
                            }
                            // Downloads are premium-only, so only show the pill for premium.
                            if (onDownload != null && premium) item(key = "download") {
                                TvPill(stringResource(R.string.action_download), onClick = onDownload, leadingIcon = Icons.Filled.Download)
                            }
                            if (albumId != null) item(key = "add") {
                                TvPill(stringResource(R.string.playlist_add), onClick = {
                                    library.startAddition(PlaylistAddition.album(library.listener, albumId))
                                })
                            }
                            for (artist in album?.artists.orEmpty().withPage().distinctBy { it.id }.take(3)) {
                                item(key = "artist ${artist.id}") {
                                    TvPill(
                                        artist.name,
                                        onClick = { left = "artist ${artist.id}"; onOpenArtist(artist) },
                                        modifier = Modifier.returnsTo("artist ${artist.id}"),
                                        leadingIcon = Icons.Filled.Person,
                                        description = stringResource(R.string.action_go_to_artist),
                                    )
                                }
                            }
                            if (savedSource != null && shelf != null && premium) item(key = "shelf") {
                                TvPill(stringResource(R.string.shelf_prepare), onClick = { shelf.show(savedSource) })
                            }
                            item(key = "back") {
                                TvPill(stringResource(R.string.action_back), onClick = onBack, focusRequester = start.takeIf { tracks.isEmpty() })
                            }
                        }
                    }
                }
            }
            // Before the songs: there are up to 50, too many for the way down with a D-pad.
            for ((type, name) in RELEASES) {
                val group = about.releases.ofType(type)
                if (group.isNotEmpty()) item(key = type) {
                    TvRow(stringResource(name), group) { _, release ->
                        val line = "release ${release.album.id}"
                        TvCard(
                            release.album.name,
                            release.releaseDate.take(4),
                            release.album.artworkUrl,
                            onClick = { left = line; onOpenAlbum(release.album) },
                            modifier = Modifier.returnsTo(line),
                        )
                    }
                }
            }
            if (about.releases.isNotEmpty() && tracks.isNotEmpty()) item(key = "songs") {
                Text(
                    stringResource(R.string.section_top_tracks),
                    style = MaterialTheme.typography.titleLarge,
                    fontWeight = FontWeight.Bold,
                    color = Color.White,
                    modifier = Modifier.padding(start = 20.dp, bottom = 6.dp),
                )
            }
            itemsIndexed(tracks) { i, t ->
                TvTrackRow(
                    t,
                    onClick = { onPlay(i) },
                    modifier = Modifier.returnsTo("song $i"),
                    onDetails = { left = "song $i"; onSongDetails(t) },
                    onMoveSong = move?.let { open -> { open(i) } },
                    onRemoveFromPlaylist = onRemoveFromPlaylist?.let { remove -> { remove(t) } },
                )
            }
        }
    }
}

private val RELEASES = listOf(
    "album" to R.string.section_albums,
    "ep" to R.string.section_eps,
    "single" to R.string.section_singles,
    "compile" to R.string.section_compilations,
)

@Composable
internal fun TvTrackRow(
    track: Track,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    onDetails: (() -> Unit)? = null,
    onMoveSong: (() -> Unit)? = null,
    onRemoveFromPlaylist: (() -> Unit)? = null,
) {
    val exports = LocalFileTransfers.current
    val library = LocalLibrary.current
    var focused by remember { mutableStateOf(false) }
    val bg = if (focused) TvPalette.Purple.copy(alpha = 0.18f) else Color.Transparent
    Row(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(10.dp))
            .background(bg)
            .padding(horizontal = 14.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        // Only the song itself plays. The D-pad cannot reach a button inside something that
        // has the focus, so the buttons are beside it.
        Row(
            modifier
                .weight(1f)
                .onFocusChanged { focused = it.isFocused }
                // The whole row shows the focus.
                .clickable(interactionSource = null, indication = null, onClick = onClick),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            Box(Modifier.size(48.dp).clip(RoundedCornerShape(8.dp))) {
                Artwork(track.artworkUrl, Modifier.fillMaxSize(), corner = 8)
            }
            Column(Modifier.weight(1f)) {
                Text(
                    track.name,
                    style = MaterialTheme.typography.bodyLarge,
                    color = Color.White,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    track.artistLine,
                    style = MaterialTheme.typography.bodySmall,
                    color = TvPalette.TextDim,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            if (focused) Icon(Icons.Filled.PlayArrow, contentDescription = stringResource(R.string.action_play), tint = TvPalette.Accent)
        }
        if (exports != null && !track.isEpisode && exports.premium) {
            TvPill("", onClick = { exports.track(track) }, leadingIcon = Icons.Filled.Download, description = stringResource(R.string.action_download))
        }
        if (!track.isEpisode && library.listener.isNotBlank()) {
            TvPill(
                "",
                onClick = { library.startAddition(PlaylistAddition.music(library.listener, listOf(track))) },
                leadingIcon = Icons.AutoMirrored.Filled.PlaylistAdd,
                description = stringResource(R.string.playlist_add),
            )
        }
        if (onDetails != null && !track.isEpisode) {
            TvPill("", onClick = onDetails, leadingIcon = Icons.Filled.Info, description = stringResource(R.string.song_details))
        }
        if (onMoveSong != null) {
            TvPill("", onClick = onMoveSong, leadingIcon = Icons.Filled.SwapVert, description = stringResource(R.string.playlist_move_menu))
        }
        if (onRemoveFromPlaylist != null) {
            TvPill("", onClick = onRemoveFromPlaylist, leadingIcon = Icons.Filled.Delete, description = stringResource(R.string.action_remove_from_playlist))
        }
    }
}

@Composable
internal fun TvNowPlayingBar(
    track: Track,
    isPlaying: Boolean,
    positionMs: Long,
    durationMs: Long,
    onPlayPause: () -> Unit,
    onNext: () -> Unit,
    onPrev: () -> Unit,
    // An episode has 15 s back and 30 s forward in place of previous and next.
    episodeSkip: Boolean = false,
    episodeSeekEnabled: Boolean = false,
    onDetails: (() -> Unit)? = null,
    // The speed of an episode, or null for a song. Each press takes the next one.
    speed: Double? = null,
    onSpeed: () -> Unit = {},
    modifier: Modifier = Modifier,
    errored: Boolean = false,
) {
    Column(
        modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(topStart = 20.dp, topEnd = 20.dp))
            .background(TvPalette.CardIdle),
    ) {
        LeftToRight {
            LinearProgressIndicator(
                progress = { if (durationMs > 0) (positionMs.toFloat() / durationMs).coerceIn(0f, 1f) else 0f },
                modifier = Modifier.fillMaxWidth().height(3.dp),
                color = TvPalette.Purple,
                trackColor = Color.White.copy(alpha = 0.12f),
            )
        }
        Row(
            Modifier.fillMaxWidth().height(92.dp).padding(horizontal = 48.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            Box(Modifier.size(60.dp).clip(RoundedCornerShape(10.dp))) {
                Artwork(track.artworkUrl, Modifier.fillMaxSize(), corner = 10)
            }
            Column(Modifier.weight(1f)) {
                Text(track.name, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold, color = Color.White, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Text(
                    if (errored) stringResource(R.string.play_failed) else track.artistLine,
                    style = MaterialTheme.typography.bodyMedium,
                    color = if (errored) Color(0xFFFFB4AB) else TvPalette.TextDim,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            LeftToRight {
                Row(horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                    if (episodeSkip) {
                        TvPill(stringResource(R.string.pod_back), onClick = onPrev, enabled = episodeSeekEnabled)
                    } else {
                        TvPill("", onClick = onPrev, leadingIcon = Icons.Filled.SkipPrevious, description = stringResource(R.string.action_previous))
                    }
                    TvPill(
                        "",
                        onClick = onPlayPause,
                        leadingIcon = if (isPlaying) Icons.Filled.Pause else Icons.Filled.PlayArrow,
                        description = stringResource(if (isPlaying) R.string.action_pause else R.string.action_play),
                    )
                    if (episodeSkip) {
                        TvPill(stringResource(R.string.pod_forward), onClick = onNext, enabled = episodeSeekEnabled)
                    } else {
                        TvPill("", onClick = onNext, leadingIcon = Icons.Filled.SkipNext, description = stringResource(R.string.action_next))
                    }
                }
            }
            if (speed != null) {
                val label = stringResource(R.string.playback_speed)
                TvPill(speedText(speed), onClick = onSpeed, modifier = Modifier.semantics { contentDescription = label })
            }
            if (onDetails != null && !track.isEpisode) {
                TvPill("", onClick = onDetails, leadingIcon = Icons.Filled.Info, description = stringResource(R.string.song_details))
            }
        }
    }
}

/**
 * The 10-foot queue editor. D-pad reorder is impractical, so each row exposes
 * move up/down, remove and (premium) download-for-offline as focusable pills;
 * "Clear" empties the queue. All edits route through the engine edit exports, so
 * the poll re-adopts and the list stays in lockstep with playback.
 */
@Composable
private fun TvQueue(player: PlayerController, onSongDetails: (Track) -> Unit) {
    val library = LocalLibrary.current
    val state by player.state.collectAsStateWithLifecycle()
    val offlineIds by player.offlineIds.collectAsStateWithLifecycle()
    val queue = state.queue

    Column(
        Modifier.fillMaxSize().padding(48.dp),
        verticalArrangement = Arrangement.spacedBy(20.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(20.dp)) {
            Text(
                stringResource(R.string.queue_title),
                style = MaterialTheme.typography.displaySmall,
                fontWeight = FontWeight.Bold,
                color = Color.White,
            )
            Spacer(Modifier.weight(1f))
            if (queue.any { !it.isEpisode }) {
                TvPill(stringResource(R.string.playlist_queue), onClick = {
                    library.startAddition(PlaylistAddition.music(library.listener, queue))
                })
            }
            if (queue.isNotEmpty()) {
                TvPill(
                    stringResource(R.string.action_clear_queue),
                    onClick = { player.clearQueue() },
                    leadingIcon = Icons.Filled.DeleteSweep,
                )
            }
        }
        if (queue.isEmpty()) {
            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                Text(stringResource(R.string.queue_empty), color = TvPalette.TextDim, style = MaterialTheme.typography.titleMedium)
            }
        } else {
            LazyColumn(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                itemsIndexed(queue, key = { i, t -> "q-$i-${t.id}" }) { i, t ->
                    TvQueueRow(
                        track = t,
                        isCurrent = i == state.index,
                        offlineDownloaded = offlineIds.contains(t.id),
                        premium = player.premium,
                        canUp = i > 0,
                        canDown = i < queue.lastIndex,
                        onDetails = { onSongDetails(t) },
                        onPlay = { player.jumpTo(i) },
                        onUp = { player.moveInQueue(i, i - 1) },
                        onDown = { player.moveInQueue(i, i + 1) },
                        onRemove = { player.removeFromQueue(i) },
                        onDownloadOffline = { player.downloadForOffline(t) },
                    )
                }
            }
        }
    }
}

@Composable
private fun TvQueueRow(
    track: Track,
    isCurrent: Boolean,
    offlineDownloaded: Boolean,
    premium: Boolean,
    canUp: Boolean,
    canDown: Boolean,
    onDetails: () -> Unit,
    onPlay: () -> Unit,
    onUp: () -> Unit,
    onDown: () -> Unit,
    onRemove: () -> Unit,
    onDownloadOffline: () -> Unit,
) {
    val exports = LocalFileTransfers.current
    var named by remember { mutableStateOf(false) }
    val bg = if (isCurrent) TvPalette.Purple.copy(alpha = 0.18f) else Color.Transparent
    Row(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(12.dp))
            .background(bg)
            .padding(horizontal = 14.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        // There is no room for one more button: the song itself opens its details.
        Row(
            Modifier
                .weight(1f)
                .onFocusChanged { named = it.isFocused }
                .clip(RoundedCornerShape(8.dp))
                .background(if (named) TvPalette.Purple else Color.Transparent)
                .then(
                    if (track.isEpisode) Modifier
                    else Modifier.clickable(onClickLabel = stringResource(R.string.song_details), onClick = onDetails),
                ),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            Box(Modifier.size(56.dp).clip(RoundedCornerShape(8.dp))) {
                Artwork(track.artworkUrl, Modifier.fillMaxSize(), corner = 8)
            }
            Column(Modifier.weight(1f)) {
                Text(
                    track.name,
                    style = MaterialTheme.typography.bodyLarge,
                    color = Color.White,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    track.artistLine,
                    style = MaterialTheme.typography.bodySmall,
                    color = if (named) Color.White else TvPalette.TextDim,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        if (offlineDownloaded) {
            Icon(Icons.Filled.DownloadDone, contentDescription = stringResource(R.string.cd_downloaded), tint = TvPalette.Accent)
        }
        if (isCurrent) {
            Text(
                stringResource(R.string.cd_now_playing),
                style = MaterialTheme.typography.labelMedium,
                color = TvPalette.Accent,
                fontWeight = FontWeight.Bold,
            )
        } else {
            TvPill("", onClick = onPlay, leadingIcon = Icons.Filled.PlayArrow, description = stringResource(R.string.action_play))
        }
        if (canUp) TvPill("", onClick = onUp, leadingIcon = Icons.Filled.KeyboardArrowUp, description = stringResource(R.string.action_move_up))
        if (canDown) TvPill("", onClick = onDown, leadingIcon = Icons.Filled.KeyboardArrowDown, description = stringResource(R.string.action_move_down))
        if (exports != null && !track.isEpisode && premium) {
            TvPill(stringResource(R.string.action_download), onClick = { exports.track(track) }, leadingIcon = Icons.Filled.Download)
        }
        if (premium) {
            TvPill(
                "",
                onClick = onDownloadOffline,
                leadingIcon = if (offlineDownloaded) Icons.Filled.DownloadDone else Icons.Filled.DownloadForOffline,
                description = stringResource(R.string.action_download_offline),
            )
        }
        if (!isCurrent) TvPill("", onClick = onRemove, leadingIcon = Icons.Filled.Delete, description = stringResource(R.string.action_remove))
    }
}
