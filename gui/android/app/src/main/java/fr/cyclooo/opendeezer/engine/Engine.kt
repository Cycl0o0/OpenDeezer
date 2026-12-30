package fr.cyclooo.opendeezer.engine

import fr.cyclooo.opendeezer.DownloadPermit
import fr.cyclooo.opendeezer.DownloadNetwork
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import odmobile.Odmobile
import org.json.JSONObject

/**
 * Thin Kotlin facade over the gomobile-bound [Odmobile] static methods.
 *
 * Note: gomobile maps Go `int` to Java `long`, so engine getters such as
 * [state]/[quality]/[crossfadeMs]/[finishedCount] return Long and the
 * corresponding setters take Long arguments. Everything that touches the
 * network is exposed as a suspend function pinned to [Dispatchers.IO].
 */
object Engine {

    // Player states (mirror audio.State in the Go core).
    const val STOPPED = 0
    const val LOADING = 1
    const val PLAYING = 2
    const val PAUSED = 3
    const val ERROR = 4

    // ---- lifecycle / account ----

    suspend fun init(arl: String): Boolean = withContext(Dispatchers.IO) {
        try {
            Odmobile.init(arl)
        } catch (_: Throwable) {
            false
        }
    }

    fun loggedIn(): Boolean = runCatching { Odmobile.loggedIn() }.getOrDefault(false)

    // Why the most recent [init] failed: 0 ok, 1 ARL expired/invalid, 2 no
    // internet, 3 other. Only meaningful right after [init] returned false.
    // gomobile maps Go int -> Java long, hence toInt(); defaults to 3 (other).
    fun loginErrorKind(): Int = runCatching { Odmobile.loginErrorKind().toInt() }.getOrDefault(3)

    // True while the engine runs without a Deezer session: the last [init] found
    // no network and no earlier one logged in. The tracks [cacheInfo] lists
    // still play then; everything that needs Deezer fails.
    fun offlineMode(): Boolean = runCatching { Odmobile.offlineMode() }.getOrDefault(false)

    suspend fun account(): Account? = withContext(Dispatchers.IO) {
        Json.account(runCatching { Odmobile.account() }.getOrNull())
    }

    fun setClientInfo(client: String, device: String) {
        runCatching { Odmobile.setClientInfo(client, device) }
    }

    // Tears the engine session down: stops playback, closes the control server
    // and Connect-host advertising, and forgets the Deezer client so a later
    // init starts fresh. Suspend — it closes network listeners.
    suspend fun logout() = io { runCatching { Odmobile.logout() }.let {} }

    // Checks GitHub for a newer release. Network-bound and best-effort — a
    // failure (offline, rate-limited, etc.) just yields null, never a crash.
    suspend fun checkUpdate(): UpdateInfo? = io { Json.updateInfo(runCatching { Odmobile.checkUpdate() }.getOrNull()) }

    // ---- browse (all network; return parsed models) ----

    suspend fun favorites(): List<Track> = personal { Json.tracks(Odmobile.favorites()) }

    // Client-side favourite check: the engine has no dedicated lookup, so we
    // reconcile against the loaded favourites list. Best-effort — false on error.
    suspend fun isFavorite(id: String): Boolean =
        runCatching { favorites().any { it.id == id } }.getOrDefault(false)

    fun savedListener(): String = Odmobile.offlineListenerKey().orEmpty()

    internal suspend fun savedCall(listener: String, request: JSONObject): JSONObject? = io {
        if (listener.isBlank() || listener != savedListener()) return@io null
        if (request.optString("action") in setOf("prepare", "start")) DownloadNetwork.sync()
        val reply = runCatching {
            JSONObject(Odmobile.offlineCollectionsJSON(listener, request.toString()))
        }.getOrNull()
        reply?.takeIf { savedListener() == listener }
    }

    fun libraryListener(): String = Odmobile.libraryListener().orEmpty()

    // One listener's pages, "" when there are none. Coming back to a listener makes new ones.
    private class Pages(val listener: String)
    private val onScreen = MutableStateFlow(Pages(""))

    /** Called when the pages of [listener] replace the last ones, and with "" when no pages are left. */
    internal fun shows(listener: String) {
        onScreen.value = Pages(listener)
    }

    // For an answer that depends on who is logged in. A switch reaches the engine before it
    // reaches the pages: what already is the next listener's waits until the pages that asked
    // for it are gone.
    private suspend fun <T> personal(read: () -> T): T {
        val asked = onScreen.value
        val (answer, now) = io { read() to libraryListener() }
        onScreen.first { it !== asked || it.listener.isEmpty() || it.listener == now }
        return answer
    }

    // An account change already admitted to Go can finish after Settings closes.
    // Wait for that reply before reading the setting in the next view.
    private val filterCalls = kotlinx.coroutines.sync.Mutex()
    internal suspend fun aiContentFilter(listener: String, action: String, active: () -> Boolean): JSONObject? =
        filterCalls.withLock {
            io {
                if (listener.isBlank() || listener != libraryListener() || !active()) return@io null
                val result = runCatching { JSONObject(Odmobile.aiContentFilterJSON(listener, action)) }.getOrNull()
                if (listener == libraryListener()) result else JSONObject().put("status", "listener")
            }
        }

