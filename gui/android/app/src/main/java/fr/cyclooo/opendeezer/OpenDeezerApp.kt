package fr.cyclooo.opendeezer

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.collectAsState
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import fr.cyclooo.opendeezer.player.DownloadEvent
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.currentBackStackEntryAsState
import androidx.navigation.compose.rememberNavController
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.ui.LocalFoldState
import fr.cyclooo.opendeezer.ui.components.PlayerBar
import fr.cyclooo.opendeezer.ui.components.UpdateBanner
import fr.cyclooo.opendeezer.ui.screens.ArtistProfileScreen
import fr.cyclooo.opendeezer.ui.screens.ChartsScreen
import fr.cyclooo.opendeezer.ui.screens.ConnectDialog
import fr.cyclooo.opendeezer.ui.screens.EpisodesScreen
import fr.cyclooo.opendeezer.ui.screens.EqualizerScreen
import fr.cyclooo.opendeezer.ui.screens.HistoryScreen
import fr.cyclooo.opendeezer.ui.screens.HomeScreen
import fr.cyclooo.opendeezer.ui.screens.LoginScreen
import fr.cyclooo.opendeezer.ui.screens.LyricsScreen
import fr.cyclooo.opendeezer.ui.screens.NoInternetScreen
import fr.cyclooo.opendeezer.ui.screens.NowPlayingScreen
import fr.cyclooo.opendeezer.ui.screens.PlaylistsBookScreen
import fr.cyclooo.opendeezer.ui.screens.PlaylistsScreen
import fr.cyclooo.opendeezer.ui.screens.PodcastsScreen
import fr.cyclooo.opendeezer.ui.screens.QueueScreen
import fr.cyclooo.opendeezer.ui.screens.SearchScreen
import fr.cyclooo.opendeezer.ui.screens.SettingsScreen
import fr.cyclooo.opendeezer.ui.screens.TrackListScreen
import kotlinx.coroutines.launch

@Composable
fun OpenDeezerApp(vm: AppViewModel) {
    Column(Modifier.fillMaxSize()) {
        // Pinned above whatever screen is active; never blocks or gates startup.
        vm.updateInfo?.let { info ->
            UpdateBanner(info = info, onDismiss = vm::dismissUpdate, modifier = Modifier.fillMaxWidth())
        }
        Box(Modifier.weight(1f)) {
            when (vm.stage) {
                AuthStage.LOADING -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator()
                }

                AuthStage.NEEDS_LOGIN -> LoginScreen(
                    busy = vm.busy,
                    error = vm.loginError,
                    onArl = { arl, auto -> vm.login(arl, auto = auto) },
                )

                AuthStage.NO_INTERNET -> NoInternetScreen(
                    busy = vm.busy,
                    onRetry = vm::retry,
                )

                AuthStage.READY -> MainScaffold(vm)
            }
        }
    }
}

