@file:OptIn(androidx.compose.foundation.layout.ExperimentalLayoutApi::class)

package fr.cyclooo.opendeezer

import androidx.compose.foundation.background
import androidx.compose.foundation.focusable
import androidx.compose.foundation.selection.toggleable
import androidx.compose.ui.semantics.Role

import android.text.format.Formatter
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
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
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties

internal val LocalFileTransfers = staticCompositionLocalOf<FileTransfers?> { null }

private fun qualityText(number: Int) = when (number) {
    2 -> R.string.quality_desc_flac
    1 -> R.string.quality_desc_high
    else -> R.string.quality_desc_normal
}

private fun problem(code: String) = when (code) {
    "network_policy" -> R.string.data_blocked
    "premium" -> R.string.download_requires_premium
    "preview" -> R.string.files_preview
    "permission", "storage" -> R.string.files_storage
    "full" -> R.string.files_full
    "unknown" -> R.string.files_check
    "changed" -> R.string.shelf_changed
    else -> R.string.download_failed_generic
}

private fun stateLabel(state: String, code: String) = when (state) {
    "queued" -> R.string.shelf_pending
    "running" -> R.string.shelf_downloading
    "completed" -> R.string.shelf_done
    "canceled" -> R.string.shelf_cancelled
    "saving" -> R.string.files_saving
    "storage" -> R.string.files_storage
    else -> problem(code)
}

@Composable
private fun summary(job: FileJob): String {
    val label = when {
        job.live -> stateLabel(job.state, job.code)
        job.saving -> R.string.files_saving
        job.unsaved > 0 -> R.string.files_storage
        else -> stateLabel(job.state, job.code)
    }
    val status = stringResource(label)
    if (job.count == 0) return status
    return stringResource(R.string.shelf_count, job.finished, job.count, status)
}