    suspend fun library(listener: String): LibrarySnapshot? = io {
        if (listener.isBlank() || listener != libraryListener()) return@io null
        val rows = Json.library(Odmobile.libraryJSON(), listener)
        rows?.takeIf { libraryListener() == listener }
    }

    suspend fun setLibraryFavorite(listener: String, kind: String, id: String, on: Boolean): Boolean =
        io { Odmobile.setLibraryFavorite(listener, kind, id, on) }

    suspend fun removeLibraryTrack(listener: String, playlist: String, track: String): Boolean =
        io { Odmobile.editLibraryPlaylist(listener, "remove", playlist, track) }

    suspend fun playlists(): List<Playlist> = personal { Json.playlists(Odmobile.playlists()) }
    suspend fun playlistTracks(id: String): List<Track> = personal { Json.tracks(Odmobile.playlistTracks(id)) }
    suspend fun albumTracks(id: String): List<Track> = io { Json.tracks(Odmobile.albumTracks(id)) }
    // One review handle per engine. Keep a dismissed view's late open from
    // overtaking the next view's first page. Playback uses a separate session.
    private val reviewCalls = kotlinx.coroutines.sync.Mutex()
    internal suspend fun recommendations(listener: String, request: JSONObject, active: () -> Boolean): JSONObject? =
        reviewCalls.withLock {
            io {
                if (listener.isBlank() || listener != libraryListener() || !active()) return@io null
                runCatching { JSONObject(Odmobile.recommendationsJSON(listener, request.toString())) }.getOrNull()
            }
        }

    // Requests belong to the listener who opened the view, even on a worker.
    internal suspend fun flowSession(listener: String, request: JSONObject): JSONObject? = io {
        if (listener.isBlank() || listener != libraryListener()) return@io null
        val reply = runCatching { JSONObject(Odmobile.flowSessionJSON(listener, request.toString())) }.getOrNull()
        reply?.takeIf { listener == libraryListener() }
    }

    suspend fun artistTop(id: String): List<Track> = io { Json.tracks(Odmobile.artistTop(id)) }

    // Full artist profile (top tracks + albums + related artists) in one call.
    // Null when the engine returned an error payload so the screen can offer a retry.
    suspend fun artistProfile(id: String): ArtistPage? =
        io { Json.artistPage(runCatching { Odmobile.artistProfile(id) }.getOrNull()) }

    // Null when they could not be loaded; an empty list for the releases.
    suspend fun albumDetails(id: String): AlbumDetails? =
        io { Json.albumDetails(runCatching { Odmobile.albumDetails(id) }.getOrNull()) }
    suspend fun trackDetails(id: String): TrackDetails? =
        io { Json.trackDetails(runCatching { Odmobile.trackDetails(id) }.getOrNull()) }
    /** The song a link names by its id alone; without a title when Deezer does not say. */
    suspend fun trackOf(id: String): Track =
        io { Json.track(id, runCatching { Odmobile.trackDetails(id) }.getOrNull()) }
    suspend fun discography(artistId: String): List<Release> =
        io { Json.releases(runCatching { Odmobile.discography(artistId) }.getOrNull()) }

    data class ResolvedLink(val kind: String, val id: String)

    // A Deezer share URL or deezer: URI, not a search such as "1999".
    fun looksLikeLink(raw: String): Boolean =
        runCatching { Odmobile.looksLikeLink(raw) }.getOrDefault(false)

    // Follows a short link only while every hop stays on a Deezer host.
    // Null when the engine returned an error code, so the screen can keep
    // the list it already has and show one sentence.
    suspend fun resolveLink(raw: String): ResolvedLink? = io {
        val s = runCatching { Odmobile.resolveLink(raw) }.getOrNull() ?: return@io null
        if (Json.hasError(s)) return@io null
        val o = JSONObject(s)
        val kind = o.optString("kind")
        val id = o.optString("id")
        if (kind.isBlank() || id.isBlank()) null else ResolvedLink(kind, id)
    }

    fun shareURL(kind: String, id: String): String =
        runCatching { Odmobile.shareURL(kind, id) }.getOrDefault("")

