package fr.cyclooo.opendeezer.tv

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.RefreshEpisodeProgress
import fr.cyclooo.opendeezer.activeEpisode
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Episode
import fr.cyclooo.opendeezer.engine.Podcast
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.rememberPodcasts
import fr.cyclooo.opendeezer.ui.components.formatDuration
import fr.cyclooo.opendeezer.ui.screens.podcastStatus
import kotlinx.coroutines.delay

@Composable
internal fun TvPodcasts(player: PlayerController) {
    var latest by remember { mutableStateOf(false) }
    val library = rememberPodcasts(latest)
    val shelf = library.shelf
    var query by remember(library) { mutableStateOf("") }
    var selected by remember(library) { mutableStateOf<Podcast?>(null) }
    var results by remember(library) { mutableStateOf<List<Podcast>>(emptyList()) }
    var episodes by remember(library) { mutableStateOf<List<Episode>>(emptyList()) }
    var retry by remember { mutableIntStateOf(0) }
    var loading by remember { mutableStateOf(false) }
    var failed by remember { mutableStateOf(false) }
    val show = selected
    val playback by player.state.collectAsStateWithLifecycle()
    val activeId = playback.activeEpisode()
    RefreshEpisodeProgress(library, activeId, latest)

    BackHandler(enabled = show != null || query.isNotBlank() || latest) {
        when {
            show != null -> selected = null
            query.isNotBlank() -> query = ""
            else -> latest = false
        }
    }
    LaunchedEffect(library, show, query, retry) {
        failed = false
        loading = true
        if (show != null) {
            episodes = emptyList()
            val found = Engine.podcastEpisodesOrNull(show.id)
            failed = found == null
            episodes = found.orEmpty()
        } else if (query.isNotBlank()) {
            delay(350)
            val found = Engine.searchPodcastsOrNull(query.trim())
            failed = found == null
            results = found.orEmpty()
        }
        loading = false
    }

    Column(
        Modifier.fillMaxSize().padding(start = 36.dp, end = 32.dp, top = 24.dp, bottom = 92.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        if (show == null) {
            OutlinedTextField(
                value = query,
                onValueChange = { query = it; latest = false; results = emptyList() },
                label = { Text(stringResource(R.string.podcasts_search_hint)) },
                singleLine = true,
                modifier = Modifier.fillMaxWidth(),
            )
        } else {
            Text(show.name, color = Color.White, style = MaterialTheme.typography.titleLarge,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        LazyRow(horizontalArrangement = Arrangement.spacedBy(16.dp), contentPadding = PaddingValues(6.dp)) {
            item {
                if (show == null) {
                    TvPill(stringResource(R.string.pod_mine), { query = ""; latest = false })
                } else {
                    TvPill(stringResource(R.string.action_back), { selected = null })
                }
            }
            item {
                if (show == null) {
                    TvPill(stringResource(R.string.pod_latest), { query = ""; latest = true })
                } else if (shelf != null) {
                    val follows = shelf.follows(show.id)
                    TvPill(
                        stringResource(if (follows) R.string.library_unfollow else R.string.library_follow),
                        { library.edit(shelf, shelf.followRequest(show)) },
                        enabled = !library.saving && !library.loading,
                    )
                }
            }
            item {
                TvPill(stringResource(R.string.action_refresh), {
                    retry++
                    library.load(latest)
                }, enabled = !library.saving && !library.loading)
            }
        }
        if (library.failed || failed) Text(stringResource(R.string.tv_load_error), color = TvPalette.TextDim)
        if (latest && shelf != null && shelf.missing > 0) {
            Text(stringResource(R.string.pod_missing), color = TvPalette.TextDim)
        }
        if (loading || library.loading) {
            CircularProgressIndicator()
        } else if (show == null && !latest) {
            val shows = if (query.isBlank()) shelf?.shows.orEmpty() else results
            if (shows.isEmpty() && !failed && !library.failed) {
                Text(stringResource(if (query.isBlank()) R.string.pod_empty else R.string.podcasts_no_results),
                    color = TvPalette.TextDim)
            }
            TvRow(stringResource(if (query.isBlank()) R.string.pod_mine else R.string.search_title), shows) { _, item ->
                TvCard(item.name, item.description, item.artworkUrl, onClick = {
                    if (library.active()) {
                        episodes = emptyList()
                        selected = item
                    }
                })
            }
        } else {
            val rows = if (show != null) episodes else shelf?.latest.orEmpty()
            if (rows.isEmpty() && !failed && !library.failed && (shelf?.missing ?: 0) == 0) {
                Text(stringResource(if (latest && shelf?.shows.isNullOrEmpty()) R.string.pod_empty else R.string.episodes_none),
                    color = TvPalette.TextDim)
            }
            LazyColumn(verticalArrangement = Arrangement.spacedBy(14.dp)) {
                itemsIndexed(rows, key = { i, e -> if (latest) e.id else "$i-${e.id}" }) { _, e ->
                    Row(
                        Modifier.fillMaxWidth().padding(6.dp),
                        horizontalArrangement = Arrangement.spacedBy(14.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(Modifier.weight(1f)) {
                            Text(e.title, color = Color.White, maxLines = 2, overflow = TextOverflow.Ellipsis)
                            Text(listOfNotNull(
                                e.podcastName.ifBlank { null },
                                podcastStatus(e, library),
                                e.releaseDate.ifBlank { null },
                                if (e.durationMs > 0) formatDuration(e.durationMs) else null,
                            ).joinToString(" · "), color = TvPalette.TextDim, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                        TvPill(stringResource(if (activeId == e.id && playback.isPlaying) R.string.action_pause else R.string.action_play), {
                            if (library.active()) {
                                if (player.state.value.activeEpisode() == e.id) player.togglePause()
                                else player.playSingle(e.asTrack())
                            }
                        })
                        if (shelf != null) {
                            val played = shelf.progress[e.id]?.played == true
                            TvPill(
                                stringResource(if (played) R.string.pod_unplay else R.string.pod_played_action),
                                {
                                    if (player.state.value.activeEpisode() != e.id) {
                                        library.edit(shelf, shelf.playedRequest(e.id))
                                    }
                                },
                                enabled = !library.saving && !library.loading && activeId != e.id,
                            )
                        }
                    }
                }
            }
        }
    }
}
