import Foundation
import Odmobile

/// Errors surfaced by the engine layer to the UI.
enum EngineError: LocalizedError {
    case server(String)
    case decode(String)

    var errorDescription: String? {
        switch self {
        case .server(let message): return message
        case .decode(let message): return String(localized: "Couldn't read the server's response (\(message)).")
        }
    }
}

/// Thin async/await façade over the `Odmobile*` C functions gomobile generates
/// from `mobile/odmobile.go`. Every call that can block (network I/O in the Go
/// runtime) is dispatched onto a background serial queue so SwiftUI's main
/// thread never stalls; state getters that are simple field reads are called
/// directly.
enum Engine {
    private static let ioQueue = DispatchQueue(label: "fr.cyclooo.OpenDeezer.engine.io", qos: .userInitiated)
    /// Bulk artwork downloads run here, concurrently, so a screenful of slow
    /// cover fetches (15s HTTP timeout each) can't head-of-line-block
    /// play/pause/seek on the serial transport queue.
    private static let fetchQueue = DispatchQueue(label: "fr.cyclooo.OpenDeezer.engine.fetch", qos: .utility, attributes: .concurrent)
    /// Off `ioQueue`, so that a download holds up neither pause and seek nor signing out.
    private static let downloadRunner = DownloadRunner(maxConcurrent: 2)
    private static let decoder = JSONDecoder()

    private static func run<T: Sendable>(_ body: @escaping @Sendable () -> T) async -> T {
        await withCheckedContinuation { continuation in
            ioQueue.async { continuation.resume(returning: body()) }
        }
    }

    private static func runFetch<T: Sendable>(_ body: @escaping @Sendable () -> T) async -> T {
        await withCheckedContinuation { continuation in
            fetchQueue.async { continuation.resume(returning: body()) }
        }
    }

    /// For an answer that depends on who is logged in. A switch reaches the engine before it reaches
    /// the pages: what already is the next listener's waits until they are on screen, and the pages
    /// that asked for it are gone by then.
    private static func personal<T: Sendable>(on queue: DispatchQueue = ioQueue, _ body: @escaping @Sendable () -> T) async -> T {
        let (answer, listener) = await withCheckedContinuation { continuation in
            queue.async { continuation.resume(returning: (body(), OdmobileLibraryListener())) }
        }
        await SessionStore.shared.arrival(of: listener)
        return answer
    }

    /// Runs `body`, which takes the session away from the listener. No download starts meanwhile,
    /// and none is left when it returns: the engine ends those under way.
    private static func endingDownloads<T: Sendable>(_ body: @escaping @Sendable () -> T) async -> T {
        downloadRunner.beginSessionTransition()
        let result = await run(body)
        await downloadRunner.drain()
        downloadRunner.endSessionTransition()
        return result
    }

    /// Runs a few blocking downloads at a time, in the order they were asked for.
    private final class DownloadRunner: @unchecked Sendable {
        private let maxConcurrent: Int
        private let queue = DispatchQueue(label: "fr.cyclooo.OpenDeezer.engine.download", qos: .utility, attributes: .concurrent)
        private let lock = NSLock()
        private var running = 0
        private var transitions = 0
        private var pending: [(run: @Sendable () -> Void, drop: @Sendable () -> Void)] = []
        private var drainWaiters: [CheckedContinuation<Void, Never>] = []

        init(maxConcurrent: Int) { self.maxConcurrent = maxConcurrent }

        /// `cancelledValue` when the listener changes before its turn.
        func run<T: Sendable>(cancelledValue: T, _ body: @escaping @Sendable () -> T) async -> T {
            await withCheckedContinuation { continuation in
                lock.withLock {
                    pending.append((run: { continuation.resume(returning: body()) },
                                    drop: { continuation.resume(returning: cancelledValue) }))
                }
                startWaiting()
            }
        }

        /// Drops what waits and starts nothing until `endSessionTransition()`.
        func beginSessionTransition() {
            let dropped = lock.withLock {
                transitions += 1
                defer { pending = [] }
                return pending
            }
            for item in dropped { item.drop() }
        }

        func endSessionTransition() {
            lock.withLock { transitions -= 1 }
            startWaiting()
        }

        /// Returns once no download runs.
        func drain() async {
            await withCheckedContinuation { continuation in
                let idle = lock.withLock {
                    if running > 0 { drainWaiters.append(continuation) }
                    return running == 0
                }
                if idle { continuation.resume() }
            }
        }

        private func startWaiting() {
            lock.withLock {
                while transitions == 0, running < maxConcurrent, !pending.isEmpty {
                    running += 1
                    let next = pending.removeFirst().run
                    queue.async {
                        next()
                        self.workerFinished()
                    }
                }
            }
        }

        private func workerFinished() {
            let waiters = lock.withLock {
                running -= 1
                guard running == 0 else { return [CheckedContinuation<Void, Never>]() }
                defer { drainWaiters = [] }
                return drainWaiters
            }
            for waiter in waiters { waiter.resume() }
            startWaiting()
        }
    }

    private static func decode<T: Decodable>(_ json: String, as type: T.Type) throws -> T {
        let data = Data(json.utf8)
        if let err = try? decoder.decode(ErrorResponse.self, from: data), !err.error.isEmpty {
            throw EngineError.server(err.error)
        }
        do {
            return try decoder.decode(T.self, from: data)
        } catch {
            throw EngineError.decode(error.localizedDescription)
        }
    }

    // MARK: - Lifecycle / account