@Composable
internal fun FileDialog(session: FileTransfers, tv: Boolean) {
    val draft = session.draft
    val job = session.current
    val canAct = session.ready && !session.busy
    val close = remember { FocusRequester() }
    val list = rememberLazyListState()
    val page = session.offset
    Dialog(onDismissRequest = { session.back() }, properties = DialogProperties(usePlatformDefaultWidth = false)) {
        Surface(
            Modifier.widthIn(max = 760.dp).fillMaxWidth(if (tv) .88f else .96f)
                .fillMaxHeight(if (tv) .90f else .88f),
            shape = MaterialTheme.shapes.large,
        ) {
            Column(Modifier.padding(horizontal = if (tv) 28.dp else 16.dp, vertical = 12.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(
                        draft?.source?.title ?: job?.title ?: stringResource(R.string.settings_downloads),
                        Modifier.weight(1f).semantics { heading() },
                        style = MaterialTheme.typography.titleLarge, maxLines = 2, overflow = TextOverflow.Ellipsis,
                    )
                    ShelfButton(if (job == null) R.string.action_close else R.string.action_back,
                        tv, Modifier.focusRequester(close)) { session.back() }
                }
                HorizontalDivider()
                if (session.busy || !session.ready && session.error.isEmpty()) LinearProgressIndicator(Modifier.fillMaxWidth())
                LazyColumn(
                    Modifier.fillMaxWidth().weight(1f), state = list,
                    contentPadding = PaddingValues(vertical = 12.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    if (session.error.isNotBlank()) item {
                        Text(stringResource(problem(session.error)), color = MaterialTheme.colorScheme.error)
                    }
                    when {
                        draft != null -> {
                            item {
                                Text(stringResource(R.string.download_folder_title), style = MaterialTheme.typography.labelLarge)
                                Text(remember(draft.tree) { session.label(draft.tree) })
                                Text(stringResource(R.string.files_copies), color = MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                            item {
                                ChoiceRow(R.string.files_quality, qualityText(draft.quality), tv, !session.busy) {
                                    session.edit(draft, draft.copy(quality = (draft.quality + 1) % 3))
                                }
                            }
                            item {
                                val pattern = when (draft.naming) {
                                    1 -> R.string.files_numbered
                                    2 -> R.string.files_detailed
                                    else -> R.string.files_default
                                }
                                ChoiceRow(R.string.files_naming, pattern, tv, !session.busy) {
                                    session.edit(draft, draft.copy(naming = (draft.naming + 1) % 3))
                                }
                            }
                            item {
                                FileSwitch(R.string.files_tags, draft.tags, tv, !session.busy) {
                                    session.edit(draft, draft.copy(tags = !draft.tags))
                                }
                            }
                            item {
                                FileSwitch(R.string.files_lyrics, draft.lyrics, tv, !session.busy) {
                                    session.edit(draft, draft.copy(lyrics = !draft.lyrics))
                                }
                            }
                            item {
                                ShelfButton(R.string.action_download, tv, enabled = canAct, primary = true) {
                                    session.submit(draft)
                                }
                            }
                        }
                        job == null -> {
                            if (session.ready && session.jobs.isEmpty()) item {
                                Text(stringResource(R.string.files_empty))
                            }
                            items(session.jobs, key = { it.key }) { entry ->
                                ShelfLine(entry.title, summary(entry), tv, !session.busy) { session.select(entry.key) }
                            }
                        }
                        else -> {
                            item {
                                Text(summary(job))
                                Text(job.folder + " · " + stringResource(qualityText(job.quality)),
                                    color = MaterialTheme.colorScheme.onSurfaceVariant)
                                if (job.count > 0) LinearProgressIndicator(
                                    progress = { job.finished.toFloat() / job.count },
                                    modifier = Modifier.fillMaxWidth(),
                                )
                                if (job.failed > 0) Text(stringResource(R.string.files_failed, job.failed))
                                if (job.unsaved > 0) Text(stringResource(R.string.files_unsaved, job.unsaved))
                            }
                            item {
                                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                    if (job.live) {
                                        ShelfButton(R.string.action_cancel, tv, enabled = canAct) { session.control("cancel", job) }
                                    } else if (!job.saving) {
                                        if (job.retryable || job.unsaved > 0) {
                                            ShelfButton(if (job.retryable) R.string.action_retry else R.string.files_save_again,
                                                tv, enabled = canAct, primary = true) { session.control("retry", job) }
                                        }
                                        ShelfButton(R.string.files_dismiss, tv, enabled = canAct) { session.control("remove", job) }
                                    }
                                }
                            }
                            if (job.count > 100) item {
                                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                    ShelfButton(R.string.files_prev, tv, enabled = canAct && page > 0) {
                                        session.select(job.key, page - 100)
                                    }
                                    ShelfButton(R.string.files_next, tv, enabled = canAct && page + 100 < job.count) {
                                        session.select(job.key, page + 100)
                                    }
                                }
                            }
                            items(session.rows, key = { job.key + ":" + it.index }) { row ->
                                FileProgress(row, tv)
                            }
                        }
                    }
                }
            }
            LaunchedEffect(draft != null, session.selected, page) {
                list.scrollToItem(0)
                if (tv) runCatching { close.requestFocus() }
            }
        }
    }
}

@Composable
private fun ChoiceRow(label: Int, value: Int, tv: Boolean, enabled: Boolean, change: () -> Unit) {
    ShelfLine(stringResource(label), stringResource(value), tv, enabled, change)
}

@Composable
private fun FileSwitch(label: Int, value: Boolean, tv: Boolean, enabled: Boolean, change: () -> Unit) {
    Row(
        Modifier.fillMaxWidth().toggleable(value = value, enabled = enabled, role = Role.Switch, onValueChange = { change() })
            .heightIn(min = if (tv) 54.dp else 48.dp).padding(horizontal = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(stringResource(label), Modifier.weight(1f))
        Switch(checked = value, onCheckedChange = null, enabled = enabled)
    }
}

@Composable
private fun FileProgress(row: FileRow, tv: Boolean) {
    val context = LocalContext.current
    val progress = if (row.state == "running" && row.bytes > 0) {
        val transferred = Formatter.formatFileSize(context, row.bytes)
        if (row.total > 0) transferred + " / " + Formatter.formatFileSize(context, row.total) else transferred
    } else null
    val status = row.destination ?: progress ?: stringResource(stateLabel(row.state, row.code))
    // Give each read-only position a D-pad stop. A text-only lazy page
    // cannot be scrolled to its last row on many TV remotes.
    var focused by remember { mutableStateOf(false) }
    val color = if (focused) MaterialTheme.colorScheme.primaryContainer else Color.Transparent
    Column(
        Modifier.fillMaxWidth().background(color)
            .onFocusChanged { focused = it.hasFocus }.focusable(enabled = tv)
            .padding(vertical = 6.dp, horizontal = if (tv) 10.dp else 0.dp),
    ) {
        Text("${row.index}. ${row.title}", style = MaterialTheme.typography.titleMedium, maxLines = 2, overflow = TextOverflow.Ellipsis)
        Text(status, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
        if (row.state == "running" && row.total > 0) LinearProgressIndicator(
            progress = { (row.bytes.toFloat() / row.total).coerceIn(0f, 1f) },
            modifier = Modifier.fillMaxWidth(),
        )
    }
}
