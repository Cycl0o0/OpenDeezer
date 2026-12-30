@file:OptIn(androidx.compose.foundation.layout.ExperimentalLayoutApi::class)

package fr.cyclooo.opendeezer

import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.rememberScrollState
import android.text.format.Formatter
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import fr.cyclooo.opendeezer.engine.*
import kotlin.coroutines.coroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import org.json.JSONObject

internal class ShelfAccess(val listener: String, val show: (ShelfSource?) -> Unit)
internal val LocalShelf = staticCompositionLocalOf<ShelfAccess?> { null }

@Composable
internal fun ShelfHost(vm: AppViewModel, tv: Boolean, content: @Composable () -> Unit) {
    val owner = vm.savedListener
    val enabled = !vm.busy && owner.isNotBlank() &&
        (vm.stage == AuthStage.READY || vm.stage == AuthStage.NO_INTERNET)
    val access = remember(owner, vm.stage, vm.profileGeneration, enabled) {
        if (!enabled) null else ShelfAccess(owner) { source ->
            if (!vm.busy && owner == vm.savedListener) vm.openShelf(source)
        }
    }
    val exports = vm.exports?.takeIf { !vm.busy && vm.stage == AuthStage.READY }
    CompositionLocalProvider(LocalFileTransfers provides exports, LocalShelf provides access) {
        content()
        if (exports != null && exports.visible) key(exports) { FileDialog(exports, tv) }
        val pending by DownloadNetwork.approval.collectAsState()
        pending?.let { prompt ->
            if (vm.busy || vm.stage != AuthStage.READY) {
                LaunchedEffect(prompt) { DownloadNetwork.answer(prompt, false) }
            } else key(prompt) {
                MeteredConfirmation(prompt, tv)
            }
        }
        if (access != null && vm.shelfOpen) {
            key(access) {
                ShelfDialog(vm, owner, tv, vm::closeShelf)
            }
        }
    }
}

@Composable
internal fun ShelfEntry() {
    val access = LocalShelf.current ?: return
    Button(onClick = { access.show(null) }) { Text(stringResource(R.string.shelf_title)) }
}

@Composable
private fun MeteredConfirmation(prompt: MeteredRequest, tv: Boolean) {
    fun decide(allow: Boolean) = DownloadNetwork.answer(prompt, allow)
    val cancel = remember { FocusRequester() }
    DisposableEffect(prompt) { onDispose { decide(false) } }
    Dialog(onDismissRequest = { decide(false) }) {
        Surface(shape = MaterialTheme.shapes.large) {
            Column(
                Modifier.padding(24.dp).verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(14.dp),
            ) {
                Text(stringResource(R.string.data_metered), style = MaterialTheme.typography.titleLarge)
                Text(prompt.name, maxLines = 2, overflow = TextOverflow.Ellipsis)
                Text(stringResource(R.string.data_unknown))
                ShelfButton(R.string.action_cancel, tv, modifier = Modifier.focusRequester(cancel)) { decide(false) }
                ShelfButton(R.string.data_continue, tv) { decide(true) }
            }
        }
        LaunchedEffect(prompt) { if (tv) runCatching { cancel.requestFocus() } }
    }
}