    static func initEngine(arl: String) async -> Bool {
        prepareStorage()
        return await run { OdmobileInit(arl) }
    }

    private static var storageReady = false

    /// Points the engine at Application Support before any other call. Without
    /// this, media.json and the stream cache land outside the sandbox and are
    /// gone on the next launch. Later calls do nothing.
    static func prepareStorage() {
        if storageReady { return }
        let fm = FileManager.default
        guard let support = fm.urls(for: .applicationSupportDirectory, in: .userDomainMask).first else { return }
        try? fm.createDirectory(at: support, withIntermediateDirectories: true)
        let base = support.appendingPathComponent("opendeezer", isDirectory: true)
        // Migrate existing provider data before starting workers. New atomic
        // replacements are protected in the engine before any bytes are written.
        let protected = ["lastfm.json", "lastfm-session.json", "lastfm-queue.json",
                         "listenbrainz.json", "listenbrainz-queue.json", "listening.json", "listening-staging"]
        for file in protected { excludeBackup(base.appendingPathComponent(file)) }
        OdmobileSetDataDir(support.path)
        excludeBackup(base.appendingPathComponent("opendeezer.log"))
        storageReady = true
    }

    private static func excludeBackup(_ file: URL) {
        guard FileManager.default.fileExists(atPath: file.path) else { return }
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        var url = file
        try? url.setResourceValues(values)
    }

    static func loggedIn() async -> Bool { await run { OdmobileLoggedIn() } }
    /// Why the most recent `initEngine` returned false: 0 ok, 1 ARL expired or
    /// invalid, 2 no internet, 3 other. A cheap atomic read engine-side, so
    /// (like `state`/`volume`) it's called directly; only meaningful right after
    /// `initEngine` returns false.
    static func loginErrorKind() -> Int { OdmobileLoginErrorKind() }
    /// True while the engine runs without a Deezer session because the launch
    /// login found no network: only the songs `cachedSongs()` lists can play,
    /// until a later `initEngine` succeeds. A cheap engine read, called directly.
    static func offlineMode() -> Bool { OdmobileOfflineMode() }
    static func setClientInfo(client: String, device: String) { OdmobileSetClientInfo(client, device) }

    static func account() async throws -> Account {
        try decode(await run { OdmobileAccount() }, as: Account.self)
    }

    /// Checks GitHub for a newer release. Network failures decode to
    /// `hasUpdate == false` engine-side, so this rarely throws in practice.
    static func checkUpdate() async -> UpdateInfo? {
        try? decode(await run { OdmobileCheckUpdate() }, as: UpdateInfo.self)
    }

    /// Tears the engine session down: ends the downloads, saves where the
    /// listener left off, stops playback, closes the control server (web-remote
    /// pairing + same-account auth) and the Connect-host advertiser, and forgets
    /// the Deezer client. A later `initEngine` starts services fresh for the new
    /// account.
    static func logout() async { await endingDownloads { OdmobileLogout() } }

    // MARK: - Browse

    static func home() async throws -> HomeResponse {
        try decode(await personal { OdmobileHome() }, as: HomeResponse.self)
    }
    /// What Deezer picks for the listener, with titles in the language the app shows.
    static func homeSections() async throws -> [HomeSection] {
        let language = Bundle.main.preferredLocalizations.first ?? "en"
        return try decode(await personal(on: fetchQueue) { OdmobileHomeSections(language) }, as: HomeSectionsResponse.self).sections
    }
    static func favorites() async throws -> [Track] {
        try decode(await personal { OdmobileFavorites() }, as: TracksResponse.self).tracks
    }
    /// Just the account's liked-track ids (a lightweight `FavoriteIDsJSON` fetch,
    /// no full track objects) so hearts stay truthful cheaply. Comes back "[]" on
    /// error or logged out, so callers guard against wiping a good cache.
    static func favoriteIDs() async -> [String] {
        let json = await personal { OdmobileFavoriteIDsJSON() }
        return (try? decoder.decode([String].self, from: Data(json.utf8))) ?? []
    }
    static func savedListener() async -> String {
        await runFetch { OdmobileOfflineListenerKey() }
    }

    static func savedCommand(_ owner: String, _ command: SavedCommand) async -> SavedReply? {
        await runFetch {
            guard !owner.isEmpty, owner == OdmobileOfflineListenerKey(),
                  let request = try? JSONEncoder().encode(command) else { return nil }
            let json = OdmobileOfflineCollectionsJSON(owner, String(decoding: request, as: UTF8.self))
            guard owner == OdmobileOfflineListenerKey() else { return nil }
            return try? JSONDecoder().decode(SavedReply.self, from: Data(json.utf8))
        }
    }

    static var libraryListener: String { OdmobileLibraryListener() }

    static func library() async throws -> LibrarySnapshot {
        try decode(await personal { OdmobileLibraryJSON() }, as: LibrarySnapshot.self)
    }

    static func setLibraryFavorite(_ listener: String, kind: String, id: String, on: Bool) async -> Bool {
        await run { OdmobileSetLibraryFavorite(listener, kind, id, on) }
    }

    static func playlistTracks(_ id: String) async throws -> [Track] {
        try decode(await personal { OdmobilePlaylistTracks(id) }, as: TracksResponse.self).tracks
    }
    static func albumTracks(_ id: String) async throws -> [Track] {
        try decode(await run { OdmobileAlbumTracks(id) }, as: TracksResponse.self).tracks
    }
    static var flowCursor: Int { OdmobileQueueIndex() }
    static var flowVersion: Int64 { OdmobileQueueVersion() }