    suspend fun search(q: String): SearchResults = io { Json.search(Odmobile.search(q)) }
    /** Null on error. The names of genres and radios come in [lang]. */
    suspend fun explore(lang: String): ExploreData? =
        io { Json.explore(runCatching { Odmobile.explore(lang) }.getOrNull()) }
    suspend fun stationTracks(id: String): List<Track> =
        io { Json.tracks(runCatching { Odmobile.stationTracks(id) }.getOrNull()) }
    /** What Deezer picks for the listener, or null when it did not answer. */
    suspend fun homeSections(lang: String): List<HomeSection>? =
        personal { Json.homeSections(runCatching { Odmobile.homeSections(lang) }.getOrNull()) }
    // A dismissed screen may already have handed a local edit to Go. The next
    // library read must wait for that write. Slow public feeds never hold this lock.
    private val podcastEdits = kotlinx.coroutines.sync.Mutex()
    internal suspend fun podcastShelf(owner: String, request: JSONObject, active: () -> Boolean): PodcastShelf? {
        suspend fun call() = io {
            if (owner.isBlank() || libraryListener() != owner || !active()) return@io null
            val raw = runCatching { Odmobile.podcastLibraryJSON(owner, request.toString()) }.getOrNull()
            if (active() && libraryListener() == owner) PodcastShelf.decode(raw, owner) else null
        }
        if (request.optString("action") != "feed") return podcastEdits.withLock { call() }
        // Wait for any admitted edit before the feed snapshots its subscriptions.
        // Release immediately so a slow remote show cannot block the next edit.
        podcastEdits.withLock { }
        return call()
    }

    suspend fun searchPodcasts(q: String): List<Podcast> = io { Json.podcasts(Odmobile.searchPodcasts(q)) }
    suspend fun podcastEpisodes(id: String): List<Episode> = io { Json.episodes(Odmobile.podcastEpisodes(id)) }
    suspend fun lyrics(id: String): Lyrics = io { Json.lyrics(Odmobile.lyrics(id)) }

    // Failure-aware variants: null when the engine returned an {"error":...}
    // payload (or nothing), so "couldn't load" is distinguishable from "empty"
    // and retry UIs can actually trigger.
    suspend fun homeOrNull(): HomeData? =
        personal { raw(runCatching { Odmobile.home() }.getOrNull())?.let(Json::home) }
    suspend fun searchOrNull(q: String): SearchResults? =
        io { raw(runCatching { Odmobile.search(q) }.getOrNull())?.let(Json::search) }
    /** Further results of one [type] ("track", "album"...), from an index in [SearchResults.next]. */
    suspend fun searchMore(q: String, type: String, index: Int): SearchResults? =
        io { raw(runCatching { Odmobile.searchMore(q, type, index.toLong()) }.getOrNull())?.let(Json::search) }

    // What waits for a thread can run after a switch. The calls with a [listener], a key
    // from [libraryListener] taken when they asked, then do nothing for the next one.

    /** The searches this listener kept, the last one first. */
    suspend fun recentSearches(listener: String): List<String> =
        io { Json.recentSearches(runCatching { Odmobile.recentSearchesFor(listener) }.getOrNull()) }
    suspend fun addRecentSearch(listener: String, q: String): Boolean = io { Odmobile.addRecentSearchFor(listener, q) }
    suspend fun clearRecentSearches(listener: String): Boolean = io { Odmobile.clearRecentSearchesFor(listener) }
    suspend fun chartsOrNull(): SearchResults? =
        io { raw(runCatching { Odmobile.charts() }.getOrNull())?.let(Json::search) }
    suspend fun genreChartsOrNull(id: String): SearchResults? =
        io { raw(runCatching { Odmobile.genreCharts(id) }.getOrNull())?.let(Json::search) }
    suspend fun favoritesOrNull(): List<Track>? =
        personal { raw(runCatching { Odmobile.favorites() }.getOrNull())?.let(Json::tracks) }
    suspend fun playlistsOrNull(): List<Playlist>? =
        personal { raw(runCatching { Odmobile.playlists() }.getOrNull())?.let(Json::playlists) }
    suspend fun playlistTracksOrNull(id: String): List<Track>? =
        personal { raw(runCatching { Odmobile.playlistTracks(id) }.getOrNull())?.let(Json::tracks) }
    suspend fun albumTracksOrNull(id: String): List<Track>? =
        io { raw(runCatching { Odmobile.albumTracks(id) }.getOrNull())?.let(Json::tracks) }
    suspend fun artistTopOrNull(id: String): List<Track>? =
        io { raw(runCatching { Odmobile.artistTop(id) }.getOrNull())?.let(Json::tracks) }
    suspend fun searchPodcastsOrNull(q: String): List<Podcast>? =
        io { raw(runCatching { Odmobile.searchPodcasts(q) }.getOrNull())?.let(Json::podcasts) }
    suspend fun podcastEpisodesOrNull(id: String): List<Episode>? =
        io { raw(runCatching { Odmobile.podcastEpisodes(id) }.getOrNull())?.let(Json::episodes) }

    private fun raw(s: String?): String? = if (Json.hasError(s)) null else s

    // ---- radio mixes ----
    // "Song radio" / "artist radio": both return {tracks:[...]} in the same wire
    // shape as Flow. These radios play as ordinary queues.

    suspend fun trackMix(id: String): List<Track> = io { Json.tracks(Odmobile.trackMixJSON(id)) }
    suspend fun artistMix(id: String): List<Track> = io { Json.tracks(Odmobile.artistMixJSON(id)) }

    // ---- listening history (machine-local) ----
    // HistoryRecentJSON returns a bare JSON array (newest first); HistoryStatsJSON
    // returns {topTracks,topArtists,totalSeconds}. gomobile maps Go int -> Java
    // long, hence the toLong() on the argument.

