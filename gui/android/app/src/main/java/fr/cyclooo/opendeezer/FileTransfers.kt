package fr.cyclooo.opendeezer

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Track
import fr.cyclooo.opendeezer.player.DownloadStore
import fr.cyclooo.opendeezer.player.PlayerController
import java.io.File
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import org.json.JSONObject

internal data class FileSource(val kind: String, val id: String, val title: String)

internal data class FileOptions(
    val source: FileSource,
    val tree: String?,
    val quality: Int = 0,
    val naming: Int = 0,
    val tags: Boolean = false,
    val lyrics: Boolean = false,
) {
    fun request(dir: File): JSONObject = JSONObject()
        .put("action", "enqueue").put("directory", dir.absolutePath)
        .put("kind", source.kind).put("id", source.id)
        .put("quality", quality).put("metadata", tags).put("lyrics", lyrics)
        .put("pattern", when (naming) {
            1 -> "{number} {title}"
            2 -> "{artist} - {album} - {number} {title}"
            else -> ""
        })
}

internal data class FileJob(
    val key: String, val title: String, val folder: String, val quality: Int,
    val state: String, val code: String, val count: Int, val finished: Int, val failed: Int,
    val saving: Boolean = false, val unsaved: Int = 0,
) {
    val live get() = state == "running" || state == "queued"
    val retryable get() = state == "failed" || state == "canceled"
}

internal data class FileRow(
    val index: Int, val title: String, val state: String, val bytes: Long, val total: Long,
    val code: String, val destination: String?,
)

internal class ExportRegistry(
    private val appScope: CoroutineScope,
    private val store: DownloadStore,
    private val player: PlayerController,
) {
    var current by mutableStateOf<FileTransfers?>(null)
        private set

    fun bind(owner: String) {
        current?.retire()
        current = if (owner.isBlank()) null else FileTransfers(owner, appScope, store, player)
    }
}

// One private staging directory per admission. A new copy in Music / a SAF
// tree is never allowed to overwrite a public file, even on a different run.
private class Destination(val dir: File, val settings: FileOptions, val label: String) {
    val files = mutableMapOf<String, String>()
    var key = ""
    val seen = mutableSetOf<Int>()
    val failures = mutableSetOf<String>()
    var copying = false
    var through = 0
}

