package fr.cyclooo.opendeezer

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Home
import androidx.compose.material.icons.filled.LibraryMusic
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.createSavedStateHandle
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.navigation.NavGraph.Companion.findStartDestination
import androidx.navigation.NavHostController
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.currentBackStackEntryAsState
import androidx.navigation.compose.rememberNavController
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Track
import fr.cyclooo.opendeezer.player.DownloadEvent
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.ui.LocalFoldState
import fr.cyclooo.opendeezer.ui.components.PlayerBar
import fr.cyclooo.opendeezer.ui.components.UpdateBanner
import fr.cyclooo.opendeezer.ui.screens.AlbumOfSongScreen
import fr.cyclooo.opendeezer.ui.screens.AlbumScreen
import fr.cyclooo.opendeezer.ui.screens.ArtistProfileScreen
import fr.cyclooo.opendeezer.ui.screens.ChartsScreen
import fr.cyclooo.opendeezer.ui.screens.ConnectDialog
import fr.cyclooo.opendeezer.ui.screens.EpisodesScreen
import fr.cyclooo.opendeezer.ui.screens.EqualizerScreen
import fr.cyclooo.opendeezer.ui.screens.ExploreScreen
import fr.cyclooo.opendeezer.ui.screens.HistoryScreen
import fr.cyclooo.opendeezer.ui.screens.HomeScreen
import fr.cyclooo.opendeezer.ui.screens.LibraryScreen
import fr.cyclooo.opendeezer.ui.screens.LoginScreen
import fr.cyclooo.opendeezer.ui.screens.LyricsScreen
import fr.cyclooo.opendeezer.ui.screens.NoInternetScreen
import fr.cyclooo.opendeezer.ui.screens.NowPlayingScreen
import fr.cyclooo.opendeezer.ui.screens.PlaylistsBookScreen
import fr.cyclooo.opendeezer.ui.screens.PlaylistsScreen
import fr.cyclooo.opendeezer.ui.screens.PodcastsScreen
import fr.cyclooo.opendeezer.ui.screens.QueueScreen
import fr.cyclooo.opendeezer.ui.screens.ResultsModel
import fr.cyclooo.opendeezer.ui.screens.ResultsScreen
import fr.cyclooo.opendeezer.ui.screens.SearchModel
import fr.cyclooo.opendeezer.ui.screens.SearchScreen
import fr.cyclooo.opendeezer.ui.screens.SettingsScreen
import fr.cyclooo.opendeezer.ui.screens.SongPlacesHost
import fr.cyclooo.opendeezer.ui.screens.TrackListScreen
import kotlinx.coroutines.launch