    suspend fun historyRecent(n: Int): List<HistoryEntry> =
        personal { Json.historyRecent(runCatching { Odmobile.historyRecentJSON(n.toLong()) }.getOrNull()) }
    suspend fun historyStats(sinceDays: Int): HistoryStats =
        personal { Json.historyStats(runCatching { Odmobile.historyStatsJSON(sinceDays.toLong()) }.getOrNull()) }

    /** The plays of the last [sinceDays] (<= 0 = all) as the text of a "csv" or "json" file, "" when it failed. */
    suspend fun historyExport(listener: String, format: String, sinceDays: Int): String =
        io { runCatching { Odmobile.historyExportFor(listener, format, sinceDays.toLong()) }.getOrDefault("") }

    // ---- playback ----

    enum class PlayResult { STARTED, FAILED, UNAVAILABLE }

    // Starts a track. UNAVAILABLE means Deezer can't serve it at all (pulled
    // from the catalogue, no playable replacement, no preview), so the queue
    // should skip it; FAILED covers network, login and audio problems.
    suspend fun play(trackId: String, durationMs: Long): PlayResult =
        io {
            when (runCatching { Odmobile.playTrack(trackId, durationMs) }.getOrDefault(Odmobile.PlayFailed)) {
                Odmobile.PlayStarted -> PlayResult.STARTED
                Odmobile.PlayUnavailable -> PlayResult.UNAVAILABLE
                else -> PlayResult.FAILED
            }
        }

    suspend fun playEpisode(id: String, durationMs: Long = 0L): Boolean =
        io { runCatching { Odmobile.playEpisodeMS(id, durationMs) }.getOrDefault(false) }

    // ---- gapless preload ----
    // Resolves and buffers the NEXT queue track so the engine swaps into it
    // seamlessly at the track boundary instead of the UI doing a full network
    // re-resolve (mirrors the desktop GUIs' DZPreload). The bound Go func
    // returns an error, which gomobile surfaces as a thrown exception — mapped
    // to false here so callers can fall back to the plain-resolve advance.
    suspend fun preload(id: String): Boolean =
        io { runCatching { Odmobile.preload(id); true }.getOrDefault(false) }

    // Discards a previously armed preload. Call whenever the upcoming track
    // stops being deterministic (shuffle/repeat toggles, queue edits, stop).
    suspend fun clearPreload() = io { runCatching { Odmobile.clearPreload() }.let {} }

    // ---- engine queue sync (app queue -> engine) ----
    // Mirror the app-owned queue into the engine so remote controllers see the
    // real queue on /status and /next|/prev walk it, and so the engine can own
    // gapless-promote over the synced queue. [json] is a JSON array in the shared
    // list wire shape ({id,name,durationMs,artistLine,artistId,artists,albumName,
    // artworkUrl,explicit}; see PlayerController.queueJson). setQueueJson resets
    // the engine cursor to 0, so always follow it with [setQueueIndex].
    suspend fun setQueueJson(json: String): Boolean =
        io { runCatching { Odmobile.setQueueJSON(json); true }.getOrDefault(false) }
    suspend fun setQueueIndex(i: Int) = io { runCatching { Odmobile.setQueueIndex(i.toLong()) }.let {} }

    // ---- engine queue adoption (engine -> app) ----
    // QueueVersion bumps on every engine-queue CONTENT change (a remote
    // controller editing this device's queue, /play/album, …); cursor moves
    // don't bump it. The poll watches this cheaply (a single long read) and
    // pulls the full [queueSnapshot] only when it moves, so the app can adopt
    // remote queue edits (fixes wrong now-playing + remote-loaded albums
    // stopping after one track). Both are synchronous engine reads (no network).
    fun queueVersion(): Long = runCatching { Odmobile.queueVersion() }.getOrDefault(0L)
    // Cursor moves do not bump queueVersion. Poll this on its own.
    fun queueIndex(): Int = runCatching { Odmobile.queueIndex().toInt() }.getOrDefault(-1)
    fun queueSnapshot(): QueueSnapshot? =
        Json.queueSnapshot(runCatching { Odmobile.queueJSON() }.getOrNull())

    // ---- engine queue edits (app -> engine; P4 native queue editor) ----
    // Mutate the engine-owned queue directly so remote controllers stay
    // consistent; each bumps QueueVersion, which the PlayerController poll adopts
    // to re-sync the app queue + UI. gomobile maps Go int -> Java long, hence the
    // toLong() on the index arguments.

    // Removes the track at [index] (the engine refuses to drop the playing row).
    suspend fun queueRemove(index: Int) = io { runCatching { Odmobile.queueRemove(index.toLong()) }.let {} }
    // Reorders the queue (from -> to); the cursor/history follow. Out-of-range /
    // from==to are engine-side no-ops.
    suspend fun queueMove(from: Int, to: Int) =
        io { runCatching { Odmobile.queueMove(from.toLong(), to.toLong()) }.let {} }
    // Inserts the wire-shaped [trackJson] (single object or 1-element array)
    // immediately after the current row.
    suspend fun queueInsertNext(trackJson: String) =
        io { runCatching { Odmobile.queueInsertNext(trackJson) }.let {} }

