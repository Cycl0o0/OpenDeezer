package fr.cyclooo.opendeezer.ui.screens

import android.content.Context
import android.net.Uri
import android.provider.DocumentsContract
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.ui.window.Dialog
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import fr.cyclooo.opendeezer.LocalLibrary
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.ImpexLine
import fr.cyclooo.opendeezer.engine.ImpexList
import fr.cyclooo.opendeezer.engine.ImpexReply
import fr.cyclooo.opendeezer.engine.ImpexStart
import fr.cyclooo.opendeezer.engine.ImpexStatus
import java.io.File
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * Phone settings. Android TV does not call this.
 *
 * The engine reads and writes a filesystem path. A document from the system
 * picker is a content URI, so the bytes pass through a cache file that is
 * removed afterwards. Export and backup write after that save dialog returns.
 * Import and restore only preview from the open dialog. Save and Restore are
 * the write. A failed restore stays where it stopped: Retry uses the same
 * generation, and choosing another file starts over.
 */
@Composable
fun LibraryFilesSection() {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val listener = LocalLibrary.current.listener
    var busy by remember { mutableStateOf(false) }
    var busyKind by remember { mutableStateOf("") }
    var note by remember { mutableStateOf<LibraryNote?>(null) }
    var pickFormat by remember { mutableStateOf(false) }

    var importGen by remember { mutableLongStateOf(0L) }
    var importStatus by remember { mutableStateOf<ImpexStatus?>(null) }
    var importCode by remember { mutableStateOf<String?>(null) }

    var restoreGen by remember { mutableLongStateOf(0L) }
    var restoreStatus by remember { mutableStateOf<ImpexStatus?>(null) }
    var restoreCode by remember { mutableStateOf<String?>(null) }

    fun publish(format: String?, uri: Uri) {
        if (busy) return
        busy = true
        busyKind = "export"
        scope.launch {
            note = writeLibraryFile(context, listener, uri, format)
            busy = false
        }
    }

    val saveCsv = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("text/csv")) { uri ->
        if (uri != null) publish("csv", uri)
    }
    val saveM3u = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("audio/x-mpegurl")) { uri ->
        if (uri != null) publish("m3u", uri)
    }
    val saveJson = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("application/json")) { uri ->
        if (uri != null) publish("json", uri)
    }
    val saveBackup = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("application/json")) { uri ->
        if (uri != null) publish(null, uri)
    }
    val openImport = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri == null || busy) return@rememberLauncherForActivityResult
        busy = true
        busyKind = "import"
        scope.launch {
            val started = stageAndPreview(context, uri, restore = false)
            busy = false
            when {
                started == null -> if (importGen != 0L) importCode = "bad_file" else note = LibraryNote.Code("bad_file")
                started.gen == 0L -> {
                    val code = started.error.ifBlank { "failed" }
                    if (importGen != 0L) importCode = code else note = LibraryNote.Code(code)
                }
                else -> {
                    importCode = null
                    importStatus = null
                    importGen = started.gen
                }
            }
        }
    }
    val openRestore = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri == null || busy) return@rememberLauncherForActivityResult
        busy = true
        busyKind = "restore"
        scope.launch {
            val started = stageAndPreview(context, uri, restore = true)
            busy = false
            when {
                started == null -> if (restoreGen != 0L) restoreCode = "bad_file" else note = LibraryNote.Code("bad_file")
                started.gen == 0L -> {
                    val code = started.error.ifBlank { "failed" }
                    if (restoreGen != 0L) restoreCode = code else note = LibraryNote.Code(code)
                }
                else -> {
                    restoreCode = null
                    restoreStatus = null
                    restoreGen = started.gen
                }
            }
        }
    }

    LaunchedEffect(importGen) {
        pollSlot(importGen, read = { Engine.importStatus() }) { status, code ->
            if (status != null) importStatus = status
            if (code != null) importCode = code
        }
    }
    LaunchedEffect(restoreGen) {
        pollSlot(restoreGen, read = { Engine.restoreStatus() }) { status, code ->
            if (status != null) restoreStatus = status
            if (code != null) restoreCode = code
        }
    }

    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(stringResource(R.string.impex_section), style = MaterialTheme.typography.titleMedium)
        LibraryAction(stringResource(R.string.impex_export_likes), stringResource(R.string.impex_export_likes_sub), !busy) {
            pickFormat = true
        }
        LibraryAction(stringResource(R.string.impex_backup), stringResource(R.string.impex_backup_sub), !busy) {
            saveBackup.launch("library.json")
        }
        LibraryAction(stringResource(R.string.impex_import), stringResource(R.string.impex_import_sub), !busy) {
            openImport.launch(arrayOf("*/*"))
        }
        LibraryAction(stringResource(R.string.impex_restore), stringResource(R.string.impex_restore_sub), !busy) {
            openRestore.launch(arrayOf("*/*"))
        }
        val sectionBusy = when {
            busy && busyKind == "export" -> stringResource(R.string.impex_writing)
            busy && busyKind == "import" && importGen == 0L -> stringResource(R.string.impex_reading)
            busy && busyKind == "restore" && restoreGen == 0L -> stringResource(R.string.impex_reading)
            else -> null
        }
        if (sectionBusy != null) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
                Text(
                    sectionBusy,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(start = 8.dp),
                )
            }
        }
        val shown = libraryNoteText(note)
        if (shown != null) {
            Text(shown, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }

    if (pickFormat) {
        AlertDialog(
            onDismissRequest = { pickFormat = false },
            title = { Text(stringResource(R.string.impex_format)) },
            text = {
                Column {
                    TextButton(onClick = {
                        pickFormat = false
                        saveCsv.launch("liked-songs.csv")
                    }) { Text("CSV") }
                    TextButton(onClick = {
                        pickFormat = false
                        saveM3u.launch("liked-songs.m3u")
                    }) { Text("M3U") }
                    TextButton(onClick = {
                        pickFormat = false
                        saveJson.launch("liked-songs.json")
                    }) { Text("JSON") }
                }
            },
            confirmButton = {
                TextButton(onClick = { pickFormat = false }) { Text(stringResource(R.string.action_cancel)) }
            },
        )
    }

    if (importGen != 0L) {
        PreviewDialog(
            fallbackTitle = stringResource(R.string.impex_import),
            status = importStatus,
            extraCode = importCode,
            restore = false,
            busy = busy,
            onConfirm = {
                val gen = importGen
                val title = importStatus?.name?.takeIf { it.isNotBlank() }
                    ?: context.getString(R.string.impex_untitled)
                if (busy || gen == 0L) return@PreviewDialog
                busy = true
                busyKind = "import"
                scope.launch {
                    val applied = applyCommit(Engine.importCommit(title, gen), gen)
                    if (applied.status != null) importStatus = applied.status
                    importCode = applied.code
                    busy = false
                }
            },
            onDismiss = {
                if (!busy) {
                    importGen = 0L
                    importStatus = null
                    importCode = null
                }
            },
        )
    }
    if (restoreGen != 0L) {
        PreviewDialog(
            fallbackTitle = stringResource(R.string.impex_restore),
            status = restoreStatus,
            extraCode = restoreCode,
            restore = true,
            busy = busy,
            onConfirm = {
                val gen = restoreGen
                if (busy || gen == 0L) return@PreviewDialog
                busy = true
                busyKind = "restore"
                scope.launch {
                    val applied = applyCommit(Engine.restoreCommit(gen), gen)
                    if (applied.status != null) restoreStatus = applied.status
                    restoreCode = applied.code
                    busy = false
                }
            },
            onDismiss = {
                if (!busy) {
                    restoreGen = 0L
                    restoreStatus = null
                    restoreCode = null
                }
            },
        )
    }
}

