package fr.cyclooo.opendeezer.ui.screens

import fr.cyclooo.opendeezer.ShelfEntry
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.CloudOff
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Track
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.ui.components.PlayerBar
import fr.cyclooo.opendeezer.ui.components.SectionHeader
import fr.cyclooo.opendeezer.ui.components.TrackRow

/**
 * Shown when sign-in fails because the device is offline (engine login kind 2).
 * Unlike the login screen it keeps the saved ARL: [onRetry] re-attempts the same
 * credentials so a recovered connection lands the user straight back in the app.
 *
 * [offlineTracks] are the cached tracks the engine can play without a session.
 * When there are any they are listed under the message and [onPlayOffline]
 * plays from the tapped one; the player bar then gives pause and skip. With
 * none, the screen is the message and Retry alone.
 */
@Composable
fun NoInternetScreen(
    busy: Boolean,
    onRetry: () -> Unit,
    offlineTracks: List<Track>,
    player: PlayerController,
    onPlayOffline: (index: Int) -> Unit,
) {
    if (offlineTracks.isEmpty()) {
        Column(
            Modifier.fillMaxSize().padding(32.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.Center,
        ) {
            NoInternetMessage(busy, onRetry)
        }
        return
    }

    val playerState by player.state.collectAsState()
    Column(Modifier.fillMaxSize()) {
        LazyColumn(Modifier.fillMaxWidth().weight(1f)) {
            item {
                Column(
                    Modifier.fillMaxWidth().padding(32.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                ) {
                    NoInternetMessage(busy, onRetry)
                }
            }
            item { SectionHeader(stringResource(R.string.settings_cached_tracks)) }
            item {
                Text(
                    stringResource(R.string.no_internet_cached_caption),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(start = 16.dp, end = 16.dp, bottom = 8.dp),
                )
            }
            itemsIndexed(offlineTracks, key = { i, t -> "$i-${t.id}" }) { index, track ->
                TrackRow(track = track, onClick = { onPlayOffline(index) })
            }
        }
        // Renders nothing until something plays. No Now Playing screen here.
        PlayerBar(
            state = playerState,
            onOpen = null,
            onToggle = player::togglePause,
            onNext = player::next,
            onPrev = player::prev,
        )
    }
}

/** The icon, message and Retry button, laid out by the caller's Column. */
@Composable
private fun NoInternetMessage(busy: Boolean, onRetry: () -> Unit) {
    Icon(
        Icons.Filled.CloudOff,
        contentDescription = null,
        tint = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.size(64.dp),
    )
    Spacer(Modifier.height(16.dp))
    Text(
        stringResource(R.string.no_internet_title),
        style = MaterialTheme.typography.headlineSmall,
    )
    Spacer(Modifier.height(8.dp))
    Text(
        stringResource(R.string.no_internet_body),
        style = MaterialTheme.typography.bodyMedium,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        textAlign = TextAlign.Center,
    )
    Spacer(Modifier.height(24.dp))
    if (busy) {
        CircularProgressIndicator()
    } else {
        Button(onClick = onRetry) { Text(stringResource(R.string.action_retry)) }
        ShelfEntry()
    }
}
