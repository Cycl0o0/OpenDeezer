package fr.cyclooo.opendeezer

import androidx.compose.foundation.layout.*
import androidx.compose.ui.input.key.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.Tune
import androidx.compose.material3.*
import androidx.compose.runtime.*
import kotlinx.coroutines.launch
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import fr.cyclooo.opendeezer.engine.FlowMix
import fr.cyclooo.opendeezer.engine.MixGroup
import fr.cyclooo.opendeezer.engine.Track
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.ui.components.TrackRow

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun FlowScreen(player: PlayerController, back: () -> Unit) {
    val browser = rememberFlowBrowser(player)
    val mix = browser.page
    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(mix?.title?.ifBlank { "Flow" } ?: "Flow", maxLines = 1, overflow = TextOverflow.Ellipsis) },
                navigationIcon = {
                    IconButton(onClick = back) {
                        Icon(Icons.AutoMirrored.Filled.ArrowBack, stringResource(R.string.action_back))
                    }
                },
                actions = {
                    if (mix != null) {
                        TextButton(onClick = { browser.open(mix) }, enabled = browser.enabled) {
                            Text(stringResource(R.string.mix_new))
                        }
                    }
                },
            )
        },
    ) { inset ->
        LazyColumn(Modifier.fillMaxSize().padding(inset), contentPadding = PaddingValues(bottom = 84.dp)) {
            item {
                MixProgress(browser, Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp))
            }
            item {
                Box(Modifier.padding(horizontal = 16.dp)) { RecommendationButton(tv = false) }
            }
            if (mix == null && !browser.loading) {
                item {
                    TextButton(onClick = { browser.open() }, modifier = Modifier.padding(horizontal = 16.dp)) {
                        Text(stringResource(R.string.action_retry))
                    }
                }
            }
            if (mix != null) {
                item {
                    Row(
                        Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Button(onClick = { browser.play(mix, 0) }, enabled = browser.enabled) {
                            Icon(Icons.Filled.PlayArrow, contentDescription = null)
                            Spacer(Modifier.width(6.dp))
                            Text(stringResource(R.string.action_play_all))
                        }
                        if (mix.choices.isNotEmpty()) MixPicker(browser, mix)
                    }
                }
                itemsIndexed(mix.rows, key = { _, row -> row.id }) { i, row ->
                    TrackRow(
                        track = row,
                        player = player,
                        onClick = { browser.play(mix, i) },
                        onStartRadio = { player.startTrackRadio(row) },
                        trailing = {
                            IconButton(onClick = { browser.propose(mix, track = row) }, enabled = browser.controlsEnabled) {
                                Icon(Icons.Filled.Tune, stringResource(R.string.mix_feedback_for, row.name))
                            }
                        },
                    )
                }
            }
        }
        MixDialogs(browser)
    }
}

@Composable
internal fun MixProgress(browser: FlowBrowser, modifier: Modifier = Modifier) {
    val message = browser.notice
    if (browser.loading || browser.working || browser.discovering && message == null) {
        LinearProgressIndicator(modifier)
    } else if (message != null) {
        Text(
            stringResource(message),
            modifier.semantics { liveRegion = LiveRegionMode.Polite },
            style = MaterialTheme.typography.bodyMedium,
        )
    }
}

@Composable
internal fun MixPicker(browser: FlowBrowser, mix: FlowMix) {
    var expanded by remember(mix) { mutableStateOf(false) }
    Box {
        OutlinedButton(enabled = browser.controlsEnabled, onClick = { expanded = true }) {
            Text(stringResource(R.string.mix_choose))
        }
        DropdownMenu(expanded = expanded, onDismissRequest = { expanded = false }) {
            mix.choices.forEach { choice ->
                DropdownMenuItem(
                    text = { Text(choice.title) },
                    onClick = { expanded = false; browser.open(mix, choice) },
                )
                DropdownMenuItem(
                    text = { Text(stringResource(R.string.mix_review, choice.title)) },
                    leadingIcon = { Icon(Icons.Filled.Tune, null) },
                    onClick = { expanded = false; browser.inspect(mix, choice) },
                )
            }
        }
    }
}

