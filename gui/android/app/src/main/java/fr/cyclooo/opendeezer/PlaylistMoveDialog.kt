package fr.cyclooo.opendeezer

import android.widget.Toast
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Slider
import androidx.compose.material3.SliderDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.key as pressed
import androidx.compose.ui.input.key.onKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Track
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

// Equal rows can belong to a replacement page. Retire even an identical reload.
private class PlaylistPage(val rows: List<Track>) {
    override fun equals(other: Any?) = other is PlaylistPage && rows === other.rows
    override fun hashCode() = System.identityHashCode(rows)
}

@Composable
internal fun playlistMoveAction(
    playlist: String?,
    rows: List<Track>?,
    current: () -> Boolean,
    replace: (List<Track>?, Boolean) -> Unit,
    tv: Boolean = false,
): ((Int) -> Unit)? {
    val listener = LocalPlaylistListener.current ?: return null
    val library = LocalLibrary.current
    if (playlist == null || rows == null) return null
    val page = PlaylistPage(rows)
    val eligible = remember(page) { PlaylistMove.eligible(rows) }
    val repeated = remember(page) { PlaylistMove.repeated(rows) }
    if (!eligible) return null
    val info = library.rows?.playlists?.firstOrNull { it.id == playlist }
    if (library.loading || info?.canEdit != true || info.trackCount != rows.size) return null
    if (repeated) {
        Text(
            stringResource(R.string.playlist_move_repeated),
            Modifier.padding(horizontal = 16.dp, vertical = 6.dp),
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        return null
    }
    return key(listener, playlist, page) {
        val scope = rememberCoroutineScope()
        val context = LocalContext.current
        var draft by remember { mutableStateOf<PlaylistMove?>(null) }
        val lifecycle = LocalLifecycleOwner.current.lifecycle
        val foreground = remember(lifecycle) { lifecycle.currentStateFlow }
        fun live() = scope.isActive && foreground.value == Lifecycle.State.RESUMED &&
            listener.current() && current() &&
            !library.loading && library.rows?.editable(playlist) == true
        DisposableEffect(lifecycle) {
            val retire = LifecycleEventObserver { _, event ->
                if (event == Lifecycle.Event.ON_PAUSE) {
                    draft?.close()
                    draft = null
                }
            }
            lifecycle.addObserver(retire)
            onDispose {
                lifecycle.removeObserver(retire)
                draft?.close()
            }
        }
        draft?.let { move ->
            var destination by remember(move) { mutableIntStateOf(move.from) }
            var saving by remember(move) { mutableStateOf(false) }
            fun dismiss() {
                if (draft === move && !saving) {
                    move.close()
                    draft = null
                }
            }
            fun submit() {
                val to = destination
                if (saving || draft !== move || to == move.from || !live()) return
                saving = true
                scope.launch {
                    val result = move.save(
                        playlist, to, ::live,
                        { request, approve -> Engine.submitPlaylistForm(listener.key, request, approve) },
                        { Engine.playlistTracksOrNull(playlist)?.toList() },
                    )
                    if (draft !== move) return@launch
                    draft = null
                    if (!live() || result == null) return@launch
                    val message = when (result.status) {
                        "ok" -> null
                        "repeated" -> R.string.playlist_move_repeated
                        "changed", "limit" -> R.string.playlist_selection_changed
                        "differs" -> if (result.rows != null) R.string.playlist_move_differs else R.string.playlist_unconfirmed
                        "readonly" -> R.string.playlist_move_denied
                        else -> R.string.playlist_unconfirmed
                    }
                    if (message != null) Toast.makeText(context, message, Toast.LENGTH_LONG).show()
                    replace(result.rows, result.status == "ok")
                }
            }
            AlertDialog(
                onDismissRequest = ::dismiss,
                title = { Text(stringResource(R.string.playlist_move)) },
                text = {
                    Column(Modifier.verticalScroll(rememberScrollState())) {
                        val song = move.rows[move.from]
                        Text(song.name + " · " + song.artistLine, maxLines = 2, overflow = TextOverflow.Ellipsis)
                        val focus = remember { FocusRequester() }
                        val last = move.rows.lastIndex
                        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                            IconButton(
                                onClick = { if (!saving && destination > 0) destination-- },
                                enabled = !saving && destination > 0,
                            ) { Icon(Icons.Filled.KeyboardArrowUp, stringResource(R.string.cd_move_up)) }
                            Text(
                                stringResource(R.string.playlist_move_position, destination + 1, last + 1),
                                Modifier.weight(1f),
                                textAlign = androidx.compose.ui.text.style.TextAlign.Center,
                            )
                            IconButton(
                                onClick = { if (!saving && destination < last) destination++ },
                                enabled = !saving && destination < last,
                            ) { Icon(Icons.Filled.KeyboardArrowDown, stringResource(R.string.cd_move_down)) }
                        }
                        // In a long playlist the slider goes near the place and the arrows to it.
                        val ticks = if (last > 40) Color.Transparent else Color.Unspecified
                        // The slider does not listen to keys, and a television has nothing else.
                        val onward = if (LocalLayoutDirection.current == LayoutDirection.Ltr) Key.DirectionRight else Key.DirectionLeft
                        var focused by remember { mutableStateOf(false) }
                        val keys = Modifier
                            .onFocusChanged { focused = it.isFocused }
                            .background(
                                if (focused) MaterialTheme.colorScheme.primary.copy(alpha = 0.18f) else Color.Transparent,
                                RoundedCornerShape(8.dp),
                            )
                            .onKeyEvent { event ->
                                if (event.pressed != Key.DirectionLeft && event.pressed != Key.DirectionRight) return@onKeyEvent false
                                if (event.type == KeyEventType.KeyDown && !saving) {
                                    val step = PlaylistMove.step(event.nativeKeyEvent.repeatCount, last)
                                    destination = (destination + if (event.pressed == onward) step else -step).coerceIn(0, last)
                                }
                                true
                            }
                        Slider(
                            value = destination.toFloat(),
                            onValueChange = { destination = kotlin.math.round(it).toInt().coerceIn(0, last) },
                            valueRange = 0f..last.toFloat(),
                            steps = if (last > 200) 0 else last - 1,
                            colors = SliderDefaults.colors(activeTickColor = ticks, inactiveTickColor = ticks),
                            enabled = !saving,
                            modifier = (if (tv) keys else Modifier).focusRequester(focus),
                        )
                        LaunchedEffect(move) { if (tv) focus.requestFocus() }
                        move.preview(destination).forEachIndexed { index, track ->
                            if (index in destination - 1..destination + 1) {
                                Text(
                                    "${index + 1}. ${track.name} · ${track.artistLine}",
                                    Modifier.semantics { selected = index == destination }.padding(vertical = 3.dp),
                                    fontWeight = if (index == destination) FontWeight.Bold else FontWeight.Normal,
                                    maxLines = 1, overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                    }
                },
                dismissButton = {
                    TextButton(onClick = ::dismiss, enabled = !saving) { Text(stringResource(R.string.action_cancel)) }
                },
                confirmButton = {
                    TextButton(onClick = ::submit, enabled = !saving && destination != move.from) {
                        if (saving) CircularProgressIndicator(Modifier.size(20.dp))
                        else Text(stringResource(R.string.library_save))
                    }
                },
            )
        }
        val open: (Int) -> Unit = { index ->
            if (live() && draft == null && index in rows.indices) draft = PlaylistMove(rows, index)
        }
        open
    }
}