private suspend fun pollSlot(
    gen: Long,
    read: suspend () -> ImpexReply,
    onUpdate: (ImpexStatus?, String?) -> Unit,
) {
    if (gen == 0L) return
    while (true) {
        when (val reply = read()) {
            is ImpexReply.State -> if (reply.status.gen == gen) {
                onUpdate(reply.status, null)
                if (reply.status.settled()) return
            }
            is ImpexReply.Failed -> {
                onUpdate(null, reply.code.ifBlank { "failed" })
                return
            }
        }
        delay(400)
    }
}

private fun ImpexStatus.settled(): Boolean = phase == "ready" || phase == "error" || phase == "done"

private data class CommitApplied(val status: ImpexStatus?, val code: String?)

/** A stale generation comes back as a code and leaves the preview on screen. */
private fun applyCommit(reply: ImpexReply, gen: Long): CommitApplied = when (reply) {
    is ImpexReply.Failed -> CommitApplied(null, reply.code.ifBlank { "failed" })
    is ImpexReply.State -> if (reply.status.gen == gen) {
        val code = reply.status.error.takeIf { it.isNotBlank() }
        CommitApplied(reply.status, code)
    } else {
        CommitApplied(null, "not_ready")
    }
}

private sealed interface LibraryNote {
    data class Code(val code: String) : LibraryNote
    data class Exported(val count: Int) : LibraryNote
    data object BackedUp : LibraryNote
}

