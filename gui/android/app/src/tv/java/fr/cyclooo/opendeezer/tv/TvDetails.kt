package fr.cyclooo.opendeezer.tv

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.focusable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Album
import fr.cyclooo.opendeezer.engine.Artist
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Track
import fr.cyclooo.opendeezer.engine.TrackDetails
import fr.cyclooo.opendeezer.ui.screens.SongFact
import fr.cyclooo.opendeezer.ui.screens.songCredits
import fr.cyclooo.opendeezer.ui.screens.songFacts

/** Completed-load wrapper: no value yet is "loading", null details are "failed". */
private class SongLoad(val details: TrackDetails?)

/**
 * Where a song comes from and who made it. The album and the artists open their
 * pages. Every line takes the focus, which is how a D-pad scrolls.
 */
@Composable
internal fun TvSongDetails(
    track: Track,
    onAlbum: (Album) -> Unit,
    onArtist: (Artist) -> Unit,
    onDismiss: () -> Unit,
) {
    val load by produceState<SongLoad?>(null, track.id) {
        value = SongLoad(Engine.trackDetails(track.id))
    }
    val close = remember { FocusRequester() }
    val first = remember { FocusRequester() }
    Dialog(onDismissRequest = onDismiss, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        Column(
            Modifier
                .width(560.dp)
                .heightIn(max = 480.dp)
                .clip(RoundedCornerShape(18.dp))
                .background(TvPalette.CardIdle)
                .padding(32.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            Column {
                Text(
                    track.name.ifBlank { stringResource(R.string.unknown_title) },
                    style = MaterialTheme.typography.headlineSmall,
                    fontWeight = FontWeight.Bold,
                    color = Color.White,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.semantics { heading() },
                )
                if (track.artistLine.isNotBlank()) {
                    Text(
                        track.artistLine,
                        style = MaterialTheme.typography.titleMedium,
                        color = TvPalette.TextDim,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            val details = load?.details
            when {
                load == null -> CircularProgressIndicator(color = TvPalette.Purple)
                details == null -> Text(
                    stringResource(R.string.song_details_failed),
                    style = MaterialTheme.typography.bodyLarge,
                    color = TvPalette.TextDim,
                )
                else -> {
                    val facts = songFacts(details, onAlbum, onArtist)
                    val credits = songCredits(details)
                    LazyColumn(Modifier.weight(1f, fill = false)) {
                        itemsIndexed(facts) { i, fact ->
                            TvFact(fact, if (i == 0) Modifier.focusRequester(first) else Modifier)
                        }
                        if (credits.isNotEmpty()) item {
                            Text(
                                stringResource(R.string.section_credits),
                                style = MaterialTheme.typography.titleLarge,
                                fontWeight = FontWeight.Bold,
                                color = Color.White,
                                modifier = Modifier
                                    .padding(start = 14.dp, top = 16.dp, bottom = 6.dp)
                                    .semantics { heading() },
                            )
                        }
                        itemsIndexed(credits) { _, credit -> TvFact(credit) }
                    }
                }
            }
            TvPill(stringResource(R.string.action_close), onClick = onDismiss, focusRequester = close)
        }
        LaunchedEffect(Unit) { runCatching { close.requestFocus() } }
        LaunchedEffect(load) { if (load?.details != null) runCatching { first.requestFocus() } }
    }
}

@Composable
private fun TvFact(fact: SongFact, modifier: Modifier = Modifier) {
    var focused by remember { mutableStateOf(false) }
    val bg = when {
        !focused -> Color.Transparent
        fact.open != null -> TvPalette.Purple
        else -> TvPalette.Purple.copy(alpha = 0.18f)
    }
    Column(
        modifier
            .fillMaxWidth()
            .onFocusChanged { focused = it.isFocused }
            .clip(RoundedCornerShape(10.dp))
            .background(bg)
            .then(
                if (fact.open != null) Modifier.clickable(role = Role.Button, onClick = fact.open)
                else Modifier.focusable().semantics(mergeDescendants = true) {},
            )
            .padding(horizontal = 14.dp, vertical = 8.dp),
    ) {
        Text(
            fact.name,
            style = MaterialTheme.typography.labelLarge,
            color = if (focused) Color.White else TvPalette.TextDim,
        )
        Text(
            fact.value,
            style = MaterialTheme.typography.titleMedium,
            color = if (fact.open != null && !focused) TvPalette.Accent else Color.White,
        )
    }
}