@Composable
fun OpenDeezerApp(
    vm: AppViewModel,
    pendingLink: String? = null,
    onLinkConsumed: () -> Unit = {},
) {
    ShelfHost(vm, tv = false) {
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

                    // The song rows ask for the library, also when nobody is logged in.
                    AuthStage.NO_INTERNET -> ListenerLibrary(vm) {
                        NoInternetScreen(
                            busy = vm.busy,
                            onRetry = vm::retry,
                            offlineTracks = vm.offlineTracks,
                            player = vm.player,
                            onPlayOffline = vm::playOffline,
                        )
                    }

                    AuthStage.READY -> ListenerLibrary(vm) {
                        val navController = rememberNavController()
                        val snackbarHostState = remember { SnackbarHostState() }
                        SongPlacesHost(navController) {
                            MainScaffold(vm, navController, snackbarHostState, pendingLink, onLinkConsumed)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun MainScaffold(
    vm: AppViewModel,
    navController: NavHostController,
    snackbarHostState: SnackbarHostState,
    pendingLink: String?,
    onLinkConsumed: () -> Unit,
) {
    val player = vm.player
    val playerState by player.state.collectAsState()
    var showConnect by remember { mutableStateOf(false) }
    val context = LocalContext.current
    val listener = LocalLibrary.current.listener

    fun nav(route: String) = navController.navigate(route)
    val back: () -> Unit = { navController.popBackStack() }

    val currentRoute = navController.currentBackStackEntryAsState().value?.destination?.route
    val hideBarRoutes = setOf(Routes.NOW_PLAYING, Routes.LYRICS)
    // Which bar item is lit. Detail screens keep the tab that opened them.
    var section by rememberSaveable { mutableStateOf(Routes.HOME) }
    LaunchedEffect(currentRoute) {
        when (currentRoute) {
            Routes.HOME -> section = Routes.HOME
            Routes.SEARCH -> section = Routes.SEARCH
            Routes.LIBRARY -> section = Routes.LIBRARY
        }
    }
    fun openTab(route: String) {
        section = route
        navController.navigate(route) {
            popUpTo(navController.graph.findStartDestination().id) {
                saveState = true
            }
            launchSingleTop = true
            restoreState = true
        }
    }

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
            // Replace the in-flight message when an offline pin finishes,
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
    LaunchedEffect(pendingLink) {
        val raw = pendingLink ?: return@LaunchedEffect
        val link = Engine.resolveLink(raw)
        // Consume after the snackbar. Clearing pendingLink restarts this
        // effect, and that cancel would drop the failure message.
        val opened = link != null && openResolved(link, player, ::nav)
        if (!opened) {
            snackbarHostState.showSnackbar(context.getString(R.string.link_open_failed))
        }
        onLinkConsumed()
    }
    LaunchedEffect(player) {
        player.messages.collect { id ->
            snackbarHostState.currentSnackbarData?.dismiss()
            launch { snackbarHostState.showSnackbar(context.getString(id)) }
        }
    }
    AutoplayOfferDialog(player)

    Scaffold(
        // Inner screen Scaffolds manage system-bar insets; this outer one only
        // contributes the bottom player bar so the top inset isn't applied twice.
        contentWindowInsets = WindowInsets(0, 0, 0, 0),
        snackbarHost = { SnackbarHost(snackbarHostState) },
        bottomBar = {
            if (currentRoute !in hideBarRoutes) {
                Column {
                    if (playerState.current != null) {
                        PlayerBar(
                            state = playerState,
                            onOpen = { nav(Routes.NOW_PLAYING) },
                            onToggle = player::togglePause,
                            onNext = player::next,
                            onPrev = player::prev,
                        )
                    }
                    NavigationBar {
                        NavigationBarItem(
                            selected = section == Routes.HOME,
                            onClick = { openTab(Routes.HOME) },
                            icon = { Icon(Icons.Filled.Home, contentDescription = null) },
                            label = { Text(stringResource(R.string.nav_home), maxLines = 1) },
                        )
                        NavigationBarItem(
                            selected = section == Routes.SEARCH,
                            onClick = { openTab(Routes.SEARCH) },
                            icon = { Icon(Icons.Filled.Search, contentDescription = null) },
                            label = { Text(stringResource(R.string.search_title), maxLines = 1) },
                        )
                        NavigationBarItem(
                            selected = section == Routes.LIBRARY,
                            onClick = { openTab(Routes.LIBRARY) },
                            icon = { Icon(Icons.Filled.LibraryMusic, contentDescription = null) },
                            label = { Text(stringResource(R.string.nav_library), maxLines = 1) },
                        )
                    }
                }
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
                    onNavigate = { route ->
                        if (route == Routes.SEARCH) openTab(route) else nav(route)
                    },
                    onAlbum = { nav(Routes.album(it.id, it.name)) },
                    onArtist = { nav(Routes.artist(it.id, it.name)) },
                    onPlaylist = { nav(Routes.playlist(it.id, it.name)) },
                    onPodcast = { nav(Routes.podcast(it.id, it.name)) },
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
                    PlaylistsBookScreen(
                        player = player, hingeBounds = hinge, onBack = back,
                        onAlbum = { nav(Routes.album(it.id, it.name)) },
                        onArtist = { nav(Routes.artist(it.id, it.name)) },
                    )
                } else {
                    TrackListScreen(stringResource(R.string.home_liked), player, back, liked = true) { Engine.favoritesOrNull() }
                }
            }
            composable(Routes.FLOW) {
                FlowScreen(player, back)
            }
            composable(Routes.PLAYLISTS) {
                val fold = LocalFoldState.current
                val hinge = fold.hingeBounds
                if (fold.isBook && hinge != null) {
                    PlaylistsBookScreen(
                        player = player, hingeBounds = hinge, onBack = back,
                        onAlbum = { nav(Routes.album(it.id, it.name)) },
                        onArtist = { nav(Routes.artist(it.id, it.name)) },
                    )
                } else {
                    PlaylistsScreen(
                        onBack = back, onOpen = { nav(Routes.playlist(it.id, it.name)) },
                        onLiked = { nav(Routes.LIKED) },
                        onAlbum = { nav(Routes.album(it.id, it.name)) },
                        onArtist = { nav(Routes.artist(it.id, it.name)) },
                    )
                }
            }
            composable(Routes.PLAYLIST) { entry ->
                val id = entry.arguments?.getString("id").orEmpty()
                // One opened by its link comes without its name.
                val title = entry.arguments?.getString("name").orEmpty().ifBlank { stringResource(R.string.impex_untitled) }
                val exports = LocalFileTransfers.current
                TrackListScreen(
                    title = title,
                    player = player,
                    onBack = back,
                    onBulkDownload = { exports?.open(FileSource("playlist", id, title)) },
                    bulkDownloadLabel = stringResource(R.string.action_download_playlist),
                    playlistId = id,
                    shareKind = "playlist",
                    shareId = id,
                ) { Engine.playlistTracksOrNull(id) }
            }
            composable(Routes.ALBUM) { entry ->
                val id = entry.arguments?.getString("id").orEmpty()
                val name = entry.arguments?.getString("name").orEmpty()
                AlbumScreen(id, name, player, back) { nav(Routes.artist(it.id, it.name)) }
            }
            composable(Routes.ALBUM_OF) { entry ->
                AlbumOfSongScreen(entry, player, back) { nav(Routes.artist(it.id, it.name)) }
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
            composable(Routes.LIBRARY) {
                LibraryScreen(onNavigate = { nav(it) })
            }
            composable(Routes.EXPLORE) {
                ExploreScreen(
                    player = player,
                    onBack = back,
                    onAlbum = { nav(Routes.album(it.id, it.name)) },
                    onGenre = { nav(Routes.genre(it.id, it.name)) },
                )
            }
            composable(Routes.GENRE) { entry ->
                val id = entry.arguments?.getString("id").orEmpty()
                ChartsScreen(
                    player = player,
                    onBack = back,
                    onAlbum = { nav(Routes.album(it.id, it.name)) },
                    onArtist = { nav(Routes.artist(it.id, it.name)) },
                    onPlaylist = { nav(Routes.playlist(it.id, it.name)) },
                    title = entry.arguments?.getString("name").orEmpty(),
                    load = { Engine.genreChartsOrNull(id) },
                )
            }
            composable(Routes.SEARCH) {
                SearchScreen(
                    model = viewModel(key = "search $listener") { SearchModel(createSavedStateHandle(), listener) },
                    player = player,
                    onBack = back,
                    onAlbum = { nav(Routes.album(it.id, it.name)) },
                    onArtist = { nav(Routes.artist(it.id, it.name)) },
                    onPlaylist = { nav(Routes.playlist(it.id, it.name)) },
                    onPodcast = { nav(Routes.podcast(it.id, it.name)) },
                    onSeeAll = { type, query -> nav(Routes.results(type, query)) },
                    onLink = { openResolved(it, player, ::nav) },
                )
            }
            composable(Routes.RESULTS) { entry ->
                val type = entry.arguments?.getString("type").orEmpty()
                val query = entry.arguments?.getString("query").orEmpty()
                val page = remember(entry) { navController.getBackStackEntry(Routes.SEARCH) }
                val search = viewModel<SearchModel>(page, "search $listener") { SearchModel(createSavedStateHandle(), listener) }
                ResultsScreen(
                    model = viewModel {
                        ResultsModel(type, query, search.results.takeIf { search.searched == query })
                    },
                    player = player,
                    onBack = back,
                    onAlbum = { nav(Routes.album(it.id, it.name)) },
                    onArtist = { nav(Routes.artist(it.id, it.name)) },
                    onPlaylist = { nav(Routes.playlist(it.id, it.name)) },
                    onPodcast = { nav(Routes.podcast(it.id, it.name)) },
                )
            }
            composable(Routes.PODCASTS) {
                PodcastsScreen(
                    player = player,
                    onBack = back,
                    onOpen = { nav(Routes.podcast(it.id, it.name)) },
                )
            }
            composable(Routes.PODCAST) { entry ->
                val id = entry.arguments?.getString("id").orEmpty()
                val name = entry.arguments?.getString("name").orEmpty()
                EpisodesScreen(
                    podcastId = id,
                    podcastName = name.ifBlank { stringResource(R.string.podcasts_title) },
                    player = player,
                    onBack = back,
                )
            }
            composable(Routes.NOW_PLAYING) {
                NowPlayingScreen(
                    state = playerState,
                    player = player,
                    onBack = back,
                    onLyrics = { nav(Routes.LYRICS) },
                    onQueue = { nav(Routes.QUEUE) },
                    onCast = { showConnect = true },
                    onArtist = { id, name -> nav(Routes.artist(id, name)) },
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
                    lastFM = rememberLastFMLogin(vm),
                    filter = rememberAIContentSetting(vm),
                    account = vm.account,
                    player = player,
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

    if (vm.unsavedProfileId != null) {
        AlertDialog(
            onDismissRequest = vm::dismissUnsavedProfileWarning,
            title = { Text(stringResource(R.string.profile_not_saved_title)) },
            text = { Text(stringResource(R.string.profile_not_saved_body)) },
            confirmButton = {
                TextButton(onClick = vm::retrySaveProfile) {
                    Text(stringResource(R.string.action_retry))
                }
            },
            dismissButton = {
                TextButton(onClick = vm::dismissUnsavedProfileWarning) {
                    Text(stringResource(R.string.action_close))
                }
            },
        )
    }
}

@Composable
fun AutoplayOfferDialog(player: PlayerController) {
    val ask by player.autoplayAsk.collectAsState()
    if (!ask) return
    AlertDialog(
        onDismissRequest = player::declineAutoplay,
        title = { Text(stringResource(R.string.autoplay_offer_title)) },
        text = { Text(stringResource(R.string.autoplay_offer_body)) },
        confirmButton = {
            TextButton(onClick = player::acceptAutoplay) {
                Text(stringResource(R.string.autoplay_play))
            }
        },
        dismissButton = {
            TextButton(onClick = player::declineAutoplay) {
                Text(stringResource(R.string.autoplay_not_now))
            }
        },
    )
}

/** Opens a resolved Deezer link. False when the kind is not one this app plays. */
private suspend fun openResolved(
    link: Engine.ResolvedLink,
    player: PlayerController,
    nav: (String) -> Unit,
): Boolean {
    when (link.kind) {
        "track" -> player.playSingle(Engine.trackOf(link.id))
        "episode" -> player.playSingle(
            Track(link.id, "", 0, emptyList(), "", "", "", false, isEpisode = true),
        )
        "album" -> nav(Routes.album(link.id, " "))
        "playlist" -> nav(Routes.playlist(link.id, " "))
        "artist" -> nav(Routes.artist(link.id, " "))
        "show" -> nav(Routes.podcast(link.id, " "))
        else -> return false
    }
    return true
}