@Composable
private fun MixSection(title: String, groups: List<MixGroup>) {
    Text(title, style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(top = 12.dp))
    if (groups.isEmpty()) Text(stringResource(R.string.mix_none))
    groups.forEach { group ->
        val state = if (group.enabled) R.string.mix_on else R.string.mix_off
        Column(Modifier.fillMaxWidth().padding(vertical = 6.dp)) {
            Text(group.title, style = MaterialTheme.typography.bodyLarge)
            Text(
                if (group.edited) stringResource(R.string.mix_edited, stringResource(state)) else stringResource(state),
                style = MaterialTheme.typography.bodySmall,
            )
        }
    }
}

@Composable
internal fun MixDialogs(browser: FlowBrowser) {
    val mix = browser.page ?: return
    val change = browser.proposal
    val review = browser.review
    val dismiss = remember(change, review) { FocusRequester() }
    // A held D-pad centre press can generate another click. Focus the safe
    // action when entering a modal, including the second step of a reset.
    if (change != null) {
        val track = change.track
        AlertDialog(
            onDismissRequest = { browser.cancel(change) },
            title = { Text(track?.name ?: stringResource(R.string.mix_reset_title, change.settings!!.choice.title)) },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState())) {
                    if (track != null) {
                        Text(track.artistLine)
                        Spacer(Modifier.height(12.dp))
                    }
                    Text(stringResource(if (track != null) R.string.mix_feedback_body else R.string.mix_reset_body))
                }
            },
            dismissButton = {
                TextButton({ browser.cancel(change) }, Modifier.focusRequester(dismiss)) {
                    Text(stringResource(R.string.action_close))
                }
            },
            confirmButton = {
                if (track == null) {
                    TextButton(onClick = { browser.confirm(change) }) { Text(stringResource(R.string.mix_reset)) }
                } else {
                    TextButton(onClick = { browser.confirm(change, block = false) }) {
                        Text(stringResource(R.string.mix_allow))
                    }
                    TextButton(onClick = { browser.confirm(change, block = true) }) {
                        Text(stringResource(R.string.mix_ban))
                    }
                }
            },
        )
    } else if (review != null) {
        val scroll = rememberScrollState()
        val scope = rememberCoroutineScope()
        AlertDialog(
            modifier = Modifier.onPreviewKeyEvent {
                val dy = when (it.key) {
                    Key.DirectionDown -> 1
                    Key.DirectionUp -> -1
                    else -> 0
                }
                if (dy == 0 || it.type != KeyEventType.KeyDown) false
                else {
                    val target = (scroll.value + dy * scroll.viewportSize / 2).coerceIn(0, scroll.maxValue)
                    if (target == scroll.value) false else {
                        scope.launch { scroll.scrollTo(target) }
                        true
                    }
                }
            },
            onDismissRequest = browser::dismissReview,
            title = { Text(review.choice.title) },
            text = {
                Column(Modifier.heightIn(max = 360.dp).verticalScroll(scroll)) {
                    MixSection(stringResource(R.string.mix_included), review.included)
                    MixSection(stringResource(R.string.mix_excluded), review.excluded)
                }
            },
            confirmButton = {
                TextButton(browser::dismissReview, Modifier.focusRequester(dismiss)) {
                    Text(stringResource(R.string.action_close))
                }
            },
            dismissButton = {
                if (review.canReset) {
                    TextButton(onClick = { browser.propose(mix, settings = review) }) {
                        Text(stringResource(R.string.mix_reset))
                    }
                }
            },
        )
    }
    if (change != null || review != null) {
        LaunchedEffect(dismiss) { withFrameNanos { }; runCatching { dismiss.requestFocus() } }
    }
}