    // The filter has a serial worker independent of playback and browsing.
    static func aiContentFilter(_ owner: String, _ action: AIContentSetting.Action) -> AIContentSetting.Reply? {
        guard !owner.isEmpty, libraryListener == owner else { return nil }
        let json = OdmobileAIContentFilterJSON(owner, action.rawValue)
        return try? JSONDecoder().decode(AIContentSetting.Reply.self, from: Data(json.utf8))
    }

    // Called on the review worker, including when retiring a page.
    static func recommendationRequest(_ owner: String, _ command: RecommendationReview.Command) -> RecommendationReview.Reply? {
        guard !owner.isEmpty, owner == libraryListener,
              let data = try? JSONEncoder().encode(command) else { return nil }
        let json = OdmobileRecommendationsJSON(owner, String(decoding: data, as: UTF8.self))
        return try? JSONDecoder().decode(RecommendationReview.Reply.self, from: Data(json.utf8))
    }

    static func flowRequest(_ listener: String, _ command: FlowRequest) async -> FlowReply? {
        guard !listener.isEmpty, let data = try? JSONEncoder().encode(command) else { return nil }
        let body = String(decoding: data, as: UTF8.self)
        let send: @Sendable () -> FlowReply? = {
            guard libraryListener == listener else { return nil }
            let json = OdmobileFlowSessionJSON(listener, body)
            return try? JSONDecoder().decode(FlowReply.self, from: Data(json.utf8))
        }
        // Installation is a local queue edit. Keep it ordered with manual edits,
        // but never put discovery, refill or feedback on the playback worker.
        if command.action == "activate" { return await run(send) }
        return await runFetch(send)
    }

    static func flowSnapshot() async -> FlowQueueSnapshot? {
        await runFetch {
            let json = OdmobileQueueJSON()
            return try? JSONDecoder().decode(FlowQueueSnapshot.self, from: Data(json.utf8))
        }
    }
    /// "Song radio" seeded from a track — `{tracks:[...]}` like Flow, seed first.
    static func trackMix(_ id: String) async throws -> [Track] {
        try decode(await runFetch { OdmobileTrackMixJSON(id) }, as: TracksResponse.self).tracks
    }
    /// "Artist radio" seeded from an artist — `{tracks:[...]}` like Flow.
    static func artistMix(_ id: String) async throws -> [Track] {
        try decode(await runFetch { OdmobileArtistMixJSON(id) }, as: TracksResponse.self).tracks
    }
    static func charts() async throws -> ChartsResponse {
        try decode(await run { OdmobileCharts() }, as: ChartsResponse.self)
    }
    /// The names of genres and radios come in the language the app shows.
    static func explore() async throws -> ExploreResponse {
        let language = Bundle.main.preferredLocalizations.first ?? "en"
        return try decode(await runFetch { OdmobileExplore(language) }, as: ExploreResponse.self)
    }
    static func genreCharts(_ id: String) async throws -> ChartsResponse {
        try decode(await runFetch { OdmobileGenreCharts(id) }, as: ChartsResponse.self)
    }
    static func stationTracks(_ id: String) async throws -> [Track] {
        try decode(await runFetch { OdmobileStationTracks(id) }, as: TracksResponse.self).tracks
    }
    static func search(_ query: String) async throws -> SearchResponse {
        try decode(await runFetch { OdmobileSearch(query) }, as: SearchResponse.self)
    }
    /// Further results of one type ("track", "album"...), from an index in `next`.
    static func searchMore(_ query: String, type: String, from index: Int) async throws -> SearchResponse {
        try decode(await runFetch { OdmobileSearchMore(query, type, index) }, as: SearchResponse.self)
    }
    // What waits for a queue can run after a switch. The calls with a `listener`, taken from
    // `SessionStore.listenerOnScreen` when they asked, then do nothing for the next one.

    /// The searches this listener kept, the last one first.
    static func recentSearches(_ listener: String) async -> [String] {
        struct Response: Decodable { let searches: [String] }
        return (try? decode(await runFetch { OdmobileRecentSearchesFor(listener) }, as: Response.self).searches) ?? []
    }
    static func addRecentSearch(_ listener: String, _ query: String) async {
        _ = await runFetch { OdmobileAddRecentSearchFor(listener, query) }
    }
    static func clearRecentSearches(_ listener: String) async {
        _ = await runFetch { OdmobileClearRecentSearchesFor(listener) }
    }

    /// True when `raw` is one Deezer link rather than a search sentence.
    static func looksLikeLink(_ raw: String) -> Bool {
        OdmobileLooksLikeLink(raw)
    }

    /// `{"kind","id"}` for a Deezer link. Nil when the engine returns
    /// `bad_host`, `not_found`, or `unsupported`. A short link is followed
    /// only while every hop stays on a Deezer host.
    static func resolveLink(_ raw: String) async -> ResolvedLink? {
        let json = await runFetch { OdmobileResolveLink(raw) }
        guard let link = try? decode(json, as: ResolvedLink.self),
              !link.kind.isEmpty, !link.id.isEmpty else { return nil }
        return link
    }