internal class FileTransfers(
    private val owner: String,
    private val scope: CoroutineScope,
    private val store: DownloadStore,
    private val player: PlayerController,
) {
    private val folders = mutableMapOf<String, Destination>()
    private val serial = Mutex()
    private var token = ""
    private var pump: Job? = null
    @Volatile private var live = true
    var visible by mutableStateOf(false)
        private set
    var draft by mutableStateOf<FileOptions?>(null)
        private set
    var jobs by mutableStateOf(listOf<FileJob>())
        private set
    var rows by mutableStateOf(listOf<FileRow>())
        private set
    var selected by mutableStateOf<String?>(null)
        private set
    var offset by mutableStateOf(0)
        private set
    var error by mutableStateOf("")
        private set
    var busy by mutableStateOf(false)
        private set
    var ready by mutableStateOf(false)
        private set
    val current get() = jobs.firstOrNull { it.key == selected }

    val premium get() = player.premium

    fun track(track: Track) {
        if (!track.isEpisode) open(FileSource("track", track.id, track.name))
    }

    fun open(source: FileSource? = null) {
        if (!live || visible || busy || (source != null && !premium)) return
        draft = source?.let { FileOptions(it, store.target()) }
        visible = true
        ready = false
        error = ""
        selected = null
        rows = emptyList()
        ensurePolling()
    }

    fun label(tree: String?) = store.label(tree)

    fun edit(old: FileOptions, new: FileOptions) {
        if (live && !busy && draft === old && old.source == new.source && old.tree == new.tree) draft = new
    }

    fun select(key: String?, page: Int = 0) {
        if (!live || busy) return
        if (key != null && jobs.none { it.key == key && page in 0 until maxOf(1, it.count) }) return
        selected = key
        offset = page
        rows = emptyList()
        error = ""
    }

    fun back() {
        if (busy) return
        if (selected != null) select(null) else {
            visible = false
            draft = null
        }
    }

    fun retire() {
        live = false
        pump?.cancel()
        visible = false
        ready = false
        draft = null
        jobs = emptyList()
        rows = emptyList()
        selected = null
        folders.values.forEach { discard(it) }
        folders.clear()
    }

    private fun discard(dest: Destination) {
        scope.launch(Dispatchers.IO) { dest.dir.deleteRecursively() }
    }

    private suspend fun call(cmd: JSONObject, permit: DownloadPermit? = null): JSONObject? {
        if (!live) return null
        val reply = try {
            Engine.exportFiles(owner, cmd.put("scope", token), permit)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            null
        }
        if (!live) return null
        if (reply == null) {
            error = "unknown"
            return null
        }
        val status = reply.optString("status").ifEmpty { "unknown" }
        if (status != "ok") {
            if (status == "listener") retire() else error = status
            return null
        }
        val stamp = reply.optString("scope")
        if (stamp.isBlank() || token.isNotEmpty() && stamp != token) {
            retire()
            return null
        }
        token = stamp
        return reply
    }

    private fun ensurePolling() {
        if (pump?.isActive == true) return
        pump = scope.launch {
            while (isActive && live) {
                if (!visible && folders.isEmpty()) break
                try {
                    serial.withLock { refresh() }
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {
                    ready = false
                    error = "unknown"
                }
                if (!visible && ready && jobs.none { it.live || it.saving }) break
                delay(1_000)
            }
        }
    }

    private suspend fun refresh() {
        val listing = call(JSONObject().put("action", "list")) ?: run {
            ready = false
            return
        }
        ready = true
        val summaries = listing.optJSONArray("jobs")
        val next = mutableListOf<FileJob>()
        for (i in 0 until (summaries?.length() ?: 0)) {
            val obj = summaries?.optJSONObject(i) ?: continue
            val dest = folders[obj.optString("directory")] ?: continue
            val key = obj.optString("job")
            dest.key = key
            val completed = obj.optInt("completed")
            if (!dest.copying && completed > dest.through) {
                publish(key, dest, completed, obj.optInt("count"))
            }
            next += FileJob(key, dest.settings.source.title, dest.label, obj.optInt("quality"),
                obj.optString("state"), obj.optString("code"), obj.optInt("count"), completed,
                obj.optInt("failed"), dest.copying, dest.failures.size)
        }
        // An enqueue reply can get lost. A subsequent list reconciles the
        // unique directory before the listener can send another request.
        val known = next.mapTo(mutableSetOf()) { it.key }
        folders.entries.removeAll { (_, dest) ->
            (dest.key !in known).also { missing -> if (missing) discard(dest) }
        }
        jobs = next
        val job = current ?: run {
            if (selected != null) {
                selected = null
                rows = emptyList()
                offset = 0
            }
            return
        }
        val page = offset
        val detail = page(job.key, page) ?: return
        if (selected != job.key || offset != page) return
        val dest = destination(job) ?: return
        rows = detail.map { r ->
            val file = r.optString("path")
            val state = when {
                file in dest.files -> "completed"
                file in dest.failures -> "storage"
                r.optString("state") == "completed" -> "saving"
                else -> r.optString("state")
            }
            FileRow(r.optInt("index"), r.optString("title").ifBlank { r.optString("id") },
                state, r.optLong("bytes"), r.optLong("total"), r.optString("code"), dest.files[file])
        }
    }

    private suspend fun page(id: String, start: Int): List<JSONObject>? {
        val raw = call(JSONObject().put("action", "rows").put("job", id).put("offset", start)) ?: return null
        val items = raw.optJSONArray("rows") ?: return emptyList()
        return List(items.length()) { items.getJSONObject(it) }
    }

    private fun destination(job: FileJob) = folders.values.find { it.key == job.key }

    // Only the engine knows when tagging and the final rename are complete.
    // Publish by row path, once per file even when an ID occurs more than once.
    private fun publish(id: String, dest: Destination, goal: Int, count: Int) {
        dest.copying = true
        scope.launch {
            try {
                var requested = false
                for (start in 0 until count step 100) {
                    if (!live) return@launch
                    // A long playlist can finish a page at a time. Avoid
                    // rescanning earlier pages on every additional completion.
                    if ((start + 1..minOf(count, start + 100)).all { it in dest.seen }) continue
                    if (requested) delay(520)
                    requested = true
                    val batch = serial.withLock { page(id, start) } ?: return@launch
                    for (r in batch) {
                        if (!live) return@launch
                        if (r.optString("state") != "completed") continue
                        val path = r.optString("path")
                        if (!dest.seen.add(r.optInt("index")) || path in dest.failures) continue
                        if (path !in dest.files) {
                            val saved = withContext(Dispatchers.IO) {
                                runCatching {
                                    val file = File(path)
                                    check(file.parentFile == dest.dir && file.canonicalFile.parentFile == dest.dir.canonicalFile)
                                    store.save(file, dest.settings.tree) { live && Engine.libraryListener() == owner }
                                }.getOrNull()
                            }
                            if (!live) return@launch
                            if (saved == null) {
                                dest.failures += path
                                continue
                            }
                            dest.files[path] = saved
                        }
                        // A later occurrence can recreate a staged file after
                        // the first copy was published. Keep one public copy.
                        withContext(Dispatchers.IO) { runCatching { File(path).delete() } }
                    }
                    if (dest.seen.size >= goal) break
                }
                dest.through = dest.seen.size
            } finally {
                dest.copying = false
            }
        }
    }

    fun submit(options: FileOptions) {
        if (draft !== options || !premium) return
        act("enqueue", null, options)
    }

    fun control(action: String, displayed: FileJob) {
        val job = current ?: return
        // Progress changes during a D-pad press. Recheck the stable ID and
        // the action, not equality of every counter from the displayed frame.
        if (job.key != displayed.key || draft != null) return
        when (action) {
            "cancel" -> if (!job.live) return
            "retry" -> if (job.live || job.saving || (!job.retryable && job.unsaved == 0)) return
            "remove" -> if (job.live || job.saving) return
            else -> return
        }
        act(action, job, null)
    }

    // Capture the permit before showing the metered question. Keep it through
    // the final worker check and the native revision comparison.
    private fun act(action: String, job: FileJob?, options: FileOptions?) {
        if (!live || busy || !visible || !ready || token.isBlank()) return
        busy = true
        error = ""
        scope.launch {
            try {
                val permit = if (action == "enqueue" || action == "retry") {
                    DownloadNetwork.permission(options?.source?.title ?: job!!.title, expected = owner)
                        ?: return@launch
                } else null
                if (!live) return@launch
                if (permit?.denied == true) {
                    error = "network_policy"
                    return@launch
                }
                serial.withLock {
                    if (!live || (job != null && current?.key != job.key)) return@withLock
                    val dest = if (options != null) {
                        val dir = withContext(Dispatchers.IO) { store.stage() }
                        if (!live) return@withLock
                        Destination(dir, options, store.label(options.tree)).also { folders[dir.path] = it }
                    } else job?.let(::destination) ?: return@withLock
                    val cmd = options?.request(dest.dir) ?: JSONObject().put("action", action).put("job", job!!.key)
                    val result = if (action == "retry" && job?.retryable == false) {
                        // Only the device copy failed. No native transfer remains.
                        if (!withContext(Dispatchers.IO) { DownloadNetwork.current(permit!!) }) {
                            error = "network_policy"
                            return@withLock
                        }
                        JSONObject()
                    } else call(cmd, permit)
                    if (!live) return@withLock
                    if (result != null) {
                        when (action) {
                            "enqueue" -> {
                                draft = null
                                selected = result.optString("job")
                                offset = 0
                                rows = emptyList()
                            }
                            "retry" -> {
                                dest.failures.clear()
                                dest.seen.clear()
                                dest.through = 0
                            }
                            "remove" -> {
                                folders.remove(dest.dir.path)
                                discard(dest)
                                selected = null
                                rows = emptyList()
                            }
                        }
                    } else if (action == "enqueue") {
                        if (error == "unknown") draft = null else {
                            folders.remove(dest.dir.path)
                            discard(dest)
                        }
                    }
                    refresh()
                }
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                if (live) error = "failed"
            } finally {
                busy = false
                if (live) ensurePolling()
            }
        }
    }
}