@Composable
private fun MainScaffold(vm: AppViewModel) {
    val navController = rememberNavController()
    val player = vm.player
    val playerState by player.state.collectAsState()
    var showConnect by remember { mutableStateOf(false) }
    val snackbarHostState = remember { SnackbarHostState() }
    val context = LocalContext.current

    fun nav(route: String) = navController.navigate(route)
    val back: () -> Unit = { navController.popBackStack() }

    val currentRoute = navController.currentBackStackEntryAsState().value?.destination?.route
    val hideBarRoutes = setOf(Routes.NOW_PLAYING, Routes.LYRICS)

    // Surface download outcomes app-wide (the action can fire from any track list).
    LaunchedEffect(player) {
        player.downloadEvents.collect { event ->
            val msg = when (event) {
                is DownloadEvent.Started -> context.getString(R.string.download_started, event.trackName)
                is DownloadEvent.Saved ->
                    if (event.path.isBlank()) context.getString(R.string.download_saved_generic, event.trackName)
                    else context.getString(R.string.download_saved, event.path)
                is DownloadEvent.Failed ->
                    if (event.error.isBlank()) context.getString(R.string.download_failed_generic)
                    else context.getString(R.string.download_failed, event.error)
                is DownloadEvent.BatchDone -> when {
                    event.saved == 0 && event.error.isNotBlank() -> context.getString(R.string.download_failed, event.error)
                    event.saved == 0 -> context.getString(R.string.download_failed_generic)
                    event.failed > 0 -> context.getString(R.string.download_batch_partial, event.saved, event.failed)
                    else -> context.getString(R.string.download_batch_saved, event.saved)
                }
                is DownloadEvent.OfflineReady ->
                    if (event.alreadyCached) context.getString(R.string.offline_already, event.trackName)
                    else context.getString(R.string.offline_ready, event.trackName)
                is DownloadEvent.OfflineFailed ->
                    if (event.needsCache) context.getString(R.string.offline_needs_cache)
                    else if (event.error.isBlank()) context.getString(R.string.download_failed_generic)
                    else context.getString(R.string.download_failed, event.error)
            }
            // Replace any in-flight snackbar so the result supersedes "Downloading…"
            // without the collector blocking on the previous one's timeout.
            snackbarHostState.currentSnackbarData?.dismiss()
            launch { snackbarHostState.showSnackbar(msg) }
        }
    }

    // A failed optimistic Like toggle was reverted — tell the user.
    LaunchedEffect(player) {
        player.favoriteFailures.collect {
            snackbarHostState.currentSnackbarData?.dismiss()
            launch { snackbarHostState.showSnackbar(context.getString(R.string.favorite_update_failed)) }
        }
    }

    Scaffold(
        // Inner screen Scaffolds manage system-bar insets; this outer one only
        // contributes the bottom player bar so the top inset isn't applied twice.
        contentWindowInsets = WindowInsets(0, 0, 0, 0),
        snackbarHost = { SnackbarHost(snackbarHostState) },
        bottomBar = {
            if (playerState.current != null && currentRoute !in hideBarRoutes) {
                PlayerBar(
                    state = playerState,
                    onOpen = { nav(Routes.NOW_PLAYING) },
                    onToggle = player::togglePause,
                    onNext = player::next,
                    onPrev = player::prev,
                )
            }
        },
    ) { padding ->
        NavHost(
            navController = navController,
            startDestination = Routes.HOME,
            modifier = Modifier.fillMaxSize().padding(padding),
        ) {
            composable(Routes.HOME) {
                HomeScreen(
                    accountName = vm.account?.name.orEmpty(),
                    connected = playerState.connectedDevice.isNotBlank(),
                    player = player,
                    profileGeneration = vm.profileGeneration,
                    onNavigate = { nav(it) },
                    onPlaylist = { nav(Routes.playlist(it.id, it.name)) },
                    onCast = { showConnect = true },
                    onSettings = { nav(Routes.SETTINGS) },
                )
            }
            composable(Routes.LIKED) {
                // Book posture: browse the library on the left page while the
                // liked/selected tracks fill the right one.
                val fold = LocalFoldState.current
                val hinge = fold.hingeBounds
                if (fold.isBook && hinge != null) {
                    PlaylistsBookScreen(player = player, hingeBounds = hinge, onBack = back)
                } else {
                    TrackListScreen(stringResource(R.string.home_liked), player, back) { Engine.favorites() }
                }
            }
            composable(Routes.FLOW) {
                TrackListScreen("Flow", player, back) { Engine.flow() }
            }
            composable(Routes.PLAYLISTS) {
                val fold = LocalFoldState.current
                val hinge = fold.hingeBounds
                if (fold.isBook && hinge != null) {
                    PlaylistsBookScreen(player = player, hingeBounds = hinge, onBack = back)
                } else {
                    PlaylistsScreen(onBack = back, onOpen = { nav(Routes.playlist(it.id, it.name)) })
                }
            }
            composable(Routes.PLAYLIST) { entry ->
                val id = entry.arguments?.getString("id").orEmpty()
                val name = entry.arguments?.getString("name").orEmpty()
                TrackListScreen(
                    title = name,
                    player = player,
                    onBack = back,
                    onBulkDownload = { player.downloadPlaylist(id, name) },
                    bulkDownloadLabel = stringResource(R.string.action_download_playlist),
                    playlistId = id,
                ) { Engine.playlistTracks(id) }
            }
            composable(Routes.ALBUM) { entry ->
                val id = entry.arguments?.getString("id").orEmpty()
                val name = entry.arguments?.getString("name").orEmpty()
                TrackListScreen(
                    title = name,
                    player = player,
                    onBack = back,
                    onBulkDownload = { player.downloadAlbum(id, name) },
                    bulkDownloadLabel = stringResource(R.string.action_download_album),
                ) { Engine.albumTracks(id) }
            }
            composable(Routes.ARTIST) { entry ->
                val id = entry.arguments?.getString("id").orEmpty()
                val name = entry.arguments?.getString("name").orEmpty()
                ArtistProfileScreen(
                    artistId = id,
                    artistName = name,
                    player = player,
                    onBack = back,
                    onAlbum = { nav(Routes.album(it.id, it.name)) },
                    onArtist = { nav(Routes.artist(it.id, it.name)) },
                )
            }
            composable(Routes.CHARTS) {
                ChartsScreen(
                    player = player,
                    onBack = back,
                    onAlbum = { nav(Routes.album(it.id, it.name)) },
                    onArtist = { nav(Routes.artist(it.id, it.name)) },
                    onPlaylist = { nav(Routes.playlist(it.id, it.name)) },
                )
            }
            composable(Routes.SEARCH) {
                SearchScreen(
                    player = player,
                    onBack = back,
                    onAlbum = { nav(Routes.album(it.id, it.name)) },
                    onArtist = { nav(Routes.artist(it.id, it.name)) },
                    onPlaylist = { nav(Routes.playlist(it.id, it.name)) },
                )
            }
            composable(Routes.PODCASTS) {
                PodcastsScreen(onBack = back, onOpen = { nav(Routes.podcast(it.id, it.name)) })
            }
            composable(Routes.PODCAST) { entry ->
                val id = entry.arguments?.getString("id").orEmpty()
                val name = entry.arguments?.getString("name").orEmpty()
                EpisodesScreen(podcastId = id, podcastName = name, player = player, onBack = back)
            }
            composable(Routes.NOW_PLAYING) {
                NowPlayingScreen(
                    state = playerState,
                    player = player,
                    onBack = back,
                    onLyrics = { nav(Routes.LYRICS) },
                    onQueue = { nav(Routes.QUEUE) },
                    onCast = { showConnect = true },
                )
            }
            composable(Routes.LYRICS) {
                LyricsScreen(player = player, onBack = back)
            }
            composable(Routes.QUEUE) {
                QueueScreen(player = player, onBack = back)
            }
            composable(Routes.SETTINGS) {
                SettingsScreen(
                    account = vm.account,
                    player = player,
                    profileGeneration = vm.profileGeneration,
                    onBack = back,
                    onEqualizer = { nav(Routes.EQUALIZER) },
                    onLogout = vm::logout,
                    onSwitchProfile = vm::switchProfile,
                )
            }
            composable(Routes.EQUALIZER) {
                EqualizerScreen(onBack = back)
            }
            composable(Routes.HISTORY) {
                HistoryScreen(player = player, onBack = back)
            }
        }
    }

    if (showConnect) {
        ConnectDialog(onDismiss = { showConnect = false })
    }
}