    /// The public page for `kind` and `id`, or "" when it cannot be shared.
    static func shareURL(kind: String, id: String) -> String {
        OdmobileShareURL(kind, id)
    }
    static func artistTop(_ id: String) async throws -> [Track] {
        try decode(await run { OdmobileArtistTop(id) }, as: TracksResponse.self).tracks
    }
    static func artistProfile(_ id: String) async throws -> ArtistProfilePage {
        try decode(await run { OdmobileArtistProfile(id) }, as: ArtistProfilePage.self)
    }
    // Not on the queue of play and pause: a long discography takes several requests.
    static func albumDetails(_ id: String) async throws -> AlbumDetails {
        try decode(await runFetch { OdmobileAlbumDetails(id) }, as: AlbumDetails.self)
    }
    /// The song itself, for an id that came without its name.
    static func track(_ id: String) async -> Track? {
        try? decode(await runFetch { OdmobileTrackDetails(id) }, as: Track.self)
    }
    static func trackDetails(_ id: String) async throws -> TrackDetails {
        try decode(await runFetch { OdmobileTrackDetails(id) }, as: TrackDetails.self)
    }
    static func discography(_ artistID: String) async throws -> [Release] {
        try decode(await runFetch { OdmobileDiscography(artistID) }, as: DiscographyResponse.self).releases
    }
    static func lyrics(_ id: String) async throws -> Lyrics {
        try decode(await run { OdmobileLyrics(id) }, as: Lyrics.self)
    }
    static func searchPodcasts(_ query: String) async throws -> [Podcast] {
        try decode(await runFetch { OdmobileSearchPodcasts(query) }, as: PodcastsResponse.self).podcasts
    }
    static func podcastEpisodes(_ id: String) async throws -> [Episode] {
        try decode(await runFetch { OdmobilePodcastEpisodes(id) }, as: EpisodesResponse.self).episodes
    }

    static func podcasts(_ listener: String, _ request: PodcastShelf.Request) async -> PodcastShelf? {
        await runFetch {
            guard !listener.isEmpty, libraryListener == listener,
                  let data = try? JSONEncoder().encode(request) else { return nil }
            let json = OdmobilePodcastLibraryJSON(listener, String(decoding: data, as: UTF8.self))
            guard let shelf = try? JSONDecoder().decode(PodcastShelf.self, from: Data(json.utf8)),
                  shelf.listener == listener, libraryListener == listener else { return nil }
            return shelf
        }
    }

    // MARK: - Listening history (machine-local)

    /// The newest `n` history entries (newest first; `n <= 0` = all). Reads a
    /// local log off the main thread. Empty/unavailable history decodes to [].
    static func historyRecent(_ n: Int) async -> [HistoryEntry] {
        (try? decode(await personal { OdmobileHistoryRecentJSON(n) }, as: [HistoryEntry].self)) ?? []
    }
    /// Aggregated listening stats over the last `sinceDays` (`<= 0` = all).
    /// Always returns the full shape (empty arrays + 0) when unavailable.
    static func historyStats(sinceDays: Int) async -> HistoryStats {
        (try? decode(await personal { OdmobileHistoryStatsJSON(sinceDays) }, as: HistoryStats.self))
            ?? HistoryStats(topTracks: [], topArtists: [], totalSeconds: 0)
    }
    /// The plays of the last `sinceDays` (`<= 0` = all) as the text of a "csv" or
    /// "json" file. Empty when the history can't be read.
    static func historyExport(_ listener: String, _ format: String, sinceDays: Int) async -> String {
        await run { OdmobileHistoryExportFor(listener, format, sinceDays) }
    }

    // MARK: - Playback

    static func play(id: String, durationMs: Int64) async -> Bool {
        await run { OdmobilePlay(id, durationMs) }
    }
    static func playEpisode(id: String, durationMs: Int64) async -> Bool {
        await run { OdmobilePlayEpisodeMS(id, durationMs) }
    }
    /// Resolves and buffers the next queue track so the engine swaps into it
    /// seamlessly at the track boundary (mirrors the desktop GUIs' DZPreload).
    /// False on failure — the caller then falls back to a plain re-resolve at
    /// the boundary. `OdmobilePreload` is the gomobile binding of
    /// `Preload(id string) error` (BOOL + NSError out-param).
    static func preload(id: String) async -> Bool {
        await run {
            var err: NSError?
            return OdmobilePreload(id, &err) && err == nil
        }
    }
    /// Discards a previously armed preload. Call whenever the upcoming track
    /// stops being deterministic (shuffle/repeat toggles, queue edits, stop).
    static func clearPreload() async { await run { OdmobileClearPreload() } }
    static func pause() async { await run { OdmobilePause() } }
    static func resume() async { await run { OdmobileResume() } }
    static func togglePause() async { await run { OdmobileTogglePause() } }
    static func stop() async { await run { OdmobileStop() } }
    static func seek(ms: Int64) async { await run { OdmobileSeek(ms) } }
    /// Async: when routed to a Connect device this becomes a blocking HTTP
    /// POST (15s timeout) engine-side — it must never run on the main thread.
    static func setVolume(_ v: Double) async { await run { OdmobileSetVolume(v) } }
    /// Suspends/resumes the local OS audio device (never Connect-routed);
    /// cheap and local, safe to call synchronously.
    static func setOutputSuspended(_ on: Bool) { OdmobileSetOutputSuspended(on) }
    static func volume() -> Double { OdmobileVolume() }
    static func state() -> Int { OdmobileState() }
    static func positionMS() -> Int64 { OdmobilePositionMS() }
    static func durationMS() -> Int64 { OdmobileDurationMS() }
    static func finishedCount() -> Int { OdmobileFinishedCount() }
    /// `finishedCount` as it stood when the last play handed its track to the
    /// player: the baseline to take once that call reports a start.
    static func playFinishedBase() -> Int { OdmobilePlayFinishedBase() }
    static func format() -> String { OdmobileFormat() }

