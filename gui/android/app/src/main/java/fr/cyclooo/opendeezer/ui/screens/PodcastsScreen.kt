package fr.cyclooo.opendeezer.ui.screens

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Podcast
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.rememberPodcasts
import fr.cyclooo.opendeezer.ui.components.CenteredMessage
import fr.cyclooo.opendeezer.ui.components.MediaRow
import fr.cyclooo.opendeezer.ui.components.LoadError
import kotlinx.coroutines.delay

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun PodcastsScreen(player: PlayerController, onBack: () -> Unit, onOpen: (Podcast) -> Unit) {
    var feed by rememberSaveable { mutableStateOf(false) }
    val library = rememberPodcasts(feed)
    val shelf = library.shelf
    var query by rememberSaveable { mutableStateOf("") }
    var results by remember(library) { mutableStateOf<List<Podcast>>(emptyList()) }
    var loading by remember { mutableStateOf(false) }
    var failed by remember { mutableStateOf(false) }
    var retryKey by remember { mutableIntStateOf(0) }

    LaunchedEffect(library, query, retryKey) {
        val q = query.trim()
        if (q.isBlank()) {
            results = emptyList()
            failed = false
            loading = false
            return@LaunchedEffect
        }
        loading = true
        failed = false
        delay(300)
        val found = Engine.searchPodcastsOrNull(q)
        if (found == null) {
            failed = true
        } else {
            results = found
        }
        loading = false
    }

    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(stringResource(R.string.podcasts_title)) },
                navigationIcon = {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = stringResource(R.string.action_back))
                    }
                },
            )
        },
    ) { padding ->
        Column(Modifier.fillMaxSize().padding(padding)) {
            OutlinedTextField(
                value = query,
                onValueChange = {
                    query = it
                    feed = false
                    results = emptyList()
                },
                placeholder = { Text(stringResource(R.string.podcasts_search_hint)) },
                leadingIcon = { Icon(Icons.Filled.Search, contentDescription = null) },
                singleLine = true,
                modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp),
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
            )
            Row(
                Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 16.dp),
                horizontalArrangement = Arrangement.spacedBy(10.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                FilterChip(
                    selected = query.isBlank() && !feed,
                    onClick = { query = ""; feed = false },
                    label = { Text(stringResource(R.string.pod_mine)) },
                )
                FilterChip(
                    selected = feed,
                    onClick = { query = ""; feed = true },
                    label = { Text(stringResource(R.string.pod_latest)) },
                )
                TextButton(
                    enabled = !library.saving && !library.loading,
                    onClick = { library.load(feed); retryKey++ },
                ) { Text(stringResource(R.string.action_refresh)) }
            }
            if (library.failed && query.isBlank()) {
                LoadError(onRetry = { library.load(feed) }, modifier = Modifier.fillMaxWidth())
            }
            val shows = if (query.isBlank()) shelf?.shows.orEmpty() else results
            Box(Modifier.fillMaxSize()) {
                when {
                    (query.isBlank() && library.loading) || (query.isNotBlank() && loading) ->
                        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                            CircularProgressIndicator()
                        }
                    feed && shelf != null -> Column {
                        if (shelf.missing > 0) Text(stringResource(R.string.pod_missing), Modifier.padding(16.dp))
                        if (shelf.latest.isEmpty() && shelf.missing == 0) {
                            CenteredMessage(stringResource(if (shelf.shows.isEmpty()) R.string.pod_empty else R.string.episodes_none))
                        } else {
                            EpisodeList(shelf.latest, player, library)
                        }
                    }
                    library.failed && query.isBlank() -> Unit
                    query.isBlank() && shows.isEmpty() -> CenteredMessage(stringResource(R.string.pod_empty))
                    failed -> LoadError(onRetry = { retryKey++ })
                    shows.isEmpty() -> CenteredMessage(stringResource(R.string.podcasts_no_results))
                    else -> LazyColumn(Modifier.fillMaxSize()) {
                        // Index-qualified: duplicate/blank ids must not crash the list.
                        itemsIndexed(shows, key = { i, p -> "$i-${p.id}" }) { _, p ->
                            MediaRow(p.name, episodes(p).ifEmpty { p.description }, p.artworkUrl) { onOpen(p) }
                        }
                    }
                }
            }
        }
    }
}