    // ---- offline download (premium-only; requires the stream cache enabled) ----
    // Populates the on-disk media cache with the raw ciphertext for [id] so it
    // can later play with zero network. Returns the engine's raw JSON:
    // {"status":"cached|already_cached|cache_only","key":"...","trackID":"..."}
    // or {"error":"..."} (e.g. "media cache disabled" when the stream cache is
    // off). Blocking / network-bound — pinned to Dispatchers.IO.
    internal suspend fun downloadForOffline(id: String, permit: DownloadPermit): String =
        io {
            if (!DownloadNetwork.current(permit)) return@io """{"error":"blocked","code":"network_policy"}"""
            runCatching { Odmobile.downloadApproved("pin", id, "", permit.owner, permit.revision) }.getOrDefault("""{"error":"failed"}""")
        }

    // File exports use the queue. The pin API above is only for the media cache.
    internal suspend fun exportFiles(owner: String, request: JSONObject, ticket: DownloadPermit? = null): JSONObject? = io {
        if (owner.isEmpty() || owner != libraryListener()) return@io JSONObject().put("status", "listener")
        if (request.optString("action") in setOf("enqueue", "retry")) {
            if (ticket == null || ticket.owner != owner || ticket.pin || !DownloadNetwork.current(ticket)) {
                return@io JSONObject().put("status", "network_policy")
            }
            request.put("revision", ticket.revision)
        }
        val reply = runCatching { JSONObject(Odmobile.fileExportsJSON(owner, request.toString())) }.getOrNull()
        if (owner == libraryListener()) reply else JSONObject().put("status", "listener")
    }

    // Whether the currently-playing stream is a 30s preview rather than the full track.
    fun isPreview(): Boolean = runCatching { Odmobile.isPreview() }.getOrDefault(false)

    // ---- ads (Deezer Free only) ----
    // Whether ad reporting is suppressed. Disabling ads also stops reporting plays,
    // which breaks Deezer's terms — see the disclaimer in SettingsScreen.
    suspend fun adsDisabled(): Boolean = io { runCatching { Odmobile.adsDisabled() }.getOrDefault(false) }
    suspend fun setAdsDisabled(off: Boolean): Boolean =
        io { runCatching { Odmobile.setAdsDisabled(off) }.getOrDefault(false) }

    fun pause() = runCatching { Odmobile.pause() }.let {}
    fun resume() = runCatching { Odmobile.resume() }.let {}
    fun togglePause() = runCatching { Odmobile.togglePause() }.let {}
    fun stop() = runCatching { Odmobile.stop() }.let {}
    fun seek(ms: Long) = runCatching { Odmobile.seek(ms) }.let {}
    fun setVolume(v: Double) = runCatching { Odmobile.setVolume(v) }.let {}

    // Suspends/resumes the local OS audio device without touching playback
    // state — used for audio-focus handling (e.g. release audio during calls).
    fun setOutputSuspended(on: Boolean) = runCatching { Odmobile.setOutputSuspended(on) }.let {}

    fun volume(): Double = runCatching { Odmobile.volume() }.getOrDefault(1.0)
    fun state(): Int = runCatching { Odmobile.state().toInt() }.getOrDefault(STOPPED)
    fun positionMs(): Long = runCatching { Odmobile.positionMS() }.getOrDefault(0L)
    fun durationMs(): Long = runCatching { Odmobile.durationMS() }.getOrDefault(0L)
    fun format(): String = runCatching { Odmobile.format() }.getOrDefault("")
    fun finishedCount(): Int = runCatching { Odmobile.finishedCount().toInt() }.getOrDefault(0)

    // finishedCount as it stood when the last play/playEpisode handed its track
    // to the player: the baseline to take once that call reports a start.
    fun playFinishedBase(): Int = runCatching { Odmobile.playFinishedBase().toInt() }.getOrDefault(finishedCount())
    fun nowPlaying(): Track? = Json.nowPlaying(runCatching { Odmobile.nowPlaying() }.getOrNull())

    // ---- settings ----

    fun setDownloadNetwork(allowed: Boolean, metered: Boolean, routeChanged: Boolean): Long =
        Odmobile.updateDownloadNetwork(allowed, metered, routeChanged)

    fun setQuality(level: Int) = runCatching { Odmobile.setQuality(level.toLong()) }.let {}
    fun quality(): Int = runCatching { Odmobile.quality().toInt() }.getOrDefault(0)
    fun lastFMName(owner: String): String =
        runCatching { Odmobile.lastFMName(owner) }.getOrNull().orEmpty()

    suspend fun disconnectLastFM(id: String, name: String): Boolean = io {
        runCatching { Odmobile.disconnectLastFM(id, name) }.getOrDefault(false)
    }

    fun newLastFMApproval(owner: String): String =
        runCatching { Odmobile.newLastFMApproval(owner) }.getOrNull().orEmpty()