private suspend fun writeLibraryFile(context: Context, listener: String, uri: Uri, format: String?): LibraryNote {
    val ext = when (format) {
        "m3u" -> "m3u"
        null, "json" -> "json"
        else -> "csv"
    }
    val file = cacheFile(context, "out", ext)
    try {
        val result = if (format == null) Engine.exportBackup(listener, file.absolutePath)
        else Engine.exportLikes(listener, file.absolutePath, format)
        if (!result.ok) {
            abandon(context, uri)
            return LibraryNote.Code(result.error.ifBlank { "failed" })
        }
        try {
            copyOut(context, file, uri)
        } catch (_: Exception) {
            abandon(context, uri)
            return LibraryNote.Code("failed")
        }
        return if (format == null) LibraryNote.BackedUp else LibraryNote.Exported(result.count)
    } catch (_: Exception) {
        abandon(context, uri)
        return LibraryNote.Code("failed")
    } finally {
        file.delete()
    }
}

private suspend fun stageAndPreview(context: Context, uri: Uri, restore: Boolean): ImpexStart? {
    val file = cacheFile(context, "in", "bin")
    return try {
        copyIn(context, uri, file)
        if (restore) Engine.restorePreview(file.absolutePath) else Engine.importPreview(file.absolutePath)
    } catch (_: Exception) {
        null
    } finally {
        file.delete()
    }
}

private fun cacheFile(context: Context, prefix: String, ext: String): File {
    val dir = File(context.cacheDir, "impex").apply { mkdirs() }
    return File(dir, "$prefix-${System.nanoTime()}.$ext")
}

private fun copyIn(context: Context, uri: Uri, dest: File) {
    context.contentResolver.openInputStream(uri)?.use { input ->
        dest.outputStream().use { input.copyTo(it) }
    } ?: error("unreadable")
}

private fun copyOut(context: Context, src: File, uri: Uri) {
    context.contentResolver.openOutputStream(uri)?.use { out ->
        src.inputStream().use { it.copyTo(out) }
    } ?: error("unwritable")
}

private fun abandon(context: Context, uri: Uri) {
    val resolver = context.contentResolver
    runCatching { DocumentsContract.deleteDocument(resolver, uri) }
    runCatching { resolver.delete(uri, null, null) }
}

@Composable
private fun libraryNoteText(note: LibraryNote?): String? = when (note) {
    null -> null
    is LibraryNote.Code -> impexSentence(note.code)
    is LibraryNote.Exported -> stringResource(R.string.impex_exported, note.count)
    LibraryNote.BackedUp -> stringResource(R.string.impex_backed_up)
}

@Composable
private fun impexSentence(code: String): String = when (code) {
    "bad_file" -> stringResource(R.string.impex_bad_file)
    "bad_format" -> stringResource(R.string.impex_bad_format)
    "no_match" -> stringResource(R.string.impex_no_match)
    "not_ready" -> stringResource(R.string.impex_not_ready)
    "profile" -> stringResource(R.string.impex_profile)
    "canceled" -> stringResource(R.string.impex_canceled)
    else -> stringResource(R.string.impex_failed)
}

