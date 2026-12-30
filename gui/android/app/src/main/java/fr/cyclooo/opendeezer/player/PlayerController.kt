package fr.cyclooo.opendeezer.player

import fr.cyclooo.opendeezer.DownloadNetwork
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.QueueSnapshot
import fr.cyclooo.opendeezer.engine.Track
import fr.cyclooo.opendeezer.engine.FlowMix
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject

data class PlayerState(
    val current: Track? = null,
    val state: Int = Engine.STOPPED,
    val positionMs: Long = 0L,
    val durationMs: Long = 0L,
    val volume: Double = 1.0,
    val format: String = "",
    val queue: List<Track> = emptyList(),
    val index: Int = -1,
    val connectedDevice: String = "",
    // The connected device plays its own queue, which it does not tell. Ours waits, and is
    // not shown here meanwhile.
    val ownMusic: Boolean = false,
    val repeatMode: Int = 0,   // 0=off, 1=all, 2=one
    val shuffle: Boolean = false,
    // 30-second preview of the current track. Published with the poll so a
    // composition does not read the engine on its own.
    val preview: Boolean = false,
    val episodeSpeed: Double = 1.0, // for every episode; the engine keeps it
    // Whose state this is. Nobody's from the moment a sign-out begins.
    val listener: String = "",
) {
    val isPlaying: Boolean get() = state == Engine.PLAYING

    // An episode plays here, so its speed can be changed. A device has its own.
    val hasEpisodeSpeed: Boolean get() = current?.isEpisode == true && connectedDevice.isBlank()

    // A song is loaded, also in the brief STOPPED gap between two of the queue:
    // Android 12 and later may refuse to start the service again from the background.
    val needsService: Boolean
        get() = current != null && !(queue.isEmpty() && (state == Engine.STOPPED || state == Engine.ERROR))

    // B15: next/prev availability honors shuffle + repeat.
    //  - shuffle: there's always another track to jump to (queue > 1).
    //  - repeat-all: "next" wraps past the end, so it's available there too.
    //  - prev restarts the current track at index 0, so it's available whenever
    //    something is loaded.
    val hasNext: Boolean get() = when {
        ownMusic -> true
        queue.isEmpty() || index < 0 -> false
        shuffle && queue.size > 1 -> true
        index < queue.lastIndex -> true
        repeatMode == 1 -> true
        else -> false
    }
    val hasPrev: Boolean get() = ownMusic || queue.isNotEmpty() && index >= 0
}

/** One-shot download outcome surfaced to the UI shell (rendered as a snackbar). */
sealed interface DownloadEvent {
    val trackName: String
    data class Started(override val trackName: String) : DownloadEvent
    // Offline-cache population outcome for a single track (Download for offline).
    // [alreadyCached] distinguishes "was already available" from a fresh fetch.
    data class OfflineReady(override val trackName: String, val alreadyCached: Boolean) : DownloadEvent

    data class OfflineFailed(
        override val trackName: String,
        val error: String,
        // The engine's stable name for a failure the app explains itself; "" for
        // any other, whose message is shown as it comes.
        val code: String = "",
    ) : DownloadEvent {
        val messageRes: Int? = when {
            code == "network_policy" -> R.string.data_blocked
            code == "cache_off" -> R.string.offline_needs_cache
            code == "busy" -> R.string.offline_busy
            code == "too_large" -> R.string.offline_too_large
            code == "full" -> R.string.offline_full
            code == "not_cacheable" -> R.string.offline_not_cacheable
            error.isBlank() -> R.string.download_failed_generic
            else -> null
        }
    }
}

/**
 * Owns the in-app play queue and a ~500ms poll loop that mirrors the engine's
 * playback state into a [StateFlow]. It watches `finishedCount` to auto-advance,
 * exactly like the C-archive desktop frontends.
 */