    static func nowPlaying() async -> Track? {
        let json = await run { OdmobileNowPlaying() }
        guard let track = try? decode(json, as: Track.self), !track.id.isEmpty else { return nil }
        return track
    }

    // MARK: - Library writes

    static func playlistChoices() async throws -> [Playlist] {
        struct Rows: Decodable { let playlists: [Playlist] }
        return try decode(await run { OdmobilePlaylists() }, as: Rows.self).playlists
    }

    static func playlistForm(_ listener: String, _ request: PlaylistForm.Request) async -> PlaylistForm.Response? {
        await playlistForm(listener, request, approving: nil)
    }

    // Recheck the page when the serial worker actually reaches the write.
    static func playlistForm(_ listener: String, _ request: PlaylistForm.Request,
                             approving: (@MainActor @Sendable () -> Bool)?) async -> PlaylistForm.Response? {
        guard let data = try? JSONEncoder().encode(request) else { return nil }
        let json = String(decoding: data, as: UTF8.self)
        let result = await run { () -> String in
            if let approving, !DispatchQueue.main.sync(execute: approving) { return "" }
            return OdmobilePlaylistFormJSON(listener, json)
        }
        return try? decode(result, as: PlaylistForm.Response.self)
    }

    static func editPlaylist(_ listener: String, action: String, id: String, value: String = "",
                             approving: (@MainActor @Sendable () -> Bool)? = nil) async -> Bool {
        await run {
            if let approving, !DispatchQueue.main.sync(execute: approving) { return false }
            return OdmobileEditLibraryPlaylist(listener, action, id, value)
        }
    }

    /// Library file. `path` is a filesystem path the engine can open. A document
    /// URL from Files is not one. `format` is csv, m3u, or json. An empty
    /// liked-songs name is stored as Liked Songs. Preview does not write.
    /// Restore does not search.
    static func exportLikes(_ listener: String, path: String, format: String) async -> String {
        await run { OdmobileExportLikesFor(listener, path, format, "") }
    }
    static func exportBackup(_ listener: String, path: String) async -> String {
        await run { OdmobileExportBackupFor(listener, path) }
    }
    static func importPreview(path: String) async -> String {
        await run { OdmobileImportPreview(path) }
    }
    static func importStatus() async -> String {
        await run { OdmobileImportStatus() }
    }
    static func importCommit(title: String, gen: Int64) async -> String {
        await run { OdmobileImportCommit(title, gen) }
    }
    static func restorePreview(path: String) async -> String {
        await run { OdmobileRestorePreview(path) }
    }
    static func restoreStatus() async -> String {
        await run { OdmobileRestoreStatus() }
    }
    static func restoreCommit(gen: Int64) async -> String {
        await run { OdmobileRestoreCommit(gen) }
    }

    // MARK: - Settings

    static func setQuality(_ level: Int) { OdmobileSetQuality(level) }
    static func quality() -> Int { OdmobileQuality() }
    static func listening(_ key: Int) -> Int { OdmobileListeningSetting(key) }
    static func setListening(_ key: Int, _ on: Bool) -> Bool { OdmobileSetListeningSetting(key, on) }
    static func connectListenBrainz(_ token: String) -> Bool { OdmobileConnectListenBrainz(token) }

    // Reserve and revoke on the Settings actor. The provider requests use
    // the fetch queue so a browser grant cannot stall playback controls.
    static func reserveLastFM(_ owner: String, disconnect: Bool) -> String {
        guard !owner.isEmpty, libraryListener == owner else { return "" }
        return disconnect ? OdmobileNewLastFMDisconnect(owner) : OdmobileNewLastFMApproval(owner)
    }

    static func lastFMName(_ owner: String) -> String {
        guard !owner.isEmpty, libraryListener == owner else { return "" }
        return OdmobileLastFMName(owner)
    }

    static func cancelLastFM(_ id: String) { OdmobileCancelLastFM(id) }

    static func lastFMURL(_ id: String, key: String, secret: String) async -> String {
        await runFetch { OdmobileLastFMURL(id, key, secret) }
    }

    static func finishLastFM(_ id: String) async -> Int {
        await runFetch { OdmobileFinishLastFM(id) }
    }

    static func disconnectLastFM(_ id: String, name: String) async -> Bool {
        await runFetch { OdmobileDisconnectLastFM(id, name) }
    }

    static func setReplayGain(_ on: Bool) { OdmobileSetReplayGain(on) }
    static func replayGain() -> Bool { OdmobileReplayGain() }
    static func setGapless(_ on: Bool) { OdmobileSetGapless(on) }
    static func gapless() -> Bool { OdmobileGapless() }
    static func autoplay() -> Bool { OdmobileAutoplay() }
    static func setAutoplay(_ on: Bool) { OdmobileSetAutoplay(on) }
    static func autoplayOffered() -> Bool { OdmobileAutoplayOffered() }
    static func markAutoplayOffered() { OdmobileMarkAutoplayOffered() }
    static func setCrossfadeMS(_ ms: Int) { OdmobileSetCrossfadeMS(ms) }
    static func crossfadeMS() -> Int { OdmobileCrossfadeMS() }
    /// How fast podcast episodes are played, 0.5 to 2. Songs always play at 1.
    static func setEpisodeSpeed(_ speed: Double) { OdmobileSetEpisodeSpeed(speed) }
    static func episodeSpeed() -> Double { OdmobileEpisodeSpeed() }