    fun newLastFMDisconnect(owner: String): String =
        runCatching { Odmobile.newLastFMDisconnect(owner) }.getOrNull().orEmpty()

    suspend fun lastFMURL(id: String, key: String, secret: String): String = io {
        runCatching { Odmobile.lastFMURL(id, key, secret) }.getOrNull().orEmpty()
    }

    suspend fun finishLastFM(id: String): Int = io {
        runCatching { Odmobile.finishLastFM(id).toInt() }.getOrDefault(-2)
    }

    fun cancelLastFM(id: String) {
        runCatching { Odmobile.cancelLastFM(id) }
    }

    fun listening(index: Int): Int = runCatching { Odmobile.listeningSetting(index.toLong()).toInt() }.getOrDefault(-1)
    fun setListening(index: Int, on: Boolean): Boolean = runCatching {
        Odmobile.setListeningSetting(index.toLong(), on)
    }.getOrDefault(false)
    fun connectListenBrainz(token: String): Boolean =
        runCatching { Odmobile.connectListenBrainz(token) }.getOrDefault(false)
    fun setReplayGain(on: Boolean) = runCatching { Odmobile.setReplayGain(on) }.let {}
    fun replayGain(): Boolean = runCatching { Odmobile.replayGain() }.getOrDefault(false)
    fun setGapless(on: Boolean) = runCatching { Odmobile.setGapless(on) }.let {}
    fun gapless(): Boolean = runCatching { Odmobile.gapless() }.getOrDefault(true)
    fun autoplay(): Boolean = runCatching { Odmobile.autoplay() }.getOrDefault(false)
    fun setAutoplay(on: Boolean) = runCatching { Odmobile.setAutoplay(on) }.let {}
    fun autoplayOffered(): Boolean = runCatching { Odmobile.autoplayOffered() }.getOrDefault(false)
    fun markAutoplayOffered() = runCatching { Odmobile.markAutoplayOffered() }.let {}
    fun setCrossfadeMs(ms: Int) = runCatching { Odmobile.setCrossfadeMS(ms.toLong()) }.let {}
    fun crossfadeMs(): Int = runCatching { Odmobile.crossfadeMS().toInt() }.getOrDefault(0)

    /** How fast podcast episodes are played, 0.5 to 2. Songs always play at 1. */
    fun setEpisodeSpeed(speed: Double) = runCatching { Odmobile.setEpisodeSpeed(speed) }.let {}
    fun episodeSpeed(): Double = runCatching { Odmobile.episodeSpeed() }.getOrDefault(1.0)

    // Raw-stream on-disk cache budget in MB (0 = off, the default). media.json is
    // the source of truth. setMediaCacheMB saves it and applies it immediately.
    fun mediaCacheMB(): Int = runCatching { Odmobile.mediaCacheMB().toInt() }.getOrDefault(0)
    fun setMediaCacheMB(mb: Int): Boolean =
        runCatching { Odmobile.setMediaCacheMB(mb.toLong()) }.getOrDefault(false)

    // Moves when a track becomes playable offline, is evicted or removed, or the
    // cache is switched on or off. Cheap enough to read on the playback poll.
    fun cacheVersion(): Long = runCatching { Odmobile.cacheVersion() }.getOrDefault(0L)

    // ---- equalizer + mono downmix ----
    // The engine owns all EQ state and persistence (manual band edits flip the
    // preset to "custom" engine-side); these only read state / forward changes.

    fun eqState(): EqState? = Json.eqState(runCatching { Odmobile.eqjson() }.getOrNull())
    fun setEqEnabled(on: Boolean) = setEq("""{"enabled":$on}""")
    fun setEqMono(on: Boolean) = setEq("""{"mono":$on}""")
    fun setEqPreset(name: String) = setEq("""{"preset":${JSONObject.quote(name)}}""")
    fun setEqBand(index: Int, gainDb: Double) = setEq("""{"band":{"index":$index,"gainDb":$gainDb}}""")
    fun setEqPreamp(db: Double) = setEq("""{"preampDb":$db}""")

    private fun setEq(js: String) = runCatching { Odmobile.setEQJSON(js) }.let {}

    // ---- sleep timer ----
    // Pause after [minutes] (auto fade-out), or when the current track ends when
    // [endOfTrack] is true. minutes <= 0 with endOfTrack == false cancels the timer.
    fun setSleepTimer(minutes: Int, endOfTrack: Boolean) =
        runCatching { Odmobile.setSleepTimer(minutes.toLong(), if (endOfTrack) 1L else 0L) }.let {}
    fun cancelSleepTimer() = runCatching { Odmobile.cancelSleepTimer() }.let {}
    fun sleepActive(): Boolean = runCatching { Odmobile.sleepActive() != 0L }.getOrDefault(false)
    fun sleepEndOfTrack(): Boolean = runCatching { Odmobile.sleepEndOfTrack() != 0L }.getOrDefault(false)
    fun sleepRemainingMs(): Long = runCatching { Odmobile.sleepRemainingMS() }.getOrDefault(0L)

    // ---- session restore (on demand; never reads legacy resume.json) ----