class PlayerController(
    private val scope: CoroutineScope,
) {

    private val _state = MutableStateFlow(PlayerState())
    val state: StateFlow<PlayerState> = _state.asStateFlow()

    // Offline pin outcomes are one-shot events, not state, so they ride a SharedFlow
    // that the app shell collects to show a snackbar. Buffered so an emit from the
    // player's own scope never suspends waiting for a collector.
    private val _downloadEvents = MutableSharedFlow<DownloadEvent>(extraBufferCapacity = 8)
    val downloadEvents: SharedFlow<DownloadEvent> = _downloadEvents.asSharedFlow()

    // One question when a queue ends and autoplay is still off. The shell shows it.
    private val _autoplayAsk = MutableStateFlow(false)
    val autoplayAsk: StateFlow<Boolean> = _autoplayAsk.asStateFlow()
    private val _messages = MutableSharedFlow<Int>(extraBufferCapacity = 4)
    val messages: SharedFlow<Int> = _messages.asSharedFlow()
    private var autoplayBusy = false

    // Set once at login. Downloads are premium-only, so the TrackRow context menu
    // reads this to enable/disable its Download action.
    var premium: Boolean = false

    private var queue: List<Track> = emptyList()
    private var index: Int = -1
    private var lastFinished: Int = Engine.finishedCount()
    private var pollJob: Job? = null
    private var repeatMode: Int = 0       // 0=off, 1=all, 2=one
    private var shuffleEnabled: Boolean = false
    // Serializes track starts: while a start is in flight, poll() must not
    // auto-advance on a finish of the *previous* track (it would double-advance).
    private var startGen: Int = 0
    private var startInFlight: Boolean = false
    // Set from the start of a sign-out until Go has finished it. Go saves the resume
    // point and stops the playback: a stop, a queue or a mode sent meanwhile would
    // change what it saves, and what it answers belongs to nobody any more.
    private var suspended: Boolean = false
    // Counts the changes of the listener, also a sign-out that has only begun.
    private var listenerGen: Int = 0
    // >0 while the engine is asked to stop for an empty queue, and still names its song.
    private var stopInFlight: Int = 0
    // Tracks Deezer can't serve at all that the queue stepped over since the
    // last one that played (bounded by MAX_UNAVAILABLE_SKIPS).
    private var skippedInRow: Int = 0
    // Gapless: id of the queue track armed engine-side via Engine.preload, or
    // null when nothing is armed. When the armed track matches the deterministic
    // next entry at a track boundary, poll() advances the queue pointer without
    // re-issuing a full network resolve (the engine already swapped into it).
    private var preloadedId: String? = null

    // Engine-queue mirror state: the last queue reference + index pushed to the
    // engine, so syncEngineQueue() can cheaply diff on every push() and only send
    // SetQueueJSON when the content changes / SetQueueIndex when the cursor moves.
    private var syncedQueueRef: List<Track>? = null
    private var syncedIndex: Int = Int.MIN_VALUE

    // M1: the last engine QueueVersion we've reconciled with. The poll adopts the
    // engine queue when this moves for a reason other than our own push (a remote
    // controller edited this device's queue). queuePushInFlight blocks adoption
    // while our own SetQueueJSON is landing (it bumps the version).
    private var lastEngineQueueVersion: Long = Engine.queueVersion()
    // CacheVersion at the last badge reload. -1 forces a reload on the first poll.
    private var lastCacheVersion: Long = -1L
    private var queuePushInFlight: Boolean = false

    // B1: >0 while a local repeat/shuffle change is being forwarded to the
    // engine, so the poll won't briefly revert the UI to the engine's pre-change
    // value before the change lands.
    private var modeSendInFlight: Int = 0

    // Cached liked-track ids (engine truth) so hearts render without a per-track
    // lookup; the Now Playing heart collects this and toggles optimistically.
    private var likesListener = ""
    private var likeRevision = 0L
    private val pendingLikes = mutableSetOf<String>()
    private val _likedIds = MutableStateFlow<Set<String>>(emptySet())
    val likedIds: StateFlow<Set<String>> = _likedIds.asStateFlow()

    // One-shot "couldn't update Like" signal (a failed optimistic toggle was
    // reverted); the UI shell shows a snackbar / toast.
    private val _favoriteFailures = MutableSharedFlow<Unit>(extraBufferCapacity = 4)
    val favoriteFailures: SharedFlow<Unit> = _favoriteFailures.asSharedFlow()

    // Track ids in the offline media cache, so lists can render a "downloaded"
    // badge. Seeded from the engine on start so the marks survive a restart.
    private val _offlineIds = MutableStateFlow<Set<String>>(emptySet())
    val offlineIds: StateFlow<Set<String>> = _offlineIds.asStateFlow()

    // Flow previews belong to the screen. Only the installed handle survives
    // navigation, so the service can refill with the phone locked.
    internal var playingMix: FlowMix? = null
        private set
    private var installingMix: FlowMix? = null
    private var abandonInstall = false
    private var silentAppend: Long? = null
    private var fetchingMix: FlowMix? = null
    private var requestedRow = -1
    private var flowEnded = false
    private val previewLock = Mutex()

    internal fun mixTask(task: suspend () -> Unit) {
        scope.launch { task() }
    }

    // One preview slot in Go. Opening a second view must wait for an earlier
    // start to finish, including when its old composition has been disposed.
    internal suspend fun <T> openMix(block: suspend () -> T): T = previewLock.withLock { block() }

    internal fun closePreview(mix: FlowMix) {
        if (mix === installingMix) {
            // Keep the poll fenced until the activation worker has returned.
            abandonInstall = true
            return
        }
        if (mix === playingMix) return
        scope.launch { mix.send("close") }
    }

    private fun retireMix() {
        val old = playingMix
        playingMix = null
        fetchingMix = null
        requestedRow = -1
        flowEnded = false
        if (old != null) closePreview(old)
    }

    private fun replaceMix() {
        silentAppend = null
        retireMix()
        installingMix = null
    }

    // Preview installation is a local compare-and-set. Only this explicit
    // gesture can play a song; neither poll nor a refill may start a mix.
    internal fun playMix(mix: FlowMix, at: Int, done: (Boolean) -> Unit) {
        if (suspended || installingMix != null || !mix.current || at !in mix.rows.indices ||
            queuePushInFlight || cursorWrites > 0 || Engine.connectedDevice().isNotBlank()
        ) {
            done(false)
            return
        }
        val version = Engine.queueVersion()
        if (mix.version != null) {
            val same = playingMix === mix && mix.version == version && queue.getOrNull(at)?.id == mix.rows[at].id
            if (same) jumpTo(at)
            done(same)
            return
        }
        if (lastEngineQueueVersion != version || syncedQueueRef !== queue && queue.isNotEmpty()) {
            done(false)
            return
        }
        starts++
        val generation = startGen
        abandonInstall = false
        installingMix = mix
        scope.launch {
            val reply = mix.send("activate") { put("version", version); put("index", at) }
            val installed = reply?.takeIf { it.optString("status") == "ok" && it.optString("handle") == mix.handle }
                ?.optLong("version", -1L)
            val snapshot = if (installed != null && installed > version) Engine.queueSnapshot() else null
            val wanted = installingMix === mix && !abandonInstall && startGen == generation && mix.current &&
                Engine.connectedDevice().isBlank() && !queuePushInFlight
            if (installingMix === mix) installingMix = null
            if (!wanted || snapshot == null || snapshot.version != installed || snapshot.version != Engine.queueVersion() ||
                snapshot.index != at || snapshot.tracks.map { it.id } != mix.rows.map { it.id }
            ) {
                // Invalidate an orphaned install, even if its list repeats the
                // exact IDs of the previous queue. No delayed play on return.
                val installedHere = installed == Engine.queueVersion() ||
                    (reply == null && Engine.queueVersion() == version + 1 &&
                        Engine.queueSnapshot()?.tracks?.map { it.id } == mix.rows.map { it.id })
                if (installedHere && mix.current && installingMix == null && !suspended) {
                    if (Engine.connectedDevice().isBlank() && !queuePushInFlight) {
                        syncedQueueRef = null
                        pushImmediate()
                    }
                    closePreview(mix)
                }
                done(false)
                return@launch
            }
            retireMix()
            playingMix = mix
            installMirror(snapshot.tracks, at, snapshot.version, mix)
            preloadedId = null
            startCurrent()
            done(true)
        }
    }

    private fun installMirror(rows: List<Track>, cursor: Int, version: Long, mix: FlowMix) {
        queue = rows
        index = cursor
        syncedQueueRef = rows
        syncedIndex = cursor
        lastEngineQueueVersion = version
        mix.rows = rows
        mix.version = version
    }

    private fun refillMix() {
        val mix = playingMix ?: return
        val version = mix.version ?: return
        if (!mix.current || Engine.connectedDevice().isNotBlank()) {
            retireMix()
            return
        }
        if (shuffleEnabled || repeatMode != 0 || modeSendInFlight > 0 || index !in queue.indices ||
            queue.size - index > 3
        ) {
            requestedRow = -1
            return
        }
        if (flowEnded || fetchingMix != null || requestedRow == index ||
            Engine.state() != Engine.PLAYING || Engine.queueVersion() != version
        ) return
        requestedRow = index
        fetchingMix = mix
        val before = queue
        scope.launch {
            val reply = mix.send("next") { put("version", version) }
            if (fetchingMix !== mix || playingMix !== mix) return@launch
            fetchingMix = null
            if (!mix.current || Engine.connectedDevice().isNotBlank() || before !== queue) {
                retireMix()
                return@launch
            }
            val status = reply?.optString("status")
            if (status == "empty" || status == "unavailable") flowEnded = true
            if (status == "paused" && (index != requestedRow || shuffleEnabled || repeatMode != 0)) requestedRow = -1
            val acknowledged = status == "ok" && reply.optString("handle") == mix.handle &&
                reply.optLong("version") == version + 1
            // A lost response can follow a committed append. Never let the
            // generic remote-list path restart a stopped or paused player.
            if (acknowledged || reply == null) {
                // A skip, gapless promotion or pause may have landed during Next.
                // Read the engine cursor now; never restore the request's index.
                val snapshot = Engine.queueSnapshot()
                if (snapshot != null &&
                    snapshot.version == version + 1 && Engine.queueVersion() == snapshot.version &&
                    snapshot.tracks.size > before.size && before.indices.all { before[it].id == snapshot.tracks[it].id }
                ) {
                    val cursor = if (cursorWrites > 0 || Engine.finishedCount() > lastFinished) index else snapshot.index
                    if (cursor in snapshot.tracks.indices) {
                        installMirror(snapshot.tracks, cursor, snapshot.version, mix)
                        if (!acknowledged) retireMix()
                        if (!startInFlight && Engine.state() != Engine.STOPPED) reconcilePreload()
                        pushImmediate()
                        return@launch
                    }
                }
            }
            if (Engine.queueVersion() == version + 1 && (acknowledged || reply == null)) {
                silentAppend = version + 1
            }
            if (status == "listener" || status == "changed" || Engine.queueVersion() != version) retireMix()
        }
    }

    private var cursorWrites = 0

    // Move/remove/insert are engine commands. If a refill committed in Go
    // but isn't visible yet, apply the user's edit to the rows they saw.
    private fun editMix(edit: (MutableList<Track>) -> Unit): Boolean {
        if (installingMix == null && fetchingMix == null && playingMix == null) return false
        replaceMix()
        val rows = queue.toMutableList()
        val current = rows.getOrNull(index)
        edit(rows)
        queue = rows
        index = rows.indexOfFirst { it === current }.takeIf { it >= 0 } ?: index
        reconcilePreload()
        pushImmediate()
        return true
    }

    fun start() {
        refreshLikedIds()
        refreshOfflineIds()
        startPolling()
    }

    /**
     * Runs the poll loop without the account data [start] fetches, to play
     * cached tracks while nobody is logged in (No-Internet screen). A later
     * [start], once sign-in succeeds, keeps this loop and what it is playing.
     */
    fun startOffline() {
        if (!suspended) startPolling()
    }

    private fun startPolling() {
        if (pollJob?.isActive == true) return
        lastFinished = Engine.finishedCount()
        lastEngineQueueVersion = Engine.queueVersion()
        pollJob = scope.launch {
            while (isActive) {
                poll()
                delay(POLL_MS)
            }
        }
    }

    /**
     * Taken when a request starts, asked when its answer is there: false once a sign-out
     * has begun or another listener is logged in.
     */
    internal fun listenerGuard(): () -> Boolean {
        val generation = listenerGen
        val listener = Engine.libraryListener()
        return { !suspended && generation == listenerGen && listener == Engine.libraryListener() }
    }

    // ---- queue control ----

    // Nothing plays while a sign-out runs. The connected player takes no songs from here:
    // say so, and leave the queue as it is.
    private fun refused(): Boolean {
        if (suspended) return true
        if (!Engine.connectedOwnMusic()) return false
        _messages.tryEmit(R.string.device_own_songs)
        return true
    }

    fun playQueue(tracks: List<Track>, startIndex: Int) {
        if (tracks.isEmpty() || refused()) return
        starts++
        replaceMix()
        queue = tracks
        index = startIndex.coerceIn(0, tracks.lastIndex)
        startCurrent()
    }

    fun playSingle(track: Track) = playQueue(listOf(track), 0)

    /** Plays [track], appending it after the current item if a queue exists. */
    fun playNow(track: Track) {
        if (refused()) return
        replaceMix()
        if (queue.isEmpty()) {
            playSingle(track)
        } else {
            val mutable = queue.toMutableList()
            val at = (index + 1).coerceIn(0, mutable.size)
            mutable.add(at, track)
            queue = mutable
            index = at
            startCurrent()
        }
    }

    /**
     * Populates the offline media cache for [track] (raw ciphertext + plan meta)
     * so it can later play with zero network, reporting the outcome via
     * [downloadEvents] and, on success, marking the id in [offlineIds]. Premium-
     * only and requires the raw-stream cache enabled in Settings — the engine
     * rejects otherwise, surfaced as [DownloadEvent.OfflineFailed]. Episodes
     * resolve through a different path and aren't cacheable here.
     */
    fun downloadForOffline(track: Track) {
        if (track.isEpisode) return
        val wanted = listenerGuard()
        scope.launch {
            val permit = DownloadNetwork.permission(track.name, pin = true) ?: return@launch
            _downloadEvents.emit(DownloadEvent.Started(track.name))
            val json = Engine.downloadForOffline(track.id, permit)
            if (!wanted()) return@launch
            val event = parseOffline(json, track.name)
            // A profile switch stops the download even when it fails and the listener stays.
            if (event is DownloadEvent.OfflineFailed && "context canceled" in event.error) return@launch
            if (event is DownloadEvent.OfflineReady) {
                // A full cache evicts some other track. Replace the set from the
                // engine instead of only inserting this id.
                refreshOfflineIds()
            }
            _downloadEvents.emit(event)
        }
    }

    private fun parseOffline(json: String, trackName: String): DownloadEvent =
        runCatching {
            val o = JSONObject(json)
            val err = o.optString("error")
            if (err.isNotBlank()) {
                DownloadEvent.OfflineFailed(trackName, error = err, code = o.optString("code"))
            } else {
                DownloadEvent.OfflineReady(trackName, alreadyCached = o.optString("status") == "already_cached")
            }
        }.getOrDefault(DownloadEvent.OfflineFailed(trackName, error = ""))

    // ---- radio ("song radio" / "artist radio") ----
    // Seed a mix and play it through the normal queue path (mirrors Flow).

    // Counts what the listener asked to hear, or to stop. A mix plays only while nothing
    // was asked for after it.
    private var starts = 0

    // Plays the songs of a mix. False when there are none, but not when something else was
    // asked for while they loaded.
    private suspend fun playRadio(load: suspend () -> List<Track>): Boolean {
        val mine = ++starts
        val wanted = listenerGuard()
        val tracks = load()
        if (mine != starts || !wanted()) return true
        playQueue(tracks, 0)
        return tracks.isNotEmpty()
    }

    /** Starts a "song radio" seeded from [track] (the seed stays first) and plays it. */
    fun startTrackRadio(track: Track) {
        scope.launch {
            if (!playRadio { Engine.trackMix(track.id) }) _messages.tryEmit(R.string.radio_failed)
        }
    }

    /** Starts an "artist radio" seeded from [artistId] and plays it. */
    fun startArtistRadio(artistId: String) {
        scope.launch {
            if (!playRadio { Engine.artistMix(artistId) }) _messages.tryEmit(R.string.radio_failed)
        }
    }

    /** Plays a new mix of the themed radio [id]; false when there is none. */
    suspend fun startStation(id: String): Boolean = playRadio { Engine.stationTracks(id) }

    // B15: manual skip honors shuffle + repeat, mirroring the poll's natural-
    // completion policy — shuffle jumps to a random other track, repeat-all wraps
    // past the ends. Repeat-one governs auto-advance only, so it doesn't block a
    // deliberate skip. null means "nowhere to go".
    private fun manualNextIndex(): Int? = when {
        queue.isEmpty() -> null
        shuffleEnabled && queue.size > 1 -> queue.indices.filter { it != index }.random()
        index < queue.lastIndex -> index + 1
        repeatMode == 1 -> 0
        else -> null
    }

    // The prev target when it isn't a restart: a random other track under
    // shuffle, the previous row, or (repeat-all) a wrap to the end. null means
    // "restart the current track" (prev at index 0 with no wrap).
    private fun manualPrevIndex(): Int? = when {
        queue.isEmpty() -> null
        shuffleEnabled && queue.size > 1 -> queue.indices.filter { it != index }.random()
        index > 0 -> index - 1
        repeatMode == 1 -> queue.lastIndex
        else -> null
    }

    fun next() {
        if (Engine.connectedOwnMusic()) {
            control { Engine.deviceNext() }
            return
        }
        val target = manualNextIndex() ?: return
        index = target
        startCurrent()
    }

    fun prev() {
        if (Engine.connectedOwnMusic()) {
            control { Engine.devicePrev() }
            return
        }
        // Past a few seconds, "prev" restarts the current track (matches every
        // music player); otherwise step back honoring shuffle/repeat, and at the
        // very start with no wrap, restart instead.
        if (Engine.positionMs() > 3000L) {
            control { Engine.seek(0) }
            return
        }
        val target = manualPrevIndex()
        if (target == null) {
            control { Engine.seek(0) }
        } else {
            index = target
            startCurrent()
        }
    }

    fun jumpTo(i: Int) {
        if (i in queue.indices && !refused()) {
            starts++
            index = i
            startCurrent()
        }
    }

    // ---- queue editing (P4 native queue editor) ----
    // These mutate the ENGINE queue via the edit exports rather than the local
    // list; each bumps QueueVersion, which the poll's adoptEngineQueueIfChanged
    // pulls back in to re-sync `queue`/`index` + the UI. Keeping the engine as the
    // single source of truth means remote controllers stay consistent and the
    // cursor/history follow moves + removes engine-side.

    // Engine version alone cannot see a local edit waiting for its worker.
    private var editsPending = 0
    private var editSerial = 0L

    private fun submitQueueEdit(edit: suspend () -> Unit) {
        editsPending++
        editSerial++
        val generation = listenerGen
        scope.launch {
            try {
                edit()
                // During a sign-out the engine still has the queue that is gone here.
                if (generation == listenerGen) adoptAfterEdit()
            } finally {
                editsPending--
            }
        }
    }

    /** The caller stays on Main before and after the asynchronous disk check. */
    internal fun savedPlaybackGuard(): () -> Boolean {
        val rows = queue
        val cursor = index
        val generation = startGen
        val asked = starts
        val edit = editSerial
        val version = Engine.queueVersion()
        val nativeIndex = Engine.queueIndex()
        val finished = Engine.finishedCount()

        fun stable() = !casting() && !startInFlight && !queuePushInFlight && cursorWrites == 0 &&
            editsPending == 0 && installingMix == null && fetchingMix == null
        val idle = stable()
        return {
            idle && stable() && generation == startGen && asked == starts && edit == editSerial &&
                rows === queue && cursor == index && version == Engine.queueVersion() &&
                nativeIndex == Engine.queueIndex() && finished == Engine.finishedCount()
        }
    }

    /** Reorders the queue (from -> to). from==to and out-of-range are no-ops. */
    fun moveInQueue(from: Int, to: Int) {
        if (from == to || from !in queue.indices || to !in queue.indices) return
        if (from in queue.indices && to in queue.indices && from != to && editMix { it.add(to, it.removeAt(from)) }) return
        if (casting()) {
            // The engine snapshot is the other device's queue. This list is the
            // one this phone will send, so the move stays here.
            moveLocal(from, to)
            return
        }
        submitQueueEdit { Engine.queueMove(from, to) }
    }

    /** Removes the queue row at [i]. The engine refuses to drop the playing row. */
    fun removeFromQueue(i: Int) {
        if (i !in queue.indices || i == index) return
        if (i in queue.indices && i != index && editMix { it.removeAt(i) }) return
        if (casting()) {
            queue = queue.toMutableList().apply { removeAt(i) }
            if (i < index) index--
            pushImmediate()
            return
        }
        submitQueueEdit { Engine.queueRemove(i) }
    }

    /** Inserts [track] immediately after the current row (keeps playing). */
    fun playNext(track: Track) {
        if (refused()) return
        if (casting()) {
            insertLocal(track, if (index < 0) 0 else index + 1)
            return
        }
        if (editMix { it.add((index + 1).coerceIn(0, it.size), track) }) return
        val json = queueJson(listOf(track))
        submitQueueEdit { Engine.queueInsertNext(json) }
    }

    /**
     * Appends [track] to the end of the queue. There is no engine "append"
     * export, so this mutates the app queue (new reference) and lets the next
     * push mirror the full list into the engine. Starts playback when the queue
     * is empty.
     */
    fun addToQueue(track: Track) {
        if (refused()) return
        replaceMix()
        if (queue.isEmpty()) {
            playSingle(track)
            return
        }
        queue = queue + track
        pushImmediate()
    }

    /** Clears the queue and stops playback (removing the playing row too). */
    fun clearQueue() = stopPlayback()

    /** Replays the current queue row. Toggle-pause does not restart an errored stream. */
    fun retryPlayback() {
        if (!refused()) startCurrent()
    }

    fun togglePause() {
        if (_state.value.state == Engine.ERROR) {
            retryPlayback()
            return
        }
        control { Engine.togglePause() }
    }

    fun pause() = control { Engine.pause() }

    fun resume() = control { Engine.resume() }

    fun seek(ms: Long) = control { Engine.seek(ms) }

    fun setVolume(v: Double) = control { Engine.setVolume(v.coerceIn(0.0, 1.0)) }

    fun setEpisodeSpeed(speed: Double) = control { Engine.setEpisodeSpeed(speed) }

    fun stopPlayback() {
        if (suspended) return
        dropQueue()
        stopInFlight++
        scope.launch {
            withContext(Dispatchers.IO) { Engine.stop() }
            stopInFlight--
            pushImmediate()
        }
        scope.launch { Engine.clearPreload() }
        pushImmediate()
    }

    private fun dropQueue() {
        starts++
        replaceMix()
        startGen++
        startInFlight = false
        skippedInRow = 0
        queue = emptyList()
        index = -1
        preloadedId = null
    }

    // Drops what the last listener played, liked and kept, and every answer still on its
    // way for them. The engine empties its own queue: nothing is sent to it from here.
    private fun forgetListener() {
        listenerGen++
        dropQueue()
        syncedQueueRef = queue
        syncedIndex = index
        queuePushInFlight = false
        lastFinished = Engine.finishedCount()
        lastEngineQueueVersion = Engine.queueVersion()
        _autoplayAsk.value = false
        clearLikes()
        lastCacheVersion = -1L
        _offlineIds.value = emptySet()
        _state.value = PlayerState()
    }

    /** Before Go signs out. It needs its queue and its song until it has saved them. */
    fun suspendForLogout() {
        suspended = true
        pollJob?.cancel()
        pollJob = null
        forgetListener()
    }

    /** Go has signed out: cached songs may play again without a login. */
    fun endSuspension() {
        suspended = false
    }

    /** After Go has switched the Family profile and saved the last one's session. */
    fun resetForProfileSwitch() {
        forgetListener()
        refreshLikedIds()
        refreshOfflineIds()
    }

    fun refreshOfflineIds() {
        val generation = listenerGen
        scope.launch {
            val version = Engine.cacheVersion()
            val key = Engine.savedListener()
            val ids = Engine.cacheInfo(key).tracks.map { it.id }.toSet()
            if (generation != listenerGen) return@launch
            // A commit during the read makes this set stale. Drop it and let the
            // next poll load the newer one, instead of painting over that load.
            if (Engine.cacheVersion() != version || Engine.savedListener() != key) {
                lastCacheVersion = -1L
                return@launch
            }
            lastCacheVersion = version
            _offlineIds.value = ids
        }
    }

    // Loads the saved session into the engine and adopts that queue. Resume is
    // always an explicit action; this never runs on launch. Like the dismissal, it is
    // for [listener] alone, however late the engine gets to it.
    fun resumeSavedSession(listener: String, onDone: (Boolean) -> Unit) {
        starts++
        replaceMix()
        val wanted = listenerGuard()
        scope.launch {
            val saved = Engine.savedSession()
            val ok = saved != null && wanted() && Engine.resumeSession(listener) && wanted()
            if (ok && saved != null) {
                queue = saved.tracks
                index = saved.index
                syncedQueueRef = queue
                syncedIndex = index
                lastEngineQueueVersion = Engine.queueVersion()
                preloadedId = null
                pushImmediate()
            }
            onDone(ok)
        }
    }

    fun dismissSavedSession(listener: String, onDone: (Boolean) -> Unit) {
        scope.launch { onDone(Engine.clearSession(listener)) }
    }

    // B4: set repeat mode locally and forward to the engine (which forwards to
    // any connected remote). mode: 0=off, 1=all, 2=one.
    fun setRepeat(mode: Int) {
        if (Engine.connectedOwnMusic()) return // its repeat is its own
        repeatMode = mode.coerceIn(0, 2)
        sendMode { Engine.setRepeat(repeatMode) }
        reconcilePreload()
    }

    // B4: toggle shuffle locally and forward to the engine / any connected remote.
    fun setShuffle(on: Boolean) {
        shuffleEnabled = on
        sendMode { Engine.setShuffle(if (on) 1 else 0) }
        reconcilePreload()
    }

    // Forwards a local repeat/shuffle change to the engine off the main thread (a
    // routed Connect device makes this a 15s-timeout HTTP call) while suppressing
    // the poll's mode reconciliation until it lands, so the UI can't flicker back
    // to the engine's pre-change value in between.
    private fun sendMode(block: () -> Unit) {
        if (suspended) return
        modeSendInFlight++
        scope.launch {
            withContext(Dispatchers.IO) { block() }
            modeSendInFlight--
            pushImmediate()
        }
    }

    // ---- truthful favourites ----

    /** Refresh the cached liked-id set from engine truth (login + after a toggle). */
    fun refreshLikedIds() {
        val listener = Engine.libraryListener()
        if (listener != likesListener) clearLikes()
        likesListener = listener
        if (listener.isBlank()) return
        val revision = ++likeRevision
        scope.launch {
            // Null when the read failed: the hearts that are known stay.
            val ids = Engine.favoritesOrNull()?.mapTo(HashSet()) { it.id } ?: return@launch
            if (revision == likeRevision && listener == Engine.libraryListener()) _likedIds.value = ids
        }
    }

    private fun clearLikes() {
        likeRevision++
        likesListener = ""
        pendingLikes.clear()
        _likedIds.value = emptySet()
    }

    /**
     * Optimistically flips the heart, then reconciles: on success re-pulls the
     * authoritative id set; on failure reverts the cache and signals a snackbar
     * revert via [favoriteFailures]. Episodes aren't favouritable.
     */
    fun toggleFavorite(track: Track, listener: String) {
        if (track.isEpisode || listener != likesListener) return
        val id = track.id
        if (listener.isEmpty() || listener != Engine.libraryListener() || !pendingLikes.add(id)) return
        likeRevision++
        val wasLiked = _likedIds.value.contains(id)
        _likedIds.value = if (wasLiked) _likedIds.value - id else _likedIds.value + id
        scope.launch {
            val confirmed = Engine.setLibraryFavorite(listener, "track", id, !wasLiked)
            if (listener != likesListener || listener != Engine.libraryListener()) return@launch
            pendingLikes.remove(id)
            if (!confirmed) {
                _likedIds.value = if (wasLiked) _likedIds.value + id else _likedIds.value - id
                _favoriteFailures.emit(Unit)
            }
            if (pendingLikes.isEmpty()) refreshLikedIds()
        }
    }

    // When routed to a Connect device these engine calls do synchronous HTTP
    // (15s timeout), so they must never run on the main thread.
    private fun control(block: () -> Unit) {
        if (suspended) return
        scope.launch {
            withContext(Dispatchers.IO) { block() }
            pushImmediate()
        }
    }

    private fun startCurrent() {
        val t = queue.getOrNull(index) ?: return
        val gen = ++startGen
        startInFlight = true
        // A full play discards any armed preload engine-side; forget ours too so
        // armPreload() re-arms (or clears) from scratch after the start lands.
        preloadedId = null
        scope.launch {
            val result = if (t.isEpisode) {
                if (Engine.playEpisode(t.id, t.durationMs)) Engine.PlayResult.STARTED else Engine.PlayResult.FAILED
            } else {
                Engine.play(t.id, t.durationMs)
            }
            if (gen == startGen) {
                // Baseline from the moment the new track replaced the old one, so a
                // natural finish during the async start can't trigger an advance.
                // On a start the engine supplies it: the counter read here could
                // already include the new track's own end (its cached audio was
                // gone, so it was skipped at once), and that step would be lost.
                lastFinished =
                    if (result == Engine.PlayResult.STARTED) Engine.playFinishedBase() else Engine.finishedCount()
                startInFlight = false
                if (result == Engine.PlayResult.UNAVAILABLE && skipUnavailable()) {
                    return@launch // the next track's start took over
                }
                if (result != Engine.PlayResult.UNAVAILABLE) skippedInRow = 0
                // Gapless: arm the deterministic next track once this one is live.
                armPreload()
            }
            pushImmediate()
        }
        pushImmediate()
    }

    // A track Deezer can't serve at all (pulled from the catalogue, no
    // playable replacement, no preview) moves the queue on to the next track,
    // like the web player, instead of stopping playback on it. Each queue entry
    // is tried at most once in a row. Returns whether a new start was issued.
    private fun skipUnavailable(): Boolean {
        skippedInRow++
        val target = manualNextIndex()
        if (target == null || skippedInRow > MAX_UNAVAILABLE_SKIPS || skippedInRow >= queue.size) {
            skippedInRow = 0
            return false
        }
        index = target
        startCurrent()
        return true
    }

    // ---- gapless preload ----
    // Mirrors the desktop GUIs: after a track starts (or the queue's shape
    // changes), resolve the NEXT deterministic queue entry engine-side so the
    // boundary swap is seamless; discard the armed track when the upcoming one
    // stops being knowable. Preload failures just leave the armed id null, so
    // poll() falls back to the plain full-resolve advance.

    // The queue position poll() will advance to when the current track ends
    // naturally, or null when it isn't knowable up front (shuffle, repeat-one,
    // end of queue without repeat-all).
    private fun deterministicNextIndex(): Int? = when {
        queue.isEmpty() || shuffleEnabled || repeatMode == 2 -> null
        index < queue.lastIndex -> index + 1
        repeatMode == 1 -> 0
        else -> null
    }

    // The track worth preloading, or null. Only when the engine performs a
    // seamless boundary swap (gapless or crossfade — it drops the preload
    // otherwise), and never around episodes (they resolve through a different
    // engine path) or while routed to a Connect remote (the remote streams its
    // own audio; a local preload would download a duplicate stream for nothing).
    private fun nextTrackForPreload(): Track? {
        if (!Engine.gapless() && Engine.crossfadeMs() == 0) return null
        if (queue.getOrNull(index)?.isEpisode == true) return null
        if (Engine.connectedDevice().isNotBlank()) return null
        val next = queue.getOrNull(deterministicNextIndex() ?: return null) ?: return null
        return if (next.isEpisode) null else next
    }

    private suspend fun armPreload() {
        val next = nextTrackForPreload()
        if (next != null) {
            if (next.id == preloadedId) return
            preloadedId = next.id
            // Engine.preload suspends on Dispatchers.IO; a concurrent skip/queue change
            // may re-arm a different id meanwhile. Only clear if we're still the armed one.
            if (!Engine.preload(next.id) && preloadedId == next.id) preloadedId = null
        } else if (preloadedId != null) {
            preloadedId = null
            Engine.clearPreload()
        }
    }

    // A shuffle/repeat change can invalidate an armed linear-next preload:
    // re-arm with the new deterministic next when there is one, otherwise
    // discard the stale preload so the boundary can never swap into a track
    // the queue won't actually play.
    private fun reconcilePreload() {
        scope.launch { armPreload() }
    }

    // B1: drive repeat/shuffle from engine truth so the UI reflects casting and
    // external/remote changes. Suppressed while a local change is in flight (see
    // sendMode) so we don't fight our own not-yet-applied toggle.
    private fun syncModesFromEngine() {
        if (modeSendInFlight > 0) return
        val r = Engine.repeatMode()
        val s = Engine.shuffleOn()
        if (r != repeatMode || s != shuffleEnabled) {
            repeatMode = r
            shuffleEnabled = s
            reconcilePreload()
        }
    }

    // True while this phone is sending tracks to another device. The engine
    // snapshot is that device's queue, often the one track just sent. Adopting
    // it would replace the list this phone still has to send.
    private fun casting(): Boolean = Engine.connectedDevice().isNotBlank()

    private fun moveLocal(from: Int, to: Int) {
        val item = queue[from]
        val mutable = queue.toMutableList()
        mutable.removeAt(from)
        mutable.add(to, item)
        index = when {
            index == from -> to
            from < index && to >= index -> index - 1
            from > index && to <= index -> index + 1
            else -> index
        }
        queue = mutable
        pushImmediate()
    }

    private fun insertLocal(track: Track, at: Int) {
        if (queue.isEmpty()) {
            queue = listOf(track)
            index = 0
            startCurrent()
            return
        }
        val mutable = queue.toMutableList()
        mutable.add(at.coerceIn(0, mutable.size), track)
        queue = mutable
        pushImmediate()
    }

    // Replace queue and cursor from one engine snapshot. Does not start audio:
    // a paused edit must stay paused, and a remote Next has already started.
    private fun applySnapshot(snap: QueueSnapshot, silent: Boolean = false) {
        retireMix()
        lastEngineQueueVersion = snap.version
        queue = snap.tracks
        index = if (snap.tracks.isEmpty()) -1 else snap.index.coerceIn(0, snap.tracks.lastIndex)
        syncedQueueRef = queue
        syncedIndex = index
        preloadedId = null
        if (silent) {
            pushImmediate()
            return
        }
        lastFinished = Engine.finishedCount()
        val adoptedId = queue.getOrNull(index)?.id
        val now = Engine.nowPlaying()
        val st = Engine.state()
        val live = st == Engine.PLAYING || st == Engine.LOADING || st == Engine.PAUSED
        if (live && now != null && now.id == adoptedId) scope.launch { armPreload() }
        pushImmediate()
    }

    private suspend fun adoptAfterEdit() {
        if (casting()) return
        val snap = Engine.queueSnapshot() ?: return
        applySnapshot(snap)
    }

    // Adopt a content change even when the cursor did not move, and a cursor
    // change even when the version did not. Returns true when this tick was
    // consumed, so the finish counter cannot advance a second time.
    private fun adoptEngineQueueIfChanged(): Boolean {
        // An append becomes visible in Go before its worker returns to Main.
        // Leave that version for the refill path, which never issues Play.
        if (queuePushInFlight || casting() || installingMix != null || fetchingMix != null) return false
        val v = Engine.queueVersion()
        val cursor = Engine.queueIndex()
        val contentChanged = v != lastEngineQueueVersion
        val cursorChanged = cursor != index
        if (!contentChanged && !cursorChanged) return false
        if (!contentChanged) {
            if (cursor !in queue.indices) return false
            index = cursor
            syncedIndex = index
            preloadedId = null
            lastFinished = Engine.finishedCount()
            scope.launch { armPreload() }
            pushImmediate()
            return true
        }
        // A missed read is not applied and is not marked seen. Returning true
        // holds this tick's finish advance so the old rows are not played on.
        val snap = Engine.queueSnapshot() ?: return true
        val silent = silentAppend == snap.version && snap.tracks.size > queue.size &&
            queue.indices.all { queue[it].id == snap.tracks[it].id }
        silentAppend = null
        applySnapshot(snap, silent)
        return true
    }

    private fun poll() {
        if (startInFlight) {
            push()
            return
        }
        // Eviction and a finished download move CacheVersion. Reload the badge
        // set only then: CacheJSON reads the disk, the version does not.
        val cacheVersion = Engine.cacheVersion()
        if (cacheVersion != lastCacheVersion) {
            lastCacheVersion = cacheVersion
            refreshOfflineIds()
        }
        syncModesFromEngine()
        if (installingMix != null) return
        if (adoptEngineQueueIfChanged()) {
            // A successful adopt already pushed. A missed read did not, and it
            // left the seen version alone so the next tick tries again. Still
            // publish position and transport; the finish block is what waits.
            if (Engine.queueVersion() != lastEngineQueueVersion) push()
            return
        }
        refillMix()
        val finished = Engine.finishedCount()
        if (finished > lastFinished) {
            lastFinished = finished
            // Gapless: if the deterministic next entry was preloaded and the
            // engine is still playing past the boundary, it already swapped
            // into that track seamlessly — advance the queue pointer WITHOUT
            // re-issuing a play (which would cut the audio for a re-resolve),
            // then arm the new next. Any other outcome (preload failed, engine
            // stopped, mode changed) falls through to the full-resolve advance.
            val n = deterministicNextIndex()
            if (n != null && preloadedId != null && preloadedId == queue.getOrNull(n)?.id &&
                Engine.state() == Engine.PLAYING
            ) {
                index = n
                preloadedId = null
                scope.launch { armPreload() }
                push()
                return
            }
            if (repeatMode == 2) {
                // Repeat-one: re-start the same track.
                startCurrent()
                return
            }
            if (shuffleEnabled && queue.size > 1) {
                index = queue.indices.filter { it != index }.random()
                startCurrent()
                return
            }
            if (index < queue.lastIndex) {
                // Advance to the next track in the queue.
                index++
                startCurrent()
                return
            }
            if (repeatMode == 1 && queue.isNotEmpty()) {
                // Repeat-all: wrap to the beginning.
                index = 0
                startCurrent()
                return
            }
            considerAutoplay()
            return
        }
        push()
    }

    // The queue itself has nowhere to go. Similar tracks continue only when
    // the listener asked for that, and never for an episode, a cast, or a
    // sleep timer that is stopping at this track.
    private fun considerAutoplay() {
        val seed = queue.getOrNull(index)
        if (casting() || seed == null || seed.isEpisode || Engine.sleepEndOfTrack()) {
            push()
            return
        }
        if (Engine.autoplay()) {
            refillSimilar(seed)
            push()
            return
        }
        if (!Engine.autoplayOffered()) _autoplayAsk.value = true
        push()
    }

    fun acceptAutoplay() {
        _autoplayAsk.value = false
        Engine.setAutoplay(true)
        val seed = queue.getOrNull(index) ?: return
        if (seed.isEpisode) return
        refillSimilar(seed)
    }

    fun declineAutoplay() {
        _autoplayAsk.value = false
        Engine.markAutoplayOffered()
    }

    private fun refillSimilar(seed: Track) {
        if (autoplayBusy) return
        autoplayBusy = true
        val wanted = listenerGuard()
        scope.launch {
            val mix = runCatching { Engine.trackMix(seed.id) }.getOrDefault(emptyList())
            val have = queue.map { it.id }.toSet()
            val fresh = mix.filter { it.id.isNotEmpty() && it.id !in have && !it.isEpisode }
            autoplayBusy = false
            if (!wanted() || queue.getOrNull(index)?.id != seed.id) return@launch
            if (fresh.isEmpty()) {
                _messages.tryEmit(R.string.autoplay_none)
                push()
                return@launch
            }
            val at = queue.size
            queue = queue + fresh
            index = at
            startCurrent()
        }
    }

    private fun push() {
        if (suspended) return
        val connectedDevice = Engine.connectedDevice()
        val ownMusic = connectedDevice.isNotBlank() && Engine.connectedOwnMusic()
        val queueTrack = queue.getOrNull(index)
        // B3: when routed to a remote device, always reflect the remote's now-playing
        //     track (Engine.nowPlaying() carries the correct artistId and title).
        // B1: for local podcast episodes the engine enriches metadata asynchronously
        //     via fetchEpisodeMeta; prefer Engine.nowPlaying() so we get the updated info.
        // The engine names its last song also after a stop. With an empty queue here that
        // counts only while it plays or waits, which something else has started then.
        val stopping = stopInFlight > 0 && connectedDevice.isBlank() && queueTrack == null
        val engineState = if (stopping) Engine.STOPPED else Engine.state()
        val current = when {
            connectedDevice.isNotBlank() -> Engine.nowPlaying()
            queueTrack?.isEpisode == true -> Engine.nowPlaying() ?: queueTrack
            queueTrack != null -> queueTrack
            engineState == Engine.STOPPED || engineState == Engine.ERROR -> null
            else -> Engine.nowPlaying()
        }
        _state.value = PlayerState(
            current = current,
            state = engineState,
            positionMs = if (stopping) 0L else Engine.positionMs(),
            durationMs = if (stopping) 0L else Engine.durationMs(),
            volume = Engine.volume(),
            format = if (stopping) "" else Engine.format(),
            queue = if (ownMusic) emptyList() else queue,
            index = if (ownMusic) -1 else index,
            connectedDevice = connectedDevice,
            ownMusic = ownMusic,
            repeatMode = repeatMode,
            shuffle = shuffleEnabled,
            preview = current != null && Engine.isPreview(),
            episodeSpeed = Engine.episodeSpeed(),
            listener = Engine.libraryListener(),
        )
        syncEngineQueue()
    }

    // ---- engine queue sync ----
    // Mirror the app-owned queue into the engine on every push(): when the queue
    // CONTENT changes (new reference) push the full list + cursor; when only the
    // playing row moves push just the cursor. Lets remote /status show the real
    // queue and lets the engine own gapless-promote over the synced queue. Cheap
    // when nothing changed (reference + int compare), so it's safe on the poll.
    private fun syncEngineQueue() {
        // While casting, SetQueueJSON would write this phone's list into the
        // local engine. The snapshot the poll reads is the other device, so a
        // later adopt would copy that one track back over the album.
        if (casting()) return
        val q = queue
        val i = index
        when {
            q !== syncedQueueRef -> {
                replaceMix()
                syncedQueueRef = q
                syncedIndex = i
                val json = queueJson(q)
                val generation = listenerGen
                queuePushInFlight = true
                scope.launch {
                    Engine.setQueueJson(json)
                    if (generation != listenerGen) return@launch
                    Engine.setQueueIndex(i)
                    if (generation != listenerGen) return@launch
                    // Our own SetQueueJSON bumped QueueVersion; record it so the
                    // poll's adoption doesn't mistake our push for a remote edit.
                    lastEngineQueueVersion = Engine.queueVersion()
                    queuePushInFlight = false
                }
            }
            i != syncedIndex -> {
                syncedIndex = i
                cursorWrites++
                scope.launch {
                    try {
                        Engine.setQueueIndex(i)
                    } finally {
                        cursorWrites--
                    }
                }
            }
        }
    }

    // Serialises the queue into the engine's list wire shape (only id is strictly
    // required, but durationMs feeds remote end-of-track detection).
    private fun queueJson(tracks: List<Track>): String {
        val arr = JSONArray()
        for (t in tracks) {
            val artists = JSONArray()
            for (a in t.artists) artists.put(JSONObject().put("id", a.id).put("name", a.name))
            arr.put(
                JSONObject()
                    .put("id", t.id)
                    .put("name", t.name)
                    .put("durationMs", t.durationMs)
                    .put("artistLine", t.artistLine)
                    .put("artistId", t.artists.firstOrNull()?.id ?: "")
                    .put("artists", artists)
                    .put("albumName", t.albumName)
                    .put("artworkUrl", t.artworkUrl)
                    .put("explicit", t.explicit)
                    .apply { if (t.isEpisode) put("kind", "episode") },
            )
        }
        return arr.toString()
    }

    // Reflect a user action immediately without waiting for the next poll tick.
    private fun pushImmediate() = push()

    companion object {
        private const val POLL_MS = 500L
        // Cap on unplayable tracks skipped in a row, so a queue where nothing
        // plays can't spin through the network.
        private const val MAX_UNAVAILABLE_SKIPS = 20
    }
}