    /// On-disk raw-stream cache budget in MB (0 = disabled). Both read and write
    /// touch `media.json`, so they run off the main thread. A change applies
    /// immediately: the next track played or preloaded uses the new budget.
    static func mediaCacheMB() async -> Int { await run { OdmobileMediaCacheMB() } }
    @discardableResult
    static func setMediaCacheMB(_ mb: Int) async -> Bool { await run { OdmobileSetMediaCacheMB(mb) } }

    /// Moves when a track becomes playable offline, is evicted or removed, or
    /// the cache is switched on or off. Cheap enough to read on the playback poll.
    static func cacheVersion() -> Int64 { OdmobileCacheVersion() }

    // MARK: - Equalizer

    /// Full EQ + mono-downmix state. The DSP, persistence and the
    /// preset→"custom" flip on manual band edits all live engine-side; the UI
    /// only renders this state and forwards changes.
    static func eqState() async -> EQState? {
        let json = await run { OdmobileEQJSON() }
        return try? decode(json, as: EQState.self)
    }

    /// EQ setters are cheap in-memory DSP-parameter writes (the engine
    /// debounces its own persistence), so they're safe to call synchronously.
    static func setEQEnabled(_ on: Bool) { applyEQ(["enabled": on]) }
    static func setEQMono(_ on: Bool) { applyEQ(["mono": on]) }
    static func setEQPreset(_ name: String) { applyEQ(["preset": name]) }
    static func setEQBand(index: Int, gainDb: Double) { applyEQ(["band": ["index": index, "gainDb": gainDb]]) }
    static func setEQPreamp(_ db: Double) { applyEQ(["preampDb": db]) }

    /// Serializes a partial EQ update for `OdmobileSetEQJSON` (every key optional).
    private static func applyEQ(_ fields: [String: Any]) {
        guard let data = try? JSONSerialization.data(withJSONObject: fields),
              let json = String(data: data, encoding: .utf8) else { return }
        _ = OdmobileSetEQJSON(json)
    }

    // MARK: - Sleep timer

    /// Pause after `minutes` (with fade-out), or when the current track ends if
    /// `endOfTrack` is true. Passing `minutes <= 0` with `endOfTrack == false`
    /// cancels any pending timer.
    static func setSleepTimer(minutes: Int, endOfTrack: Bool) {
        OdmobileSetSleepTimer(minutes, endOfTrack ? 1 : 0)
    }
    static func cancelSleepTimer() { OdmobileCancelSleepTimer() }
    static func sleepActive() -> Bool { OdmobileSleepActive() != 0 }
    static func sleepEndOfTrack() -> Bool { OdmobileSleepEndOfTrack() != 0 }
    static func sleepRemainingMS() -> Int64 { OdmobileSleepRemainingMS() }

    // MARK: - Connect

    static func discoverDevices(_ scan: Int32, timeoutMs: Int) async -> [Device] {
        let json = await withTaskCancellationHandler {
            await runFetch { OdmobileRunDeviceScan(scan, timeoutMs) }
        } onCancel: {
            OdmobileCancelDeviceScan(scan)
        }
        return (try? decode(json, as: [Device].self)) ?? []
    }
    static func connectDevice(_ addr: String) async -> Bool { await run { OdmobileConnectDevice(addr) } }
    /// Whether the last `connectDevice` failed because that device requires
    /// pairing. A cheap atomic read engine-side, so it's called directly.
    static func connectNeedsPairing() -> Bool { OdmobileConnectNeedsPairing() }
    /// Trades the 6-digit code shown on the device at `addr` (the same string
    /// `connectDevice` takes) for a session the engine keeps for later connects.
    /// A blocking network call engine-side. It only says yes or no: the reason
    /// for a refusal isn't available.
    static func pairDevice(_ addr: String, code: String) async -> Bool {
        await run { OdmobilePairDevice(addr, code) }
    }
    static func disconnectDevice() async { await run { OdmobileDisconnectDevice() } }
    static func connectedDevice() -> String { OdmobileConnectedDevice() }
    /// A player reached over Tailscale keeps its own queue: it takes no songs from
    /// here, and Next and Previous move it there. A cheap read, like the one above.
    static func connectedOwnMusic() -> Bool { OdmobileConnectedOwnMusic() }
    /// What the connected device plays.
    static func deviceTrack() -> Track? {
        guard let track = try? decode(OdmobileNowPlaying(), as: Track.self), !track.id.isEmpty else { return nil }
        return track
    }
    static func deviceNext() async { await run { OdmobileDeviceNext() } }
    static func devicePrev() async { await run { OdmobileDevicePrev() } }
    /// Saves the address of such a player for the device picker; false when it is none.
    static func addTailnetPlayer(_ address: String) async -> Bool { await run { !OdmobileAddTailnetPlayer(address).isEmpty } }
    static func removeTailnetPlayer(_ origin: String) async { await run { _ = OdmobileRemoveTailnetPlayer(origin) } }
    /// Async like setVolume: Connect-routed, so a blocking HTTP POST engine-side.
    static func setRepeat(_ mode: Int) async { await run { OdmobileSetRepeat(mode) } }
    static func setShuffle(_ on: Bool) async { await run { OdmobileSetShuffle(on ? 1 : 0) } }
    /// The engine's current repeat mode ("off"|"all"|"one"). While routed to a
    /// Connect device this is the *remote host's* mode (its routed snapshot), so
    /// the UI can reflect casting/external changes. A cheap mutex-guarded read
    /// (no network), so — like `state`/`connectedDevice` — it's called directly.
    static func getRepeat() -> String { OdmobileGetRepeat() }
    /// Whether shuffle is on per the engine (the remote host's flag while
    /// casting). Cheap synchronous read, same as `getRepeat`.
    static func getShuffle() -> Bool { OdmobileGetShuffle() }