    suspend fun saveSession(): Boolean =
        io { runCatching { Odmobile.saveSession() }.getOrDefault(false) }

    suspend fun savedSession(): SavedSession? =
        personal { Json.savedSession(runCatching { Odmobile.sessionJSON() }.getOrNull()) }

    suspend fun resumeSession(listener: String): Boolean =
        io { runCatching { Odmobile.resumeSessionFor(listener) }.getOrDefault(false) }

    suspend fun clearSession(listener: String): Boolean =
        io { runCatching { Odmobile.clearSessionFor(listener) }.getOrDefault(false) }

    // ---- Deezer Family ----

    suspend fun profiles(): List<Listener> =
        personal { Json.profiles(runCatching { Odmobile.profiles() }.getOrNull()) }

    // 0 failed, 1 switched, 2 switched but not remembered for the next launch.
    suspend fun switchProfile(userId: String): Int =
        io { runCatching { Odmobile.switchProfile(userId).toInt() }.getOrDefault(0) }

    /** Keeps the profile in use for the next launch, once more after a switch could not. */
    suspend fun saveProfile(listener: String): Boolean =
        io { runCatching { Odmobile.saveProfileFor(listener) }.getOrDefault(false) }

    // ---- offline cache inspection ----

    // A profile may change while reading the disk index. Reject the old
    // response even after a switch back to the same owner.
    suspend fun cacheInfo(expected: String? = null): CacheInfo = personal {
        val version = cacheVersion()
        val key = savedListener()
        if (expected != null && expected != key) return@personal CacheInfo.EMPTY
        fun snapshot() = Json.cacheInfo(runCatching { Odmobile.cacheJSON() }.getOrNull())
        val rows = snapshot()
        // A stream commit can change the version too. Refresh once to avoid
        // mistaking a running transfer for a disabled cache.
        val current = if (version == cacheVersion()) rows else snapshot()
        if (key == savedListener()) current else CacheInfo.EMPTY
    }

    suspend fun removeCachedTrack(id: String): Boolean =
        io { runCatching { Odmobile.removeCachedTrack(id) }.getOrDefault(false) }

    suspend fun clearMediaCache(): Boolean =
        io { runCatching { Odmobile.clearMediaCache() }.getOrDefault(false) }

    fun connectNeedsPairing(): Boolean =
        runCatching { Odmobile.connectNeedsPairing() }.getOrDefault(false)
    suspend fun playlistForm(listener: String, request: JSONObject): JSONObject? =
        submitPlaylistForm(listener, request) { true }

    // Recheck the page after the dispatcher hop and the native owner lookup.
    internal suspend fun submitPlaylistForm(listener: String, request: JSONObject, approve: () -> Boolean): JSONObject? = io {
        if (listener.isBlank() || listener != libraryListener()) return@io JSONObject().put("status", "listener")
        if (!approve()) return@io null
        val response = runCatching { JSONObject(Odmobile.playlistFormJSON(listener, request.toString())) }.getOrNull()
        if (listener == libraryListener()) response else JSONObject().put("status", "listener")
    }

    suspend fun deletePlaylist(listener: String, id: String): Boolean =
        io { runCatching { Odmobile.editLibraryPlaylist(listener, "delete", id, "") }.getOrDefault(false) }

    // ---- OpenDeezer Connect ----

    suspend fun discoverDevices(timeoutMs: Long = 700L): List<ConnectDevice> =
        coroutineScope {
            suspendCancellableCoroutine<List<ConnectDevice>> { pending ->
                val scan = Odmobile.newDeviceScan()
                pending.invokeOnCancellation { Odmobile.cancelDeviceScan(scan) }
                launch(Dispatchers.IO) {
                    try {
                        pending.resume(Json.devices(Odmobile.runDeviceScan(scan, timeoutMs)))
                    } catch (e: Exception) {
                        pending.resumeWithException(e)
                    } finally {
                        Odmobile.cancelDeviceScan(scan)
                    }
                }
            }
        }
    suspend fun connectDevice(addr: String): Boolean =
        io { runCatching { Odmobile.connectDevice(addr) }.getOrDefault(false) }
    // Trades the 6-digit code shown on the device at [addr] for a session that
    // later [connectDevice] calls use. The engine only says yes or no.
    suspend fun pairDevice(addr: String, code: String): Boolean =
        io { runCatching { Odmobile.pairDevice(addr, code) }.getOrDefault(false) }
    // Suspend: sends a final Stop to the remote over HTTP, so keep it off main.
    suspend fun disconnectDevice() = io { runCatching { Odmobile.disconnectDevice() }.let {} }
    fun connectedDevice(): String = runCatching { Odmobile.connectedDevice() }.getOrDefault("")

    // A player reached over Tailscale keeps its own queue: it takes no songs from here,
    // and Next and Previous move it there.
    fun connectedOwnMusic(): Boolean = runCatching { Odmobile.connectedOwnMusic() }.getOrDefault(false)
    fun deviceNext() = runCatching { Odmobile.deviceNext() }.let {}
    fun devicePrev() = runCatching { Odmobile.devicePrev() }.let {}

