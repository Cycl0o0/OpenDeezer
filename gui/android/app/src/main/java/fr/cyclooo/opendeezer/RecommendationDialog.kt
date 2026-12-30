@file:OptIn(androidx.compose.foundation.layout.ExperimentalLayoutApi::class)

package fr.cyclooo.opendeezer

import androidx.compose.foundation.focusable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.input.key.*
import androidx.compose.ui.res.stringResource
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.ArrowDropDown
import kotlinx.coroutines.launch
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import fr.cyclooo.opendeezer.engine.Engine

@Composable
internal fun RecommendationButton(tv: Boolean) {
    val library = LocalLibrary.current
    if (library.listener.isNotBlank()) {
        ReviewButton(R.string.tune_title, tv) { library.recommendationTV = tv }
    }
}

@Composable
internal fun RecommendationDialog(vm: AppViewModel, listener: String, tv: Boolean, dismiss: () -> Unit) {
    val scope = rememberCoroutineScope()
    val generation = remember { vm.profileGeneration }
    val screen = remember(listener, generation) {
        RecommendationReview(scope, {
            !vm.busy && generation == vm.profileGeneration && vm.stage == AuthStage.READY &&
                listener.isNotBlank() && Engine.libraryListener() == listener
        }) { body, current -> Engine.recommendations(listener, body, current) }
    }
    DisposableEffect(screen) {
        screen.open(ReviewTab.Included)
        onDispose { screen.close() }
    }
    if (screen.closed || vm.busy || generation != vm.profileGeneration) {
        LaunchedEffect(screen) { screen.close(); dismiss() }
        return
    }

    val page = screen.page
    val position = screen.selection
    val list = key(page?.handle) { rememberLazyListState() }
    fun back() {
        if (screen.selection != null) screen.cancel() else {
            screen.close()
            dismiss()
        }
    }

    Dialog(onDismissRequest = ::back, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        Surface(
            Modifier.widthIn(max = 780.dp).fillMaxWidth(if (tv) .88f else .96f)
                .fillMaxHeight(if (tv) .90f else .85f),
            shape = MaterialTheme.shapes.large,
        ) {
            Column(Modifier.padding(if (tv) 24.dp else 16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                if (position != null && page != null) {
                    ReviewConfirmation(screen, page, position, tv)
                } else {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Text(
                            stringResource(R.string.tune_title),
                            Modifier.weight(1f).semantics { heading() },
                            style = MaterialTheme.typography.titleLarge,
                        )
                        ReviewButton(R.string.action_close, tv, click = ::back)
                    }
                    val focus = remember { FocusRequester() }
                    var expanded by remember { mutableStateOf(false) }
                    LaunchedEffect(page, screen.loading) {
                        if (tv && !screen.loading) focus.requestFocus()
                    }
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        Box {
                            ReviewButton(screen.tab.label, tv, Modifier.focusRequester(focus),
                                enabled = !screen.loading, primary = true, menu = true) { expanded = true }
                            DropdownMenu(expanded, onDismissRequest = { expanded = false }) {
                                ReviewTab.entries.forEach { tab ->
                                    DropdownMenuItem(text = { Text(stringResource(tab.label)) }, onClick = {
                                        expanded = false
                                        if (tab != screen.tab) screen.open(tab)
                                    })
                                }
                            }
                        }
                        ReviewButton(R.string.action_refresh, tv, enabled = !screen.loading) { screen.open(screen.tab) }
                    }
                    if (screen.loading) LinearProgressIndicator(Modifier.fillMaxWidth())
                    screen.notice?.let {
                        Text(stringResource(it), Modifier.semantics { liveRegion = LiveRegionMode.Polite })
                    }
                    if (page != null) key(page.handle) { ReviewRows(screen, page, tv, list) }
                }
            }
        }
    }
}