    // MARK: - Engine queue sync (app queue -> engine)

    /// Mirrors the app's playback queue into the engine so web/Connect remotes
    /// see it on `/status` and `/next`+`/prev` walk it. The cursor resets to 0 —
    /// follow with `setQueueIndex`. Pass "[]" to clear. Best-effort; runs on the
    /// IO queue (JSON parse + a control-state notify engine-side).
    static func setQueueJSON(_ json: String) async {
        await run {
            var err: NSError?
            _ = OdmobileSetQueueJSON(json, &err)
        }
    }
    /// Aligns the engine queue's cursor to `i` (clamped; no-op when empty).
    static func setQueueIndex(_ i: Int) async { await run { OdmobileSetQueueIndex(i) } }

    /// Content-mutation counter. Cursor moves do not bump it. A cheap read.
    static func queueVersion() -> Int64 { OdmobileQueueVersion() }
    /// Engine cursor, or the other device's row while casting. A cheap read.
    static func queueIndex() -> Int { OdmobileQueueIndex() }

    struct QueueSnapshot {
        var version: Int64
        var index: Int
        var tracks: [Track]
    }

    /// One read of the engine queue. Nil when the payload is not a snapshot.
    /// An empty track list is a real snapshot.
    static func queueSnapshot() -> QueueSnapshot? {
        let json = OdmobileQueueJSON()
        guard let data = json.data(using: .utf8),
              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              let rawTracks = obj["tracks"] else { return nil }
        guard let tracksData = try? JSONSerialization.data(withJSONObject: rawTracks),
              let tracks = try? decoder.decode([Track].self, from: tracksData) else { return nil }
        let version = (obj["version"] as? NSNumber)?.int64Value ?? 0
        let index = (obj["index"] as? NSNumber)?.intValue ?? -1
        return QueueSnapshot(version: version, index: index, tracks: tracks)
    }

    // MARK: - Engine queue edits (Up-Next screen)

    /// Removes the engine-queue row at `index` (the engine ignores the currently
    /// playing row and out-of-range indices, and bumps the queue version so
    /// remotes see the edit). Runs on the IO queue.
    static func queueRemove(_ index: Int) async { await run { OdmobileQueueRemove(index) } }
    /// Reorders the engine queue (`from` -> final index `to`); the cursor follows
    /// the tracks it referenced. Out-of-range / `from == to` are engine no-ops.
    static func queueMove(from: Int, to: Int) async { await run { OdmobileQueueMove(from, to) } }
    /// Inserts `track` immediately after the engine queue's current row
    /// ("Play Next"). The wire JSON is the same shape `setQueueJSON` accepts; the
    /// engine takes the first element of the 1-item array.
    static func queueInsertNext(_ track: Track) async {
        let json = queueJSON([track])
        await run { OdmobileQueueInsertNext(json) }
    }

    /// Serializes tracks into the wire shape `setQueueJSON` expects
    /// (`[{id,name,durationMs,artistLine,artistId,artists:[{id,name}],albumName,
    /// artworkUrl,explicit}]`). "[]" for an empty queue.
    static func queueJSON(_ tracks: [Track]) -> String {
        let arr: [[String: Any]] = tracks.map { t in
            [
                "id": t.id,
                "name": t.name,
                "durationMs": t.durationMs,
                "artistLine": t.artistLine,
                "artistId": t.artistId ?? "",
                "artists": t.artists.map { ["id": $0.id, "name": $0.name] },
                "albumName": t.albumName,
                "artworkUrl": t.artworkUrl,
                "explicit": t.explicit,
            ]
        }
        guard let data = try? JSONSerialization.data(withJSONObject: arr),
              let json = String(data: data, encoding: .utf8) else { return "[]" }
        return json
    }

    // MARK: - Web remote

    static func webRemoteSetEnabled(_ on: Bool) { OdmobileWebRemoteSetEnabled(on ? 1 : 0) }
    static func webRemoteInfo() async -> WebRemoteInfo? {
        let json = await run { OdmobileWebRemoteInfo() }
        return try? decode(json, as: WebRemoteInfo.self)
    }
    static func webRemoteQRPNG() async -> Data? { await run { OdmobileWebRemoteQRPNG() } }

    // MARK: - OpenDeezer Connect host (make this device controllable)

    static func connectHostSetEnabled(_ on: Bool) { OdmobileConnectHostSetEnabled(on ? 1 : 0) }
    static func connectHostInfo() async -> ConnectHostInfo? {
        let json = await run { OdmobileConnectHostInfo() }
        return try? decode(json, as: ConnectHostInfo.self)
    }
    /// Whether other devices must pair with the phone remote's code before they
    /// can control this one (off by default). Both read and write touch the
    /// control config on disk, so they run off the main thread; the write
    /// applies live and returns false when it couldn't be saved.
    static func requirePairing() async -> Bool { await run { OdmobileRequirePairing() } }
    static func setRequirePairing(_ on: Bool) async -> Bool { await run { OdmobileSetRequirePairing(on) } }

    // MARK: - Downloads (premium-only)

