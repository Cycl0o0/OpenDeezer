package fr.cyclooo.opendeezer.ui.screens

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.GridItemSpan
import androidx.compose.foundation.lazy.grid.LazyGridScope
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Album
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.ExploreData
import fr.cyclooo.opendeezer.engine.Theme
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.ui.components.CenteredMessage
import fr.cyclooo.opendeezer.ui.components.MediaCard
import kotlinx.coroutines.launch

/** Keeps the page while a genre or an album is open over it. */
private class ExploreModel(private val language: String) : ViewModel() {
    var found by mutableStateOf<ExploreData?>(null)
        private set
    var loading by mutableStateOf(true)
        private set

    init {
        load()
    }

    fun load() {
        loading = true
        viewModelScope.launch {
            found = Engine.explore(language)
            loading = false
        }
    }
}

/** Albums, genres and radios to browse without typing a search. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ExploreScreen(
    player: PlayerController,
    onBack: () -> Unit,
    onAlbum: (Album) -> Unit,
    onGenre: (Theme) -> Unit,
) {
    val language = stringResource(R.string.content_language)
    val model = viewModel(key = language) { ExploreModel(language) }
    val window = LocalConfiguration.current
    val scope = rememberCoroutineScope()
    val snackbarHostState = remember { SnackbarHostState() }
    val radioFailed = stringResource(R.string.radio_failed)
    var starting by remember { mutableStateOf(false) }

    fun play(station: Theme) {
        if (starting) return
        starting = true
        scope.launch {
            val started = player.startStation(station.id)
            starting = false
            if (!started) snackbarHostState.showSnackbar(radioFailed)
        }
    }

    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(stringResource(R.string.explore_title)) },
                navigationIcon = {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = stringResource(R.string.action_back))
                    }
                },
            )
        },
        snackbarHost = { SnackbarHost(snackbarHostState) },
    ) { padding ->
        Box(Modifier.fillMaxSize().padding(padding)) {
            val found = model.found
            when {
                model.loading -> CircularProgressIndicator(Modifier.align(Alignment.Center))
                found == null || (found.albums.isEmpty() && found.genres.isEmpty() && found.stations.isEmpty()) -> Column(
                    Modifier.fillMaxSize(),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.Center,
                ) {
                    CenteredMessage(stringResource(R.string.explore_empty))
                    TextButton(onClick = model::load) { Text(stringResource(R.string.action_retry)) }
                }
                else -> LazyVerticalGrid(
                    // Three to a row on a phone: there are about a hundred.
                    columns = GridCells.Adaptive(if (window.screenWidthDp >= 600 || window.fontScale > 1.3f) 140.dp else 104.dp),
                    modifier = Modifier.fillMaxSize(),
                    contentPadding = PaddingValues(start = 8.dp, end = 8.dp, bottom = 16.dp),
                ) {
                    if (found.albums.isNotEmpty()) {
                        header(R.string.section_picked)
                        item(span = { GridItemSpan(maxLineSpan) }) {
                            LazyRow(Modifier.toTheEdges(), contentPadding = PaddingValues(horizontal = 8.dp)) {
                                items(found.albums) { album ->
                                    MediaCard(
                                        album.name,
                                        album.artistLine,
                                        album.artworkUrl,
                                        { onAlbum(album) },
                                        shareKind = "album",
                                        shareId = album.id,
                                    )
                                }
                            }
                        }
                    }
                    themes(R.string.section_genres, found.genres, onGenre)
                    themes(R.string.section_radios, found.stations, ::play)
                }
            }
            // A radio takes a moment to start.
            if (starting) LinearProgressIndicator(Modifier.fillMaxWidth())
        }
    }
}

/** Undoes the 8 dp at the sides of the grid, so that a rail scrolls to the edges of the screen. */
private fun Modifier.toTheEdges() = layout { measurable, constraints ->
    val side = 8.dp.roundToPx()
    val width = constraints.maxWidth + 2 * side
    val rail = measurable.measure(constraints.copy(minWidth = width, maxWidth = width))
    layout(constraints.maxWidth, rail.height) { rail.place(-side, 0) }
}

private fun LazyGridScope.header(title: Int) = item(span = { GridItemSpan(maxLineSpan) }) {
    Text(
        stringResource(title),
        style = MaterialTheme.typography.titleMedium,
        modifier = Modifier.padding(8.dp).semantics { heading() },
    )
}

private fun LazyGridScope.themes(title: Int, themes: List<Theme>, onOpen: (Theme) -> Unit) {
    if (themes.isEmpty()) return
    header(title)
    items(themes) { theme ->
        MediaCard(theme.name, "", theme.artworkUrl, { onOpen(theme) }, Modifier.fillMaxWidth(), titleLines = 2)
    }
}
