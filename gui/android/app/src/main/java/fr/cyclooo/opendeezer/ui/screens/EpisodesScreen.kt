package fr.cyclooo.opendeezer.ui.screens

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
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
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.CheckCircle
import androidx.compose.material.icons.filled.PauseCircle
import androidx.compose.material.icons.filled.PlayCircle
import androidx.compose.material.icons.filled.RadioButtonUnchecked
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import fr.cyclooo.opendeezer.PodcastLibraryState
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.RefreshEpisodeProgress
import fr.cyclooo.opendeezer.activeEpisode
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Episode
import fr.cyclooo.opendeezer.engine.Podcast
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.rememberPodcasts
import fr.cyclooo.opendeezer.ui.DeezerLinkMenuButton
import fr.cyclooo.opendeezer.ui.components.Artwork
import fr.cyclooo.opendeezer.ui.components.CenteredMessage
import fr.cyclooo.opendeezer.ui.components.LoadError
import fr.cyclooo.opendeezer.ui.components.formatDuration

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun EpisodesScreen(
    podcastId: String,
    podcastName: String,
    player: PlayerController,
    onBack: () -> Unit,
) {
    val library = rememberPodcasts(false)
    val shelf = library.shelf
    var attempt by remember(library, podcastId) { mutableIntStateOf(0) }
    var episodes by remember(library, podcastId) { mutableStateOf<List<Episode>?>(null) }
    var failed by remember(library, podcastId) { mutableStateOf(false) }
    var loading by remember(library, podcastId) { mutableStateOf(true) }
    LaunchedEffect(library, podcastId, attempt) {
        loading = true
        val loaded = Engine.podcastEpisodesOrNull(podcastId)
        if (loaded == null) {
            failed = true
        } else {
            failed = false
            episodes = loaded
        }
        loading = false
    }
    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(podcastName, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                navigationIcon = {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = stringResource(R.string.action_back))
                    }
                },
                actions = {
                    if (shelf != null && podcastName.isNotBlank()) {
                        val following = shelf.follows(podcastId)
                        TextButton(
                            enabled = !library.saving && !library.loading,
                            onClick = {
                                val show = Podcast(podcastId, podcastName, "", episodes?.firstOrNull()?.artworkUrl.orEmpty(), 0)
                                library.edit(shelf, shelf.followRequest(show))
                            },
                        ) { Text(stringResource(if (following) R.string.library_unfollow else R.string.library_follow)) }
                    } else if (library.failed) {
                        TextButton(onClick = { library.load(false) }) { Text(stringResource(R.string.action_retry)) }
                    }
                    DeezerLinkMenuButton("show", podcastId)
                },
            )
        },
    ) { padding ->
        Box(Modifier.fillMaxSize().padding(padding)) {
            val list = episodes
            when {
                loading && list == null -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator()
                }
                failed && list.isNullOrEmpty() -> LoadError(onRetry = { attempt++ })
                list.isNullOrEmpty() -> CenteredMessage(stringResource(R.string.episodes_none))
                else -> EpisodeList(list, player, library)
            }
        }
    }
}

@Composable
internal fun podcastStatus(e: Episode, library: PodcastLibraryState): String? {
    val progress = library.shelf?.progress?.get(e.id) ?: return null
    if (progress.played) return stringResource(R.string.pod_played)
    val ms = progress.resume(e.durationMs)
    return if (ms > 0) stringResource(R.string.resume_named, formatDuration(ms)) else null
}

@Composable
internal fun EpisodeList(list: List<Episode>, player: PlayerController, library: PodcastLibraryState) {
    val shelf = library.shelf
    val asTracks = remember(list) { list.map { it.asTrack() } }
    val state by player.state.collectAsState()
    val activeId = state.activeEpisode()
    val latest = list === shelf?.latest
    RefreshEpisodeProgress(library, activeId, latest)
    LazyColumn(Modifier.fillMaxSize()) {
        itemsIndexed(list, key = { i, e -> if (latest) e.id else "$i-${e.id}" }) { index, e ->
            Row(
                Modifier.fillMaxWidth().padding(end = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Row(
                    Modifier
                        .weight(1f)
                        .clickable {
                            if (library.active()) {
                                if (player.state.value.activeEpisode() == e.id) player.togglePause()
                                else player.playQueue(asTracks, index)
                            }
                        }
                        .padding(start = 16.dp, top = 8.dp, bottom = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Artwork(e.artworkUrl, Modifier.size(52.dp), corner = 6)
                    Spacer(Modifier.width(12.dp))
                    Column(Modifier.weight(1f)) {
                        Text(
                            e.title,
                            style = MaterialTheme.typography.bodyLarge,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                        val meta = listOfNotNull(
                            e.podcastName.takeIf { it.isNotBlank() },
                            podcastStatus(e, library),
                            e.releaseDate.ifBlank { null },
                            if (e.durationMs > 0) formatDuration(e.durationMs) else null,
                        ).joinToString(" · ")
                        if (meta.isNotBlank()) {
                            Text(
                                meta,
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                    }
                    Spacer(Modifier.width(8.dp))
                    Icon(
                        if (activeId == e.id && state.isPlaying) Icons.Filled.PauseCircle else Icons.Filled.PlayCircle,
                        contentDescription = stringResource(if (activeId == e.id && state.isPlaying) R.string.action_pause else R.string.action_play),
                        tint = MaterialTheme.colorScheme.primary,
                    )
                }
                if (shelf != null) {
                    val played = shelf.progress[e.id]?.played == true
                    val label = stringResource(if (played) R.string.pod_unplay else R.string.pod_played_action)
                    IconButton(
                        enabled = !library.saving && !library.loading && activeId != e.id,
                        onClick = {
                            if (player.state.value.activeEpisode() != e.id) {
                                library.edit(shelf, shelf.playedRequest(e.id))
                            }
                        },
                    ) {
                        Icon(if (played) Icons.Filled.CheckCircle else Icons.Filled.RadioButtonUnchecked, label)
                    }
                }
                DeezerLinkMenuButton("episode", e.id)
            }
        }
        item { Spacer(Modifier.height(96.dp)) }
    }
}