    static func fileExports(_ owner: String, _ command: ExportCommand) async -> ExportReply? {
        guard !owner.isEmpty, let data = try? JSONEncoder().encode(command) else { return nil }
        let raw = String(decoding: data, as: UTF8.self)
        return await run {
            guard libraryListener == owner else { return nil }
            let json = OdmobileFileExportsJSON(owner, raw)
            guard libraryListener == owner else { return nil }
            return try? decoder.decode(ExportReply.self, from: Data(json.utf8))
        }
    }

    static func updateDownloadNetwork(_ allowed: Bool, _ metered: Bool, _ changed: Bool) -> Int64 {
        OdmobileUpdateDownloadNetwork(allowed, metered, changed)
    }

    private static func approved(_ kind: String, _ id: String, _ permit: DownloadApproval) async -> String {
        await downloadRunner.run(cancelledValue: "") { OdmobileDownloadApproved(kind, id, "", permit.listener, permit.revision) }
    }

    /// `OdmobileDownloadForOffline` result: `{"status":"…","key":"…","trackID":"…"}`
    /// on success (status is "cached"/"already_cached"/"cache_only") or
    /// `{"error":"…"}` on failure. `key` is `<trackID>.<format>`. All optional so
    /// a partial/malformed reply still decodes.
    struct OfflineResult: Decodable {
        var code: String? = nil
        let status: String?
        let key: String?
        let trackID: String?
        let error: String?
        /// The track id that was cached, derived from `trackID` (preferred) or the
        /// `<id>.<fmt>` prefix of `key`.
        var cachedTrackID: String? {
            if let t = trackID, !t.isEmpty { return t }
            guard let key, !key.isEmpty else { return nil }
            let head = key.split(separator: ".", maxSplits: 1).first.map(String.init)
            return (head?.isEmpty == false) ? head : nil
        }
    }

    /// Caches `id`'s raw stream into the on-disk media cache so later plays are
    /// network-free. Blocking engine-side (network fetch + cache write), so it
    /// waits its turn among the downloads. Premium-only, and requires the stream
    /// cache to be enabled (Settings › Stream cache > 0) — a Free account or a
    /// disabled cache comes back with the reason in `error`.
    static func downloadForOffline(id: String, permit: DownloadApproval) async -> OfflineResult {
        let json = await approved("pin", id, permit)
        return (try? decoder.decode(OfflineResult.self, from: Data(json.utf8)))
            ?? OfflineResult(status: nil, key: nil, trackID: nil, error: nil)
    }
    /// True when the current track is Deezer's 30-second preview fallback — rare;
    /// a Free account normally streams the full 128 kbps track. Cheap engine read,
    /// so (like `state`/`volume`) it's called directly.
    static func isPreview() -> Bool { OdmobileIsPreview() }

    // MARK: - Free-tier ads / play reporting (Deezer Free only)

    /// Whether the Free-tier ads / play-reporting opt-out is on. Only meaningful
    /// for a Deezer Free account — paid plans carry no ads.
    static func adsDisabled() async -> Bool { await run { OdmobileAdsDisabled() } }
    @discardableResult
    static func setAdsDisabled(_ disabled: Bool) async -> Bool { await run { OdmobileSetAdsDisabled(disabled) } }

    // MARK: - Misc

    static func fetch(_ url: String) async -> Data? { await runFetch { OdmobileFetch(url) } }
}

extension Engine {
    struct Listener: Decodable {
        let userId, name: String
        let isKid, current: Bool
    }
    struct CachedSong: Decodable, Identifiable {
        let id, title, artist: String
        /// 0 or absent when the cache doesn't know the length.
        let durationMs: Int64?
    }
    struct SavedPlayback: Decodable {
        let tracks: [Track]
        let index: Int
    }

    /// `switchedNotSaved`: the profile is in use, but the next launch opens the previous one.
    enum ListenerSwitchResult { case failed, switched, switchedNotSaved }

    static func listeners() async -> [Listener] {
        (try? decode(await personal { OdmobileProfiles() }, as: [Listener].self)) ?? []
    }

    static func switchListener(_ id: String) async -> ListenerSwitchResult {
        switch await endingDownloads({ OdmobileSwitchProfile(id) }) {
        case 1: .switched
        case 2: .switchedNotSaved
        default: .failed
        }
    }

    /// Saves the profile in use for the next launch. Playback and downloads go on.
    static func saveProfile(_ listener: String) async -> Bool {
        await run { OdmobileSaveProfileFor(listener) }
    }

    static func cachedSongs() async -> [CachedSong] {
        struct Cache: Decodable { let tracks: [CachedSong] }
        return (try? decode(await personal { OdmobileCacheJSON() }, as: Cache.self))?.tracks ?? []
    }

    static func removeCache(_ id: String?) async -> Bool {
        await run {
            if let id { return OdmobileRemoveCachedTrack(id) }
            return OdmobileClearMediaCache()
        }
    }

    static func savePlayback() async {
        _ = await run { OdmobileSaveSession() }
    }

    static func savedPlayback() async -> SavedPlayback? {
        await personal {
            guard let saved = try? decode(OdmobileSessionJSON(), as: SavedPlayback.self),
                  saved.tracks.indices.contains(saved.index) else { return nil }
            return saved
        }
    }

    static func clearSavedPlayback(_ listener: String) async -> Bool {
        await run { OdmobileClearSessionFor(listener) }
    }

    static func resumePlayback(_ listener: String) async -> SavedPlayback? {
        await run {
            guard let saved = try? decode(OdmobileSessionJSON(), as: SavedPlayback.self),
                  saved.tracks.indices.contains(saved.index), OdmobileResumeSessionFor(listener) else { return nil }
            return saved
        }
    }
}