@Composable
private fun ReviewRows(screen: RecommendationReview, page: ReviewPage, tv: Boolean, list: androidx.compose.foundation.lazy.LazyListState) {
    LazyColumn(state = list, verticalArrangement = Arrangement.spacedBy(6.dp)) {
        page.estimate?.let { item { Text(stringResource(R.string.tune_estimate, it)) } }
        if (page.rows.isEmpty()) item { Text(stringResource(R.string.mix_none)) }
        itemsIndexed(page.rows) { index, row ->
            // Use position for repeated songs. Plain text, never markup.
            val activate = row.action != null
            var focused by remember { mutableStateOf(false) }
            Surface(
                color = if (focused && tv) MaterialTheme.colorScheme.secondaryContainer else MaterialTheme.colorScheme.surface,
                shape = MaterialTheme.shapes.medium,
                modifier = Modifier.fillMaxWidth().onFocusChanged { focused = it.hasFocus }
                    .focusable(tv && !activate),
            ) {
                FlowRow(Modifier.padding(vertical = 8.dp, horizontal = 10.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    Column(Modifier.weight(1f).widthIn(min = 142.dp)) {
                        Text(row.name, style = MaterialTheme.typography.titleMedium, maxLines = 3)
                        if (row.detail.isNotEmpty()) Text(row.detail, style = MaterialTheme.typography.bodySmall, maxLines = 3)
                    }
                    if (activate) {
                        ReviewButton(if (row.action == "ban") R.string.tune_ban else R.string.tune_allow, tv) {
                            screen.review(page, index)
                        }
                    }
                }
            }
        }
        if (page.more) item { ReviewButton(R.string.action_next, tv) { screen.next(page) } }
    }
}

@Composable
private fun ReviewConfirmation(screen: RecommendationReview, page: ReviewPage, index: Int, tv: Boolean) {
    val row = page.rows[index]
    val cancel = remember { FocusRequester() }
    val scroll = rememberScrollState()
    val question = when {
        row.action == "ban" -> R.string.tune_ban_question
        screen.tab == ReviewTab.Tracks -> R.string.tune_track_question
        else -> R.string.tune_artist_question
    }
    val scope = rememberCoroutineScope()
    Column(Modifier.fillMaxSize().onPreviewKeyEvent { event ->
        // The confirmation may be longer than the display. Keep both choices
        // visible while the remote scrolls through the untruncated credits.
        val dy = when (event.key) {
            Key.DirectionDown -> 1
            Key.DirectionUp -> -1
            else -> 0
        }
        val step = (scroll.viewportSize / 2).coerceAtLeast(1)
        val target = (scroll.value + dy * step).coerceIn(0, scroll.maxValue)
        if (!tv || event.type != KeyEventType.KeyDown || dy == 0 || target == scroll.value) false
        else {
            scope.launch { scroll.scrollTo(target) }
            true
        }
    }, verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Text(stringResource(question), style = MaterialTheme.typography.titleLarge, modifier = Modifier.semantics { heading() })
        Column(
            Modifier.weight(1f).fillMaxWidth().verticalScroll(scroll),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(stringResource(screen.tab.label) + " · " + stringResource(R.string.tune_position, index + 1))
            Text(row.name, style = MaterialTheme.typography.titleMedium)
            if (row.detail.isNotEmpty()) Text(row.detail)
            Text(stringResource(R.string.tune_id, row.id), style = MaterialTheme.typography.bodySmall)
        }
        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            ReviewButton(R.string.action_cancel, tv, Modifier.focusRequester(cancel)) { screen.cancel() }
            ReviewButton(if (row.action == "ban") R.string.tune_ban else R.string.tune_allow, tv, primary = true) {
                screen.confirm(page, index)
            }
        }
    }
    // A held D-pad press must not carry the row's click into confirmation.
    LaunchedEffect(page, index) { cancel.requestFocus() }
}

@Composable
private fun ReviewButton(
    label: Int, tv: Boolean, modifier: Modifier = Modifier,
    enabled: Boolean = true, primary: Boolean = false, menu: Boolean = false, click: () -> Unit,
) {
    var focused by remember { mutableStateOf(false) }
    val colors = when {
        tv && focused -> ButtonDefaults.buttonColors(MaterialTheme.colorScheme.onSurface, MaterialTheme.colorScheme.surface)
        primary -> ButtonDefaults.buttonColors()
        else -> ButtonDefaults.outlinedButtonColors()
    }
    OutlinedButton(
        onClick = click, enabled = enabled, colors = colors,
        modifier = modifier.heightIn(min = if (tv) 54.dp else 48.dp)
            .onFocusChanged { focused = it.isFocused },
    ) {
        Text(stringResource(label), Modifier.weight(1f, fill = false))
        if (menu) Icon(Icons.Default.ArrowDropDown, contentDescription = null)
    }
}