    /** Saves the address of such a player for the device picker; false when it is none. */
    suspend fun addTailnetPlayer(address: String): Boolean =
        io { runCatching { Odmobile.addTailnetPlayer(address) }.getOrDefault("").isNotEmpty() }
    suspend fun removeTailnetPlayer(origin: String): Boolean =
        io { runCatching { Odmobile.removeTailnetPlayer(origin) }.getOrDefault(false) }

    // ---- repeat / shuffle (forwarded to remote when a Connect device is active) ----

    // mode: 0=off, 1=all, 2=one
    fun setRepeat(mode: Int) = runCatching { Odmobile.setRepeat(mode.toLong()) }.let {}
    // on: 0=off, 1=on
    fun setShuffle(on: Int) = runCatching { Odmobile.setShuffle(on.toLong()) }.let {}

    // Engine-owned repeat/shuffle truth. While routed to a Connect device these
    // return the remote host's mode (its routed snapshot), so the poll reflects
    // the host's real mode when casting and picks up external/remote changes.
    // mode: 0=off, 1=all, 2=one.
    fun repeatMode(): Int = when (runCatching { Odmobile.getRepeat() }.getOrDefault("off")) {
        "all" -> 1
        "one" -> 2
        else -> 0
    }
    fun shuffleOn(): Boolean = runCatching { Odmobile.getShuffle() }.getOrDefault(false)

    // ---- phone web remote ----

    fun setWebRemoteEnabled(on: Boolean) =
        runCatching { Odmobile.webRemoteSetEnabled(if (on) 1L else 0L) }.let {}

    fun webRemoteInfo(): WebRemoteInfo? =
        Json.webRemoteInfo(runCatching { Odmobile.webRemoteInfo() }.getOrNull())

    suspend fun webRemoteQRPng(): ByteArray =
        io { runCatching { Odmobile.webRemoteQRPNG() ?: ByteArray(0) }.getOrDefault(ByteArray(0)) }

    // ---- OpenDeezer Connect host ----
    // Advertise this device so other same-account OpenDeezer apps can discover
    // and control it. Mirrors the desktop "make this device reachable" toggle.

    fun setConnectHostEnabled(on: Boolean) =
        runCatching { Odmobile.connectHostSetEnabled(if (on) 1L else 0L) }.let {}

    fun connectHostInfo(): ConnectHostInfo? =
        Json.connectHostInfo(runCatching { Odmobile.connectHostInfo() }.getOrNull())

    // Whether other devices must pair with the phone remote's code before they
    // can control this one. Off by default; a change is saved and applies live.
    // [setRequirePairing] returns false when it could not be saved.
    suspend fun requirePairing(): Boolean =
        io { runCatching { Odmobile.requirePairing() }.getOrDefault(false) }
    suspend fun setRequirePairing(on: Boolean): Boolean =
        io { runCatching { Odmobile.setRequirePairing(on) }.getOrDefault(false) }

    // Liked songs and a library backup. The screen passes a real path. A
    // content URI is not one. format is csv, m3u, or json. An empty liked-songs
    // name is stored as Liked Songs by the engine.
    suspend fun exportLikes(listener: String, path: String, format: String): ImpexFile = io {
        ImpexJson.file(runCatching { Odmobile.exportLikesFor(listener, path, format, "") }.getOrElse { """{"error":"failed"}""" })
    }

    suspend fun exportBackup(listener: String, path: String): ImpexFile = io {
        ImpexJson.file(runCatching { Odmobile.exportBackupFor(listener, path) }.getOrElse { """{"error":"failed"}""" })
    }

    // Preview only. Commit is a separate call and is the write.
    suspend fun importPreview(path: String): ImpexStart = io {
        ImpexJson.start(runCatching { Odmobile.importPreview(path) }.getOrElse { """{"error":"failed"}""" })
    }

    suspend fun importStatus(): ImpexReply = io {
        ImpexJson.reply(runCatching { Odmobile.importStatus() }.getOrElse { """{"error":"failed"}""" })
    }

    suspend fun importCommit(title: String, gen: Long): ImpexReply = io {
        ImpexJson.reply(runCatching { Odmobile.importCommit(title, gen) }.getOrElse { """{"error":"failed"}""" })
    }

    // Reads a library file. It does not search.
    suspend fun restorePreview(path: String): ImpexStart = io {
        ImpexJson.start(runCatching { Odmobile.restorePreview(path) }.getOrElse { """{"error":"failed"}""" })
    }

    suspend fun restoreStatus(): ImpexReply = io {
        ImpexJson.reply(runCatching { Odmobile.restoreStatus() }.getOrElse { """{"error":"failed"}""" })
    }

    suspend fun restoreCommit(gen: Long): ImpexReply = io {
        ImpexJson.reply(runCatching { Odmobile.restoreCommit(gen) }.getOrElse { """{"error":"failed"}""" })
    }

    private suspend inline fun <T> io(crossinline block: () -> T): T =
        withContext(Dispatchers.IO) { block() }
}