@Composable
private fun LibraryAction(title: String, subtitle: String, enabled: Boolean, onClick: () -> Unit) {
    Row(
        Modifier.fillMaxWidth().clickable(enabled = enabled, onClick = onClick),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.bodyLarge)
            Text(subtitle, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

private sealed interface PreviewRow {
    data class Head(val text: String) : PreviewRow
    data class Song(val line: ImpexLine) : PreviewRow
}

@Composable
private fun PreviewRowText(row: PreviewRow) {
    when (row) {
        is PreviewRow.Head -> Text(
            row.text,
            style = MaterialTheme.typography.titleSmall,
            modifier = Modifier.padding(top = 8.dp),
        )
        is PreviewRow.Song -> Text(
            lineLabel(row.line),
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

@Composable
private fun PreviewDialog(
    fallbackTitle: String,
    status: ImpexStatus?,
    extraCode: String?,
    restore: Boolean,
    busy: Boolean,
    onConfirm: () -> Unit,
    onDismiss: () -> Unit,
) {
    val phase = status?.phase.orEmpty()
    val showList = status != null && phase != "resolve" && phase != "idle" && phase != "commit"
    val emptyImport = !restore && phase == "ready" && (status?.matched ?: 0) == 0
    val code = extraCode?.takeIf { it.isNotBlank() }
        ?: status?.error?.takeIf { it.isNotBlank() }
        ?: if (emptyImport) "no_match" else null
    val retry = phase == "error" && status?.error == "failed"
    val canWrite = !busy && phase == "ready" && (restore || (status?.matched ?: 0) > 0)
    val done = phase == "done"
    val title = status?.name?.takeIf { it.isNotBlank() } ?: fallbackTitle
    val rows = if (showList && status != null) previewRows(status, restore) else emptyList()

    // Not AlertDialog: its text slot scrolls, and a lazy list inside that scroll
    // is measured with an infinite height.
    Dialog(onDismissRequest = onDismiss) {
        Surface(
            shape = MaterialTheme.shapes.extraLarge,
            color = MaterialTheme.colorScheme.surface,
        ) {
            Column(
                Modifier.padding(24.dp).fillMaxWidth().heightIn(max = 560.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(title, style = MaterialTheme.typography.headlineSmall)
                if (code != null && !done) {
                    Text(impexSentence(code), style = MaterialTheme.typography.bodyMedium)
                }
                if (done && status != null) {
                    Text(doneSentence(status, restore), style = MaterialTheme.typography.bodyMedium)
                } else if (busy && phase == "ready") {
                    Text(
                        stringResource(R.string.impex_writing),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                } else if (phase == "ready" && code == null) {
                    Text(
                        stringResource(R.string.impex_wait),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                if (retry) {
                    Text(
                        stringResource(R.string.impex_kept),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                if (!showList && code == null) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp)
                        val progress = if (status != null && status.total > 0) {
                            stringResource(R.string.impex_matching, status.done, status.total)
                        } else {
                            stringResource(R.string.impex_reading)
                        }
                        Text(
                            progress,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(start = 8.dp),
                        )
                    }
                }
                if (rows.isNotEmpty()) {
                    if (rows.size > 8) {
                        LazyColumn(Modifier.fillMaxWidth().height(240.dp)) {
                            items(rows) { row -> PreviewRowText(row) }
                        }
                    } else {
                        Column(Modifier.fillMaxWidth()) {
                            rows.forEach { row -> PreviewRowText(row) }
                        }
                    }
                }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End, verticalAlignment = Alignment.CenterVertically) {
                    TextButton(onClick = onDismiss, enabled = !busy) { Text(stringResource(R.string.action_close)) }
                    when {
                        canWrite -> TextButton(onClick = onConfirm) {
                            Text(stringResource(if (restore) R.string.impex_apply_restore else R.string.impex_save))
                        }
                        retry && !busy -> TextButton(onClick = onConfirm) { Text(stringResource(R.string.action_retry)) }
                        busy -> CircularProgressIndicator(Modifier.padding(8.dp).size(18.dp), strokeWidth = 2.dp)
                    }
                }
            }
        }
    }
}

@Composable
private fun doneSentence(status: ImpexStatus, restore: Boolean): String = when {
    !restore -> stringResource(R.string.impex_saved)
    status.rows.isEmpty() && status.playlists.isEmpty() -> stringResource(R.string.impex_nothing)
    else -> stringResource(R.string.impex_restored)
}

@Composable
private fun previewRows(status: ImpexStatus, restore: Boolean): List<PreviewRow> = buildList {
    if (restore) {
        add(PreviewRow.Head(stringResource(R.string.impex_likes, status.rows.size)))
        status.rows.forEach { add(PreviewRow.Song(it)) }
        add(PreviewRow.Head(stringResource(R.string.impex_playlists, status.playlists.size)))
        status.playlists.forEach { list -> addAll(playlistRows(list)) }
    } else {
        add(PreviewRow.Head(stringResource(R.string.impex_matched, status.matched)))
        status.rows.forEach { add(PreviewRow.Song(it)) }
    }
    add(PreviewRow.Head(stringResource(R.string.impex_unmatched, status.misses.size)))
    status.misses.forEach { add(PreviewRow.Song(it)) }
}

@Composable
private fun playlistRows(list: ImpexList): List<PreviewRow> {
    val name = list.name.ifBlank { stringResource(R.string.impex_untitled) }
    return buildList {
        add(PreviewRow.Head(stringResource(R.string.impex_list_line, name, list.tracks.size)))
        list.tracks.forEach { add(PreviewRow.Song(it)) }
    }
}

@Composable
private fun lineLabel(line: ImpexLine): String {
    val title = line.title.ifBlank { line.id.ifBlank { stringResource(R.string.unknown_title) } }
    val rest = listOf(line.artist, line.album).filter { it.isNotBlank() }
    return if (rest.isEmpty()) title else title + " · " + rest.joinToString(" · ")
}