@Composable
private fun ShelfDialog(vm: AppViewModel, owner: String, tv: Boolean, close: () -> Unit) {
    val scope = rememberCoroutineScope()
    val reader = remember(owner) { ShelfReader(owner, Engine::savedCall) }
    var state by remember { mutableStateOf(ShelfState()) }
    var working by remember { mutableStateOf(false) }
    var polling by remember { mutableStateOf<Job?>(null) }
    var checking by remember { mutableStateOf<Job?>(null) }
    var changed by remember { mutableStateOf(false) }
    val session = remember { vm.profileGeneration }
    val initialStage = remember { vm.stage }
    var opened by remember { mutableStateOf<String?>(null) }
    var deleting by remember { mutableStateOf<ShelfSource?>(null) }
    val online = vm.stage == AuthStage.READY
    val canSave = online && vm.player.premium

    fun valid() = !vm.busy && vm.shelfOpen && vm.savedListener == owner &&
        session == vm.profileGeneration && vm.stage == initialStage
    fun send(cmd: JSONObject) {
        if (!valid() || working) return
        val action = cmd.getString("action")
        if (cmd.has("job") && (state.job?.token != cmd.getString("job") || state.job?.pending != true)) return
        if (action == "start" && (state.job?.status != "ready" || !canSave)) return
        if (action == "prepare" && !canSave) return
        // Explicit transfer actions take precedence over a delayed Play check.
        checking?.cancel()
        checking = null
        changed = false
        working = true
        polling?.cancel()
        polling = scope.launch {
            reader.read(cmd, state.lists) { next ->
                if (valid()) {
                    state = next
                    working = false
                    if (next.job?.active != true) vm.player.refreshOfflineIds()
                }
            }
            if (valid()) vm.updateSavedTracks(owner)
        }
    }

    LaunchedEffect(Unit) {
        val source = vm.takeShelfRequest()
        send(if (source != null && canSave) source.command("prepare") else request("status"))
    }

    fun play(list: ShelfList, row: Int) {
        if (!valid() || checking != null || working || deleting != null || opened != list.source.key) return
        val unchanged = vm.player.savedPlaybackGuard()
        changed = false
        checking = scope.launch(start = CoroutineStart.LAZY) {
            try {
                val fresh = try {
                    reader.snapshot()
                } catch (_: Exception) {
                    coroutineContext.ensureActive()
                    emptyList()
                }
                coroutineContext.ensureActive()
                if (!valid() || opened != list.source.key) return@launch
                // The verified read may also have removed a damaged entry
                // from the cold-start cache browser beneath this dialog.
                vm.updateSavedTracks(owner)
                val current = fresh.singleOrNull { it.source.key == list.source.key }
                val offset = current?.resolve(list, row)
                if (current != null && offset != null && unchanged() &&
                    vm.playSaved(owner, current.queue, offset)
                ) {
                    close()
                } else {
                    // A terminal poll may already have published a newer snapshot.
                    if (state.lists.any { it === list }) state = state.copy(lists = fresh)
                    if (current == null) opened = null
                    changed = true
                }
            } finally {
                if (checking === coroutineContext[Job]) checking = null
            }
        }
        checking?.start()
    }

    val selected = state.lists.firstOrNull { it.source.key == opened }
    fun back() {
        checking?.cancel()
        checking = null
        changed = false
        when {
            deleting != null -> deleting = null
            opened != null -> opened = null
            else -> close()
        }
    }

    Dialog(onDismissRequest = ::back, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        Surface(
            modifier = Modifier.fillMaxWidth(if (tv) .88f else .96f).widthIn(max = 800.dp)
                .fillMaxHeight(if (tv) .90f else .88f),
            shape = MaterialTheme.shapes.large,
        ) {
            val focus = remember { FocusRequester() }
            val scroll = rememberLazyListState()
            // The changing transfer header must not take focus away while a
            // listener browses the song list with the remote.
            LaunchedEffect(opened, deleting, if (opened == null) state.job?.status else null) {
                if (tv) runCatching { focus.requestFocus() }
                scroll.scrollToItem(0)
            }
            Column(Modifier.padding(horizontal = if (tv) 28.dp else 16.dp, vertical = 12.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(
                        selected?.source?.label() ?: stringResource(R.string.shelf_title),
                        style = MaterialTheme.typography.titleLarge,
                        modifier = Modifier.weight(1f).semantics { heading() },
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                    ShelfButton(if (opened == null) R.string.action_close else R.string.action_back, tv, modifier = Modifier.focusRequester(focus)) { back() }
                }
                HorizontalDivider()
                if (changed) Text(
                    stringResource(R.string.shelf_reselect),
                    modifier = Modifier.padding(vertical = 8.dp).semantics { liveRegion = LiveRegionMode.Polite },
                )
                LazyColumn(
                    modifier = Modifier.weight(1f),
                    verticalArrangement = Arrangement.spacedBy(if (tv) 12.dp else 6.dp),
                    contentPadding = PaddingValues(vertical = 12.dp),
                ) {
                    val target = deleting
                    if (target != null) {
                        item {
                            Text(stringResource(R.string.shelf_remove), style = MaterialTheme.typography.titleMedium)
                            Text(target.label())
                            Text(stringResource(R.string.shelf_shared))
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                                ShelfButton(R.string.action_cancel, tv) { deleting = null }
                                ShelfButton(R.string.action_remove, tv, enabled = !working) {
                                    deleting = null
                                    opened = null
                                    send(target.command("forget"))
                                }
                            }
                        }
                    } else {
                        val job = state.job
                        if (working || checking != null) item { LinearProgressIndicator(Modifier.fillMaxWidth()) }
                        if (job != null && job.status !in listOf("idle", "ok")) {
                            item("transfer") { Transfer(job, tv, working, canSave, ::send) }
                        }
                        if (selected == null) {
                            if (state.lists.isEmpty() && job?.status in listOf("idle", "ok")) {
                                item { Text(stringResource(if (online) R.string.shelf_hint else R.string.tracklist_empty)) }
                            }
                            itemsIndexed(state.lists, key = { _, list -> list.source.key }) { _, list ->
                                ShelfLine(list.source.label(), list.summary(), tv) { opened = list.source.key }
                            }
                            item {
                                ShelfButton(R.string.action_refresh, tv, enabled = !working) { send(request("status")) }
                            }
                        } else {
                            item {
                                Text(selected.summary(), style = MaterialTheme.typography.bodyLarge)
                                FlowRow(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                                    ShelfButton(R.string.action_play_all, tv, enabled = !working && selected.queue.isNotEmpty(), primary = true) {
                                        play(selected, selected.offsets.indexOf(0))
                                    }
                                    if (online) {
                                        ShelfButton(R.string.action_refresh, tv, enabled = !working && checking == null && canSave && job?.pending != true) {
                                            send(selected.source.command("prepare"))
                                        }
                                    }
                                    ShelfButton(R.string.action_remove, tv, enabled = !working && checking == null && job?.pending != true) {
                                        deleting = selected.source
                                    }
                                }
                            }
                            itemsIndexed(selected.rows) { i, row ->
                                val available = selected.offsets[i] >= 0
                                ShelfLine(row.track.name, row.track.artistLine, tv, enabled = available) {
                                    if (checking == null && !working) play(selected, i)
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

private fun request(name: String) = JSONObject().put("action", name)

@Composable
private fun ShelfSource.label() = if (kind == "liked") stringResource(R.string.home_liked) else title.ifBlank { id }

@Composable
private fun ShelfList.summary() = stringResource(
    R.string.shelf_count, queue.size, rows.size, Formatter.formatFileSize(LocalContext.current, size),
)

@Composable
internal fun ShelfLine(title: String, subtitle: String, tv: Boolean, enabled: Boolean = true, click: () -> Unit) {
    var focused by remember { mutableStateOf(false) }
    val bg = if (tv && focused) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.surface
    Surface(color = bg, shape = MaterialTheme.shapes.small, modifier = Modifier.fillMaxWidth()) {
        Column(
            Modifier.onFocusChanged { focused = it.hasFocus }.clickable(enabled = enabled, onClick = click)
                .heightIn(min = if (tv) 64.dp else 56.dp).padding(horizontal = 12.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.Center,
        ) {
            Text(title, style = if (tv) MaterialTheme.typography.titleLarge else MaterialTheme.typography.titleMedium,
                maxLines = 2, overflow = TextOverflow.Ellipsis)
            if (subtitle.isNotBlank()) Text(subtitle, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (!enabled) Text(stringResource(R.string.shelf_pending), style = MaterialTheme.typography.labelLarge)
        }
    }
}

@Composable
internal fun ShelfButton(label: Int, tv: Boolean, modifier: Modifier = Modifier, enabled: Boolean = true, primary: Boolean = false, click: () -> Unit) {
    var focused by remember { mutableStateOf(false) }
    val style = modifier.onFocusChanged { focused = it.hasFocus }.heightIn(min = if (tv) 54.dp else 48.dp)
    val text = stringResource(label)
    // Keep the focus node mounted when a D-pad enters or leaves the button.
    val colors = when {
        tv && focused -> ButtonDefaults.buttonColors(
            containerColor = MaterialTheme.colorScheme.onSurface,
            contentColor = MaterialTheme.colorScheme.surface,
        )
        primary -> ButtonDefaults.buttonColors()
        else -> ButtonDefaults.textButtonColors()
    }
    Button(onClick = click, enabled = enabled, modifier = style, colors = colors) { Text(text) }
}

@Composable
private fun Transfer(job: ShelfJob, tv: Boolean, working: Boolean, canSave: Boolean, send: (JSONObject) -> Unit) {
    val context = LocalContext.current
    fun bytes(n: Long) = Formatter.formatFileSize(context, n)
    val source = job.json.optJSONObject("source")
    val quote = job.quote
    val metered = job.json.optBoolean("metered") && (quote?.optLong("required") ?: 0L) > 0L
    val progress = job.progress
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (source != null) {
            val title = if (source.optString("kind") == "liked") stringResource(R.string.home_liked)
                else source.optString("title").ifBlank { source.optString("id") }
            Text(title, style = MaterialTheme.typography.titleMedium, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
        Text(stringResource(if (job.oversized) R.string.shelf_full else statusLabel(job.status)))
        if (job.status == "ready" && quote != null) {
            if (metered) Text(stringResource(R.string.data_warning, bytes(quote.getLong("required"))))
            Text(stringResource(R.string.shelf_space, bytes(quote.getLong("required")), bytes(quote.getLong("available"))))
            Text(stringResource(R.string.shelf_rows, quote.getInt("rows"), quote.getInt("cached"), quote.getInt("missing")))
        }
        if (job.active) {
            val total = progress?.optInt("total") ?: 0
            if (progress != null && total > 0) {
                val count = progress.getInt("completed")
                val n = if (job.status == "estimate") progress.optLong("estimated")
                    else progress.optLong("downloaded") + progress.optLong("inFlight")
                LinearProgressIndicator(progress = { count.toFloat() / total }, modifier = Modifier.fillMaxWidth())
                Text(stringResource(R.string.shelf_count, count, total, bytes(n)))
            } else LinearProgressIndicator(Modifier.fillMaxWidth())
        }
        if (job.skipped.isNotEmpty()) {
            var show by remember(job.token) { mutableStateOf(false) }
            ShelfButton(R.string.shelf_skipped, tv) { show = !show }
            if (show) {
                // Keep the approval controls reachable with a D-pad even if
                // hundreds of tracks were skipped.
                var offset by remember(job.token) { mutableIntStateOf(0) }
                val end = minOf(offset + 8, job.skipped.size)
                Text(job.skipped.subList(offset, end).joinToString(", "), modifier = Modifier.fillMaxWidth())
                Row {
                    ShelfButton(R.string.action_previous, tv, enabled = offset > 0) { offset = maxOf(0, offset - 8) }
                    ShelfButton(R.string.action_next, tv, enabled = end < job.skipped.size) { offset = end }
                }
            }
        }
        if (job.pending) {
            FlowRow(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                if (job.status == "ready" && quote != null) {
                    ShelfButton(if (metered) R.string.data_continue else R.string.shelf_save, tv, enabled = canSave && !working, primary = true) { send(job.command("start")) }
                }
                ShelfButton(R.string.action_cancel, tv, enabled = !working) { send(job.command("cancel")) }
            }
        }
    }
}

private fun statusLabel(status: String) = when (status) {
    "estimate" -> R.string.shelf_check
    "ready" -> R.string.shelf_review
    "download" -> R.string.shelf_downloading
    "complete" -> R.string.shelf_done
    "cancelled" -> R.string.shelf_cancelled
    "full" -> R.string.shelf_full
    "size" -> R.string.shelf_size
    "offline" -> R.string.data_blocked
    "network" -> R.string.no_internet_title
    "disabled" -> R.string.offline_needs_cache
    "busy" -> R.string.shelf_busy
    "stale", "changed" -> R.string.shelf_changed
    "unavailable" -> R.string.shelf_unavailable
    "listener" -> R.string.shelf_listener
    else -> R.string.shelf_error
}