package fr.cyclooo.opendeezer.tv

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import fr.cyclooo.opendeezer.AppViewModel
import fr.cyclooo.opendeezer.ShelfHost
import fr.cyclooo.opendeezer.ShelfEntry
import fr.cyclooo.opendeezer.LocalShelf
import fr.cyclooo.opendeezer.AuthStage
import fr.cyclooo.opendeezer.ListenerLibrary
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Engine

/**
 * Android TV root. Switches on the shared [AppViewModel.stage] just like the
 * phone app, but renders 10-foot, D-pad-focusable screens.
 */
@Composable
fun TvApp(vm: AppViewModel) {
    ShelfHost(vm, tv = true) {
        Box(Modifier.fillMaxSize()) {
            when (vm.stage) {
                AuthStage.LOADING -> Centered { CircularProgressIndicator() }
                AuthStage.NEEDS_LOGIN -> TvLoginScreen(
                    busy = vm.busy,
                    error = vm.loginError,
                    onArl = { arl, auto -> vm.login(arl, auto = auto) },
                )
                AuthStage.NO_INTERNET ->
                    if (vm.offlineTracks.isEmpty() && LocalShelf.current == null) {
                        Centered { TvNoInternetMessage(vm) }
                    } else {
                        // The song rows ask for the library, also when nobody is logged in.
                        ListenerLibrary(vm) { TvNoInternetWithCache(vm) }
                    }
                AuthStage.READY -> ListenerLibrary(vm) { TvRootScreen(vm) }
            }
        }
    }
}

@Composable
private fun Centered(content: @Composable () -> Unit) {
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { content() }
}

// [titleColor] unspecified keeps the plain screen as it was; the cached-tracks
// variant passes white, like the rest of the TV UI.
@Composable
private fun TvNoInternetMessage(
    vm: AppViewModel,
    modifier: Modifier = Modifier,
    titleColor: Color = Color.Unspecified,
) {
    Column(
        modifier,
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Text(
            stringResource(R.string.no_internet_title),
            style = MaterialTheme.typography.headlineSmall,
            color = titleColor,
        )
        Text(
            stringResource(R.string.no_internet_body),
            style = MaterialTheme.typography.bodyLarge,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        // Keeps the saved ARL; re-runs the same launch sign-in path.
        if (vm.busy) {
            CircularProgressIndicator()
        } else {
            Button(onClick = { vm.retry() }) { Text(stringResource(R.string.action_retry)) }
            ShelfEntry()
        }
    }
}

/**
 * The No-Internet screen when the engine has cached tracks it can play without
 * a session: the same message and Retry, then the tracks. Choosing one plays
 * from there down the list; the now-playing bar gives pause and skip.
 */
@Composable
private fun TvNoInternetWithCache(vm: AppViewModel) {
    val player = vm.player
    val playerState by player.state.collectAsStateWithLifecycle()

    Box(Modifier.fillMaxSize()) {
        LazyColumn(
            Modifier.fillMaxSize().padding(
                start = 48.dp,
                end = 48.dp,
                top = 40.dp,
                bottom = if (playerState.current != null) 108.dp else 0.dp,
            ),
            verticalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            item {
                TvNoInternetMessage(
                    vm,
                    modifier = Modifier.fillMaxWidth().padding(bottom = 24.dp),
                    titleColor = Color.White,
                )
            }
            item { TvSectionTitle(stringResource(R.string.settings_cached_tracks)) }
            item {
                Text(
                    stringResource(R.string.no_internet_cached_caption),
                    color = TvPalette.TextDim,
                    style = MaterialTheme.typography.bodyMedium,
                    modifier = Modifier.padding(vertical = 8.dp),
                )
            }
            itemsIndexed(vm.offlineTracks) { index, track ->
                TvTrackRow(track, onClick = { vm.playOffline(index) })
            }
        }

        playerState.current?.let { cur ->
            TvNowPlayingBar(
                track = cur,
                isPlaying = playerState.isPlaying,
                errored = playerState.state == Engine.ERROR,
                positionMs = playerState.positionMs,
                durationMs = playerState.durationMs,
                onPlayPause = { player.togglePause() },
                onNext = { player.next() },
                onPrev = { player.prev() },
                modifier = Modifier.align(Alignment.BottomCenter),
            )
        }
    }
}
