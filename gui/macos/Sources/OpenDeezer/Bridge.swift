import Foundation
import CDeezerCore

// Core wraps the C functions exported by the Go engine (libdeezercore).
// All list/search calls return a malloc'd JSON string that must be DZFree'd.
enum Core {
    // withC passes a Swift string as a mutable C string to a Go-exported call.
    private static func withC<T>(_ s: String, _ f: (UnsafeMutablePointer<CChar>) -> T) -> T {
        s.withCString { f(UnsafeMutablePointer(mutating: $0)) }
    }

    // withC2 passes two Swift strings as C strings (e.g. playlistID + trackID).
    private static func withC2<T>(_ a: String, _ b: String,
                                  _ f: (UnsafeMutablePointer<CChar>, UnsafeMutablePointer<CChar>) -> T) -> T {
        withC(a) { pa in withC(b) { pb in f(pa, pb) } }
    }

    // takeString copies + frees a malloc'd C string (for non-JSON returns).
    private static func takeString(_ ptr: UnsafeMutablePointer<CChar>?) -> String {
        guard let p = ptr else { return "" }
        defer { DZFree(p) }
        return String(cString: p)
    }

    private static func takeJSON(_ ptr: UnsafeMutablePointer<CChar>?) -> Data? {
        guard let p = ptr else { return nil }
        defer { DZFree(p) }
        return String(cString: p).data(using: .utf8)
    }

    private static func decode<T: Decodable>(_ type: T.Type, _ data: Data?) -> T? {
        guard let data else { return nil }
        return try? JSONDecoder().decode(T.self, from: data)
    }

    /// Blank, unparseable, or an object whose "error" string is non-empty.
    /// `{"tracks":[]}` is a successful empty list. A bare array is not an error envelope.
    static func jsonFailed(_ data: Data?) -> Bool {
        guard let data, !data.isEmpty,
              let obj = try? JSONSerialization.jsonObject(with: data) else { return true }
        guard let dict = obj as? [String: Any] else { return false }
        if let err = dict["error"] as? String, !err.isEmpty { return true }
        return false
    }

    private static func tracks(from ptr: UnsafeMutablePointer<CChar>?) -> [Track]? {
        let data = takeJSON(ptr)
        if jsonFailed(data) { return nil }
        return decode(TracksResponse.self, data)?.tracks ?? []
    }

    // MARK: session

    static func initialize(arl: String) -> Bool {
        withC(arl) { DZInit($0) } == 1
    }

    /// The login for `initialize`: $DEEZER_ARL, else the one saved last by any of
    /// the apps, else "". `refused`: the keychain did not say whether it has one.
    /// This, saving and forgetting wait for the user if the keychain asks for its
    /// password: never on the main thread.
    static func savedARL() -> (arl: String, refused: Bool) {
        (takeString(DZLoadARL()), DZLoginRefused() == 1)
    }

    static func saveARL(_ arl: String) { _ = withC(arl) { DZSaveARL($0) } }

    /// Deletes the saved login. Returns the files that could not be deleted: they
    /// sign the listener in again at the next launch.
    @discardableResult
    static func forgetARL() -> [String] {
        struct Answer: Decodable { let left: [String] }
        return decode(Answer.self, takeJSON(DZForgetARL()))?.left ?? []
    }

    /// Why the most recent `initialize` failed — only meaningful when it returned
    /// false: 0 = ok, 1 = ARL expired/invalid (re-auth needed), 2 = no internet
    /// (offer retry), 3 = other. The DZLoginErrorKind symbol lands in
    /// Clib/libdeezercore.h when `make corelib` regenerates it; the engine export
    /// already exists.
    static func loginErrorKind() -> Int { Int(DZLoginErrorKind()) }

    /// True while the engine runs without a Deezer session: the last
    /// `initialize` found no network and no earlier one logged in. Only the
    /// tracks `cacheJSON` lists play in that state.
    static func offlineMode() -> Bool { DZOfflineMode() == 1 }

    static var userID: String {
        guard let p = DZUserID() else { return "" }
        defer { DZFree(p) }
        return String(cString: p)
    }

    /// Human label for the current stream's actual format (e.g. "FLAC · lossless").
    static var format: String {
        guard let p = DZFormat() else { return "" }
        defer { DZFree(p) }
        return String(cString: p)
    }

    // MARK: account

    /// Logged-in plan + entitlements; nil until login completes.
    static func account() -> Account? {
        decode(Account.self, takeJSON(DZAccountJSON()))
    }

    // MARK: browse

    static func library() -> LibrarySnapshot? {
        decode(LibrarySnapshot.self, takeJSON(DZLibraryJSON()))
    }

    static func setFavorite(_ listener: String, kind: String, id: String, on: Bool) -> Bool {
        withC(listener) { key in
            withC2(kind, id) { type, item in DZSetLibraryFavorite(key, type, item, on ? 1 : 0) == 1 }
        }
    }

    static func favorites() -> [Track]? { tracks(from: DZFavoritesJSON()) }
    /// The account's liked-track ids (DZFavoriteIDsJSON) as a bare JSON string
    /// array (e.g. ["123","456"]). Seeds the truthful heart state so the like
    /// button is accurate on every track — not just tracks in the loaded list.
    /// nil when they could not be read.
    static func favoriteIDs() -> [String]? {
        decode([String].self, takeJSON(DZFavoriteIDsJSON()))
    }
    static func playlists() -> [Playlist]? {
        let data = takeJSON(DZLibraryPlaylistsJSON())
        if jsonFailed(data) { return nil }
        return decode(PlaylistsResponse.self, data)?.playlists ?? []
    }
    static func playlistTracks(_ id: String) -> [Track]? {
        tracks(from: withC(id) { DZPlaylistTracksJSON($0) })
    }
    static func albumTracks(_ id: String) -> [Track]? {
        tracks(from: withC(id) { DZAlbumTracksJSON($0) })
    }
    static func albumDetails(_ id: String) -> AlbumDetails? {
        decode(AlbumDetails.self, takeJSON(withC(id) { DZAlbumDetailsJSON($0) }))
    }
    /// The song itself, for an id that came without its name.
    static func track(_ id: String) -> Track? {
        decode(Track.self, takeJSON(withC(id) { DZTrackDetailsJSON($0) }))
    }
    static func trackDetails(_ id: String) -> TrackDetails? {
        decode(TrackDetails.self, takeJSON(withC(id) { DZTrackDetailsJSON($0) }))
    }
    static func discography(_ artistID: String) -> [Release] {
        decode(DiscographyResponse.self, takeJSON(withC(artistID) { DZDiscographyJSON($0) }))?.releases ?? []
    }
    static func search(_ q: String) -> SearchResponse? {
        decode(SearchResponse.self, takeJSON(withC(q) { DZSearchJSON($0) }))
    }
    static func searchMore(_ q: String, kind: String, from index: Int) -> SearchResponse? {
        decode(SearchResponse.self, takeJSON(withC(q) { q in withC(kind) { DZSearchMoreJSON(q, $0, Int32(index)) } }))
    }

    // Work off the main thread can run after a switch. The calls with a `listener`, the key of
    // who was on screen when they asked, then do nothing for the next one.

    static func recentSearches(_ listener: String) -> [String] {
        decode(RecentSearchesResponse.self, takeJSON(withC(listener) { DZRecentSearchesForJSON($0) }))?.searches ?? []
    }
    static func addRecentSearch(_ listener: String, _ q: String) { _ = withC2(listener, q) { DZRecentSearchAddFor($0, $1) } }
    static func clearRecentSearches(_ listener: String) { _ = withC(listener) { DZRecentSearchesClearFor($0) } }

    /// One Deezer link, not a search such as "1999".
    static func looksLikeLink(_ raw: String) -> Bool {
        withC(raw) { DZLooksLikeLink($0) } != 0
    }

    /// Follows a short link only while every hop stays on a Deezer host.
    /// Nil when the engine returned an error code.
    static func resolveLink(_ raw: String) -> ResolvedLink? {
        let data = takeJSON(withC(raw) { DZResolveLinkJSON($0) })
        if jsonFailed(data) { return nil }
        guard let link = decode(ResolvedLink.self, data),
              !link.kind.isEmpty, !link.id.isEmpty else { return nil }
        return link
    }

    /// The public page, or "" when this kind or id cannot be shared.
    static func shareURL(kind: String, id: String) -> String {
        let kind = kind.trimmingCharacters(in: .whitespacesAndNewlines)
        let id = id.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !kind.isEmpty, !id.isEmpty else { return "" }
        return withC2(kind, id) { takeString(DZShareURL($0, $1)) }
    }
    static func charts() -> ChartsResponse? {
        decode(ChartsResponse.self, takeJSON(DZChartsJSON()))
    }
    /// The names of genres and radios come in the language the app shows.
    static func explore() -> ExploreResponse? {
        let language = Bundle.module.preferredLocalizations.first ?? "en"
        return decode(ExploreResponse.self, takeJSON(withC(language) { DZExploreJSON($0) }))
    }
    static func genreCharts(_ id: String) -> ChartsResponse? {
        decode(ChartsResponse.self, takeJSON(withC(id) { DZGenreChartsJSON($0) }))
    }
    static func stationTracks(_ id: String) -> [Track]? {
        tracks(from: withC(id) { DZStationTracksJSON($0) })
    }
    static func home() -> HomeResponse? {
        decode(HomeResponse.self, takeJSON(DZHomeJSON()))
    }
    static func homeSections() -> [HomeSection]? {
        let language = Bundle.module.preferredLocalizations.first ?? "en"
        return decode(HomeSectionsResponse.self, takeJSON(withC(language) { DZHomeSectionsJSON($0) }))?.sections
    }
    static func artistTop(_ id: String) -> [Track]? {
        tracks(from: withC(id) { DZArtistTopJSON($0) })
    }
    static func artistProfile(_ id: String) -> ArtistProfile? {
        decode(ArtistProfile.self, takeJSON(withC(id) { DZArtistProfileJSON($0) }))
    }
    static func lyrics(_ id: String) -> Lyrics? {
        decode(Lyrics.self, takeJSON(withC(id) { DZLyricsJSON($0) }))
    }

    // MARK: playback

    @discardableResult
    static func play(_ id: String, durationMs: Int64) -> Bool {
        withC(id) { DZPlay($0, Int64(durationMs)) } == 1
    }
    static func togglePause() { DZTogglePause() }
    static func stop() { DZStop() }
    static func seek(_ ms: Int64) { DZSeek(ms) }
    static func setVolume(_ v: Double) { DZSetVolume(v) }
    static var volume: Double { DZVolume() }
    static var state: PlayerState { PlayerState(rawValue: Int(DZState())) ?? .stopped }
    static var positionMs: Int64 { DZPositionMS() }
    static var durationMs: Int64 { DZDurationMS() }
    static var finishedCount: Int { Int(DZFinishedCount()) }

    // MARK: downloads

    static func fileExports(_ owner: String, _ command: ExportCommand) -> ExportReply? {
        guard !owner.isEmpty, let data = try? JSONEncoder().encode(command) else { return nil }
        let result = withC2(owner, String(decoding: data, as: UTF8.self)) {
            takeJSON(DZFileExportsJSON($0, $1))
        }
        return decode(ExportReply.self, result)
    }

    /// Current download folder (env / config / default).
    static func downloadDir() -> String { takeString(DZDownloadDir()) }
    /// Persists the download folder ("" resets to the default); true on success.
    static func setDownloadDir(_ p: String) -> Bool { withC(p) { DZSetDownloadDir($0) } == 1 }
    /// True when the current track is Deezer's 30-second preview (fallback).
    static func isPreview() -> Bool { DZIsPreview() == 1 }

    // MARK: free-tier ads (Deezer Free)

    // The DZAdsDisabled / DZSetAdsDisabled symbols land in Clib/libdeezercore.h
    // when `make corelib` regenerates it; the engine exports already exist.
    // Only meaningful for a Deezer Free account — premium plans have no ads.

    /// True when the free-tier ads / play-reporting opt-out is on.
    static func adsDisabled() -> Bool { DZAdsDisabled() == 1 }
    /// Turns the free-tier ads / play-reporting opt-out on (off == true) or off.
    static func setAdsDisabled(_ off: Bool) { _ = DZSetAdsDisabled(off ? 1 : 0) }

    // MARK: now playing (engine truth)

    // DZNowPlayingJSON returns a jTrack-shaped object for the track the engine is
    // ACTUALLY playing. The remote (OpenDeezer Connect) variant carries no
    // per-artist ids (artists is null) but does supply artistId (the primary
    // artist's id) so the Artist button can navigate even when routed remotely.
    private struct NowPlayingTrack: Decodable {
        let id: String
        let name: String
        let durationMs: Int64
        let artists: [Artist]?
        let artistId: String?   // primary artist id; set by engine when routed via Connect
        let artistLine: String
        let albumName: String
        let artworkUrl: String
        let explicit: Bool
    }

    /// The track the engine is ACTUALLY playing — started on this device via the
    /// control API, or the REMOTE device's current track when routed through
    /// OpenDeezer Connect. Returns nil when the engine reports nothing (empty
    /// object / no id) so callers keep their last display.
    static func nowPlaying() -> Track? {
        guard let np = decode(NowPlayingTrack.self, takeJSON(DZNowPlayingJSON())),
              !np.id.isEmpty else { return nil }
        // When routed through OpenDeezer Connect the artists list is absent but
        // the engine now supplies artistId. Synthesise a single Artist entry so
        // the Artist button in PlayerBar stays enabled and openArtistForCurrent()
        // can navigate correctly.
        let artists: [Artist]
        if let a = np.artists, !a.isEmpty {
            artists = a
        } else if let aid = np.artistId, !aid.isEmpty {
            artists = [Artist(id: aid, name: np.artistLine)]
        } else {
            artists = []
        }
        return Track(id: np.id, name: np.name, durationMs: np.durationMs,
                     artists: artists, artistLine: np.artistLine,
                     albumName: np.albumName, artworkUrl: np.artworkUrl,
                     explicit: np.explicit)
    }

    // MARK: repeat / shuffle (engine forwarding for OpenDeezer Connect)

    /// Forwards the repeat-mode change to the connected remote device when routed.
    /// mode: 0 = off, 1 = all, 2 = one — matches RepeatMode.rawValue.
    static func setRepeat(_ mode: Int) { DZSetRepeat(Int32(mode)) }
    /// Forwards the shuffle change to the connected remote device when routed.
    static func setShuffle(_ on: Bool) { DZSetShuffle(on ? 1 : 0) }

    // DZGetRepeat / DZGetShuffle report the mode the engine is ACTUALLY in — the
    // engine queue's when playing here (so a change made by any local client is
    // seen), or the routed device's snapshot when casting. The poll reads these
    // so the displayed repeat/shuffle always reflect the truth.

    /// Engine repeat mode: "off" | "all" | "one".
    static func getRepeat() -> String { takeString(DZGetRepeat()) }
    /// True when the engine reports shuffle on.
    static func getShuffle() -> Bool { DZGetShuffle() == 1 }

    // MARK: audio quality

    /// Quality level: 0 = Normal (MP3 128), 1 = High (MP3 320), 2 = HiFi (FLAC).
    static func setQuality(_ level: Int) { DZSetQuality(Int32(level)) }
    static var quality: Int { Int(DZQuality()) }

    // MARK: replay gain

    /// Loudness normalization. The engine owns the value; init UI from `replayGain`.
    static func listening(_ key: Int) -> Int { Int(DZListeningSetting(Int32(key))) }
    static func setListening(_ key: Int, _ on: Bool) -> Bool { DZSetListeningSetting(Int32(key), on ? 1 : 0) == 1 }
    static func connectListenBrainz(_ token: String) -> Bool {
        withC(token) { DZConnectListenBrainz($0) } == 1
    }
    static func endListening() { DZEndListening() }

    static func setReplayGain(_ on: Bool) { DZSetReplayGain(on ? 1 : 0) }
    static var replayGain: Bool { DZReplayGain() == 1 }

    // MARK: playlist mutations (v0.4)

    static var listenerKey: String { takeString(DZListenerKey()) }

    static func playlistForm(_ key: String, _ request: PlaylistForm.Request) -> PlaylistForm.Response? {
        guard let data = try? JSONEncoder().encode(request) else { return nil }
        let reply = withC2(key, String(decoding: data, as: UTF8.self)) {
            takeJSON(DZPlaylistFormJSON($0, $1))
        }
        return decode(PlaylistForm.Response.self, reply)
    }

    static func playlistRows(_ key: String) -> [Playlist]? {
        guard !key.isEmpty, listenerKey == key,
              let rows = decode(PlaylistsResponse.self, takeJSON(DZLibraryPlaylistsJSON()))?.playlists,
              listenerKey == key else { return nil }
        return rows
    }

    enum PlaylistAction: String { case remove, delete }

    @discardableResult
    static func editPlaylist(_ listener: String, _ action: PlaylistAction, _ item: String, _ value: String = "") -> Bool {
        withC2(listener, action.rawValue) { key, verb in
            withC2(item, value) { DZEditPlaylist(key, verb, $0, $1) == 1 }
        }
    }

    // MARK: 4.0 session, cache, profiles, pairing notice
    //
    // These symbols are not in the checked-in Clib/libdeezercore-*.h snapshots.
    // Those headers describe the checked-in .a archives, which this pass does not
    // edit. `make corelib` regenerates the header and the archive together; until
    // that runs on a Mac this client is written, not compiled.

    static func sessionSave() -> Bool { DZSessionSave() == 1 }

    /// Ends the listener's session in the engine: saves where they left off,
    /// stops playback, leaves a Connect device and empties the queue, then closes
    /// the control API and forgets the login. Blocking; wait for it before the
    /// next `initialize`.
    static func logout() { DZLogout() }

    static func sessionJSON() -> SavedSession? {
        guard let s = decode(SavedSession.self, takeJSON(DZSessionJSON())),
              s.current != nil else { return nil }
        return s
    }

    static func sessionResume(_ listener: String) -> Bool { withC(listener) { DZSessionResumeFor($0) } == 1 }

    static func sessionClear(_ listener: String) -> Bool { withC(listener) { DZSessionClearFor($0) } == 1 }

    static func profiles() -> [FamilyProfile] {
        decode([FamilyProfile].self, takeJSON(DZProfilesJSON())) ?? []
    }

    /// 0 = failed, 1 = switched and saved, 2 = switched but the choice was not saved.
    static func switchProfile(_ userID: String) -> Int {
        withC(userID) { Int(DZSwitchProfile($0)) }
    }

    static func cacheJSON() -> CacheSnapshot? {
        decode(CacheSnapshot.self, takeJSON(DZCacheJSON()))
    }

    /// Moves when a track becomes playable offline, is evicted or removed, or
    /// the cache is switched on or off. Cheap; read `cacheJSON` only when it moves.
    static var cacheVersion: Int64 { Int64(DZCacheVersion()) }

    static func cacheRemove(_ trackID: String) -> Bool {
        withC(trackID) { DZCacheRemove($0) } == 1
    }

    static func cacheClear() -> Bool { DZCacheClear() == 1 }

    static func connectNeedsPairing() -> Bool { DZConnectNeedsPairing() == 1 }

    /// Trades the 6-digit code shown on the device at `addr` (host:port, as
    /// passed to `connectDevice`) for a session kept for later connects. Blocking
    /// (network): call it off the main thread. The engine gives no reason for a
    /// refusal.
    static func pairDevice(_ addr: String, code: String) -> Bool {
        withC2(addr, code) { DZPairDevice($0, $1) } == 1
    }

    /// Whether other devices must pair with a code before they can control this one.
    static func requirePairing() -> Bool { DZRequirePairing() == 1 }
    /// Persists that setting and applies it live; false when it could not be saved.
    static func setRequirePairing(_ on: Bool) -> Bool { DZSetRequirePairing(on ? 1 : 0) == 1 }
    static func savedOwner() -> String { takeString(DZOfflineListenerKey()) }

    static func savedCommand(_ owner: String, _ command: SavedCommand) -> SavedReply? {
        guard !owner.isEmpty, let data = try? JSONEncoder().encode(command) else { return nil }
        let reply = withC2(owner, String(decoding: data, as: UTF8.self)) {
            takeJSON(DZOfflineCollectionsJSON($0, $1))
        }
        return decode(SavedReply.self, reply)
    }

    // MARK: Flow (v0.4)

    static func aiContentFilter(_ owner: String, _ action: AIContentSetting.Action) -> AIContentSetting.Reply? {
        let reply = withC2(owner, action.rawValue) { takeJSON(DZAIContentFilterJSON($0, $1)) }
        return decode(AIContentSetting.Reply.self, reply)
    }

    static func recommendationRequest(_ owner: String, _ command: RecommendationReview.Command) -> RecommendationReview.Reply? {
        guard !owner.isEmpty, let data = try? JSONEncoder().encode(command) else { return nil }
        let reply = withC2(owner, String(decoding: data, as: UTF8.self)) {
            takeJSON(DZRecommendationsJSON($0, $1))
        }
        return decode(RecommendationReview.Reply.self, reply)
    }

    static func flowRequest(_ listener: String, _ request: FlowRequest) -> FlowReply? {
        guard !listener.isEmpty, let data = try? JSONEncoder().encode(request) else { return nil }
        let reply = withC2(listener, String(decoding: data, as: UTF8.self)) {
            takeJSON(DZFlowSessionJSON($0, $1))
        }
        return decode(FlowReply.self, reply)
    }

    // MARK: radio / mixes (v2.2)

    // DZTrackMixJSON / DZArtistMixJSON return {tracks:[...]} in the exact same
    // wire shape as DZFlowJSON, so they decode through TracksResponse and feed
    // the identical load+play code path Flow uses.

    /// "Song radio" seeded from a track (the seed track is kept first).
    /// Episodes are not queue rows, so they are dropped here. Kind stays off
    /// Track: encoding it would send null into the queue the engine stores.
    static func trackMix(_ id: String) -> [Track]? {
        let data = takeJSON(withC(id) { DZTrackMixJSON($0) })
        if jsonFailed(data) { return nil }
        let tracks = decode(TracksResponse.self, data)?.tracks ?? []
        struct Row: Decodable { let kind: String? }
        struct Wrap: Decodable { let tracks: [Row] }
        let kinds = decode(Wrap.self, data)?.tracks ?? []
        return tracks.enumerated().compactMap { i, t in
            if i < kinds.count, kinds[i].kind == "episode" { return nil }
            return t
        }
    }
    /// "Artist radio" seeded from an artist.
    static func artistMix(_ id: String) -> [Track]? {
        tracks(from: withC(id) { DZArtistMixJSON($0) })
    }

    // MARK: listening history + stats (v2.2)

    /// Newest `n` entries of the machine-local listening history (newest first);
    /// n <= 0 returns all. Empty/unavailable history yields [].
    static func historyRecent(_ n: Int) -> [HistoryEntry] {
        decode([HistoryEntry].self, takeJSON(DZHistoryRecentJSON(Int32(n)))) ?? []
    }
    /// Local listening stats over the last `sinceDays` (<= 0 = all history).
    static func historyStats(sinceDays: Int) -> HistoryStats? {
        decode(HistoryStats.self, takeJSON(DZHistoryStatsJSON(Int32(sinceDays))))
    }
    /// Writes the plays of the last `sinceDays` (<= 0 = all history) to `path`:
    /// JSON when it ends in .json, else CSV.
    static func exportHistory(_ listener: String, to path: String, sinceDays: Int) -> Bool {
        withC2(listener, path) { DZHistoryExportFor($0, $1, Int32(sinceDays)) } == 1
    }

    // MARK: media cache (v2.2)

    /// On-disk raw-stream cache budget in MB (0 = off, the default).
    static func mediaCacheMB() -> Int { Int(DZMediaCacheMB()) }
    /// Saves the raw-stream cache budget (0/negative disables it) and applies it
    /// immediately. True on success.
    @discardableResult
    static func setMediaCacheMB(_ mb: Int) -> Bool { DZSetMediaCacheMB(Int32(mb)) == 1 }

    // MARK: queue sync (v2.2)

    // Mirror the GUI's play queue into the engine so remote /status and the
    // engine's gapless-promote path see — and can drive — the real queue. The
    // JSON is an array of the same track objects the DZ*JSON endpoints return
    // ({id,name,durationMs,artistLine,artists,albumName,artworkUrl,explicit});
    // encoding [Track] produces exactly that (artistId is optional server-side).

    /// Replaces the engine-side queue with `tracks`. Pass [] to clear. True on ok.
    @discardableResult
    static func queueSet(_ tracks: [Track]) -> Bool {
        guard let data = try? JSONEncoder().encode(tracks),
              let js = String(data: data, encoding: .utf8) else { return false }
        return withC(js) { DZQueueSet($0) } == 1
    }
    /// Moves the engine queue's cursor to `i` (clamped engine-side).
    static func queueSetIndex(_ i: Int) { DZQueueSetIndex(Int32(i)) }

    // MARK: queue editing — Up-Next editor (3.0)

    // Surgical edits and a full snapshot. While this Mac is playing locally,
    // AppState mirrors its list with DZQueueSet and also adopts a snapshot when
    // the engine version moves. While casting, DZQueueJSON is the other device
    // (often the one track just sent). Those edits go to that device. DZQueueSet
    // still writes only this Mac's list.

    /// Full engine-queue snapshot: content-version, cursor and tracks — lets a
    /// GUI adopt queue edits made by a remote controller.
    struct QueueSnapshot: Decodable {
        let version: Int64
        let index: Int
        let tracks: [Track]
    }
    static func queueJSON() -> QueueSnapshot? {
        decode(QueueSnapshot.self, takeJSON(DZQueueJSON()))
    }
    /// Content-mutation counter (bumped by set/add/remove/move, not cursor moves).
    static var queueVersion: Int64 { Int64(DZQueueVersion()) }
    /// Engine queue cursor (-1 when empty / unsynced).
    static var queueIndex: Int { Int(DZQueueIndex()) }

    /// Removes the engine queue's track at `i` (the playing row is guarded engine-side).
    static func queueRemove(_ i: Int) { DZQueueRemove(Int32(i)) }
    /// Reorders the engine queue, moving `from` to `to` (cursor follows the moved track).
    static func queueMove(from: Int, to: Int) { DZQueueMove(Int32(from), Int32(to)) }
    /// Splices `track` into the engine queue right after the playing row ("play next").
    static func queueInsertNext(_ track: Track) {
        guard let data = try? JSONEncoder().encode(track),
              let js = String(data: data, encoding: .utf8) else { return }
        _ = withC(js) { DZQueueInsertNext($0) }
    }
    /// Appends `id` on the device that owns the queue. While casting that is the peer.
    static func queueAdd(_ id: String) { withC(id) { _ = DZQueueAdd($0, 0) } }
    /// Plays queue row `i` on the device that owns the queue.
    static func queueJump(_ i: Int) { _ = DZQueueJump(Int32(i)) }

    // MARK: offline download (cache a track's ciphertext for zero-network play)

    // DZDownloadForOffline pre-fetches the encrypted ciphertext into the on-disk
    // media cache and persists the stream meta, so a later DZPlay serves it with
    // zero network. Blocking + premium-only like DZDownloadTrack — call it off the
    // main thread. Returns {"status":"downloaded"|"cached","key":"..."} on success
    // or {"error":"..."}.
    static func downloadForOffline(_ id: String) -> String {
        takeString(withC(id) { DZDownloadForOffline($0) })
    }

    // MARK: podcasts (v0.4)

    static func podcastShelf(_ key: String, _ request: PodcastShelf.Request) -> PodcastShelf? {
        guard !key.isEmpty, let data = try? JSONEncoder().encode(request) else { return nil }
        let reply = withC2(key, String(decoding: data, as: UTF8.self)) {
            takeJSON(DZPodcastLibraryJSON($0, $1))
        }
        guard let shelf = decode(PodcastShelf.self, reply), shelf.listener == key else { return nil }
        return shelf
    }

    static func searchPodcasts(_ q: String) -> [Podcast]? {
        let data = takeJSON(withC(q) { DZSearchPodcastsJSON($0) })
        if jsonFailed(data) { return nil }
        return decode(PodcastsResponse.self, data)?.podcasts ?? []
    }
    static func podcastEpisodes(_ id: String) -> [Episode]? {
        let data = takeJSON(withC(id) { DZPodcastEpisodesJSON($0) })
        if jsonFailed(data) { return nil }
        return decode(EpisodesResponse.self, data)?.episodes ?? []
    }
    /// Plays a podcast episode via the plain (unencrypted) stream path.
    @discardableResult
    static func playEpisode(_ id: String, durationMs: Int64) -> Bool {
        withC(id) { DZPlayEpisode($0, Int64(durationMs)) } == 1
    }

    // MARK: audio output device (v0.4)

    static func audioDevices() -> [AudioDevice] {
        decode(AudioDevicesResponse.self, takeJSON(DZAudioDevicesJSON()))?.devices ?? []
    }
    @discardableResult
    static func setAudioDevice(_ id: String) -> Bool {
        withC(id) { DZSetAudioDevice($0) } == 1
    }
    /// Selected output device id ("" = system default).
    static var currentAudioDevice: String { takeString(DZCurrentAudioDevice()) }

    // MARK: gapless / crossfade / preload (v0.4)

    static func setGapless(_ on: Bool) { DZSetGapless(on ? 1 : 0) }
    static var gapless: Bool { DZGapless() == 1 }
    static var autoplay: Bool { DZAutoplay() == 1 }
    static func setAutoplay(_ on: Bool) { DZSetAutoplay(on ? 1 : 0) }
    static var autoplayOffered: Bool { DZAutoplayOffered() == 1 }
    static var autoplayOffer: String { takeString(DZAutoplayOffer()) }
    static func answerAutoplay(_ yes: Bool) { DZAnswerAutoplay(yes ? 1 : 0) }
    static var autoplayMissCount: Int { Int(DZAutoplayMissCount()) }
    static func setCrossfadeMS(_ ms: Int) { DZSetCrossfadeMS(Int32(ms)) }
    static var crossfadeMS: Int { Int(DZCrossfadeMS()) }
    /// How fast podcast episodes are played, 0.5 to 2. Songs always play at 1.
    static func setEpisodeSpeed(_ speed: Double) { DZSetEpisodeSpeed(speed) }
    static var episodeSpeed: Double { DZEpisodeSpeed() }
    /// Preloads the next track for a gapless/crossfaded transition.
    static func preload(_ trackID: String, durationMs: Int64) {
        withC(trackID) { DZPreload($0, Int64(durationMs)) }
    }
    /// Discards a preloaded next track. Call when the upcoming track is no
    /// longer deterministic (shuffle/repeat toggled after a preload was armed)
    /// so a stale preload can't be gaplessly swapped in.
    static func clearPreload() { DZClearPreload() }

    // MARK: sleep timer (v1.6)

    /// Arms the sleep timer. `minutes` > 0 pauses playback (with an automatic
    /// fade-out) after that many minutes; `endOfTrack` pauses when the current
    /// track ends (minutes ignored). minutes <= 0 with endOfTrack == false cancels.
    static func setSleepTimer(minutes: Int, endOfTrack: Bool) {
        DZSetSleepTimer(Int32(minutes), endOfTrack ? 1 : 0)
    }
    /// Cancels any armed sleep timer.
    static func cancelSleepTimer() { DZCancelSleepTimer() }
    /// True while a sleep timer (minutes or end-of-track) is armed.
    static func sleepActive() -> Bool { DZSleepTimerActive() == 1 }
    /// True when the armed timer fires at the end of the current track.
    static func sleepEndOfTrack() -> Bool { DZSleepTimerEndOfTrack() == 1 }
    /// Milliseconds until a minutes-based timer fires (0 for end-of-track / off).
    static func sleepRemainingMS() -> Int64 { DZSleepTimerRemainingMS() }

    // MARK: equalizer / mono downmix (v1.7)

    // The DZEQJSON / DZSetEQJSON symbols land in Clib/libdeezercore.h when
    // `make corelib` regenerates it; the engine exports already exist.

    /// Full EQ snapshot: current settings plus the core-owned band frequencies
    /// and preset names, so the UI never hardcodes them.
    struct EQState: Decodable {
        let enabled: Bool
        let mono: Bool
        let preampDb: Double
        let gainsDb: [Double]
        let preset: String
        let bands: [Double]
        let presets: [String]
    }

    /// Current EQ state; nil until the engine is up. The engine owns the values
    /// (persisted in ~/.config/opendeezer/eq.json) — re-read on panel open.
    static func eqState() -> EQState? {
        decode(EQState.self, takeJSON(DZEQJSON()))
    }

    // setEQ sends a partial-update JSON object to DZSetEQJSON. Every key is
    // optional; the engine flips preset to "custom" on manual band edits and
    // debounces persistence itself.
    @discardableResult
    private static func setEQ(_ obj: [String: Any]) -> Bool {
        guard let data = try? JSONSerialization.data(withJSONObject: obj),
              let js = String(data: data, encoding: .utf8) else { return false }
        return withC(js) { DZSetEQJSON($0) } == 1
    }

    static func setEQEnabled(_ on: Bool) { setEQ(["enabled": on]) }
    /// Mono downmix — independent of the EQ enable flag.
    static func setEQMono(_ on: Bool) { setEQ(["mono": on]) }
    /// Applies a named preset (one of EQState.presets); the engine sets all bands.
    @discardableResult
    static func setEQPreset(_ name: String) -> Bool { setEQ(["preset": name]) }
    /// Sets one band's gain (dB, -12..+12); the engine flips preset to "custom".
    static func setEQBand(_ index: Int, gainDb: Double) {
        setEQ(["band": ["index": index, "gainDb": gainDb]])
    }
    /// Output preamp in dB (-12..+12).
    static func setEQPreamp(_ db: Double) { setEQ(["preampDb": db]) }

    // MARK: OpenDeezer Connect (device picker)

    /// Discovers OpenDeezer devices on the LAN (~700ms). Returns [] on none/error.
    /// The engine returns a bare JSON array; decode it directly.
    static func newDeviceScan() -> Int32 { DZNewDeviceScan() }
    static func cancelDeviceScan(_ id: Int32) { DZCancelDeviceScan(id) }
    static func discoverDevices(_ id: Int32, timeoutMS: Int32 = 700) -> [Device] {
        decode([Device].self, takeJSON(DZRunDeviceScan(id, timeoutMS))) ?? []
    }
    /// Routes playback to the device at host:port; true on success. Once connected
    /// the existing transport calls transparently drive the chosen device.
    @discardableResult
    static func connectDevice(_ addr: String) -> Bool {
        withC(addr) { DZConnectDevice($0) } == 1
    }
    /// Returns playback to this computer.
    static func disconnectDevice() { DZDisconnectDevice() }
    /// True while the connected device plays its own queue and takes no songs from
    /// here, as a player in the tailnet does.
    static var connectedOwnMusic: Bool { DZConnectedOwnMusic() == 1 }
    /// Move such a device through its queue. Blocking.
    static func deviceNext() { DZDeviceNext() }
    static func devicePrev() { DZDevicePrev() }
    /// Connected device's host:port ("" when playing on this computer).
    static var connectedDevice: String { takeString(DZConnectedDevice()) }

    // MARK: Tailscale

    /// The settings (shared with the terminal client) and what the environment fixes.
    struct TailnetStatus: Decodable {
        struct Config: Decodable { let provider: String; let peers: [String] }
        let config: Config
        let managed: [String]
        /// Connect lists the players of the tailnet instead of searching the network.
        var on: Bool { config.provider == "system" }
    }
    static func tailnetStatus() -> TailnetStatus? {
        decode(TailnetStatus.self, takeJSON(DZTailnetStatusJSON()))
    }
    /// Saves the choice or the players' addresses, whichever is given; false when an
    /// address is refused.
    static func applyTailnet(on: Bool? = nil, peers: [String]? = nil) -> Bool {
        var settings: [String: Any] = [:]
        if let on { settings["provider"] = on ? "system" : "off" }
        if let peers { settings["peers"] = peers }
        guard let data = try? JSONSerialization.data(withJSONObject: settings),
              let js = String(data: data, encoding: .utf8) else { return false }
        return takeString(withC(js) { DZApplyTailnetConfig($0) }).isEmpty
    }

    // MARK: phone web remote

    struct WebRemoteInfo: Decodable {
        let enabled: Bool
        let connectCode: String?
        let code: String
        let url: String
        let port: Int
    }

    /// Enables (on=true) or disables the LAN web remote server.
    static func setWebRemoteEnabled(_ on: Bool) {
        DZWebRemoteSetEnabled(on ? 1 : 0)
    }

    /// Current web remote state: enabled flag, 6-digit pairing code, URL and port.
    static func webRemoteInfo() -> WebRemoteInfo? {
        decode(WebRemoteInfo.self, takeJSON(DZWebRemoteInfoJSON()))
    }

    /// PNG bytes of a QR code encoding the remote URL; nil when the remote is
    /// disabled or the engine returns nothing. Caller owns nothing — freed here.
    static func webRemoteQRPNG() -> Data? {
        var length: Int32 = 0
        guard let ptr = DZWebRemoteQRPNG(&length), length > 0 else { return nil }
        defer { DZFreeBytes(ptr) }
        return Data(bytes: ptr, count: Int(length))
    }

    // MARK: remote control (control API)

    struct ControlConfig: Decodable {
        let enabled: Bool
        let addr: String
        let token: String
        let lan: Bool
        let running: Bool
    }

    /// Current remote-control (control API) settings, for populating Settings.
    static func controlConfig() -> ControlConfig? {
        decode(ControlConfig.self, takeJSON(DZControlConfigJSON()))
    }

    /// Persists and applies the remote-control settings. addr: "" = localhost
    /// only, ":7654" = LAN (all interfaces), or a full host:port. token: "" = no
    /// token required.
    static func setControlConfig(enabled: Bool, addr: String, token: String) {
        withC2(addr, token) { a, t in DZSetControlConfig(enabled ? 1 : 0, a, t) }
    }

    // MARK: update check

    /// Checks GitHub for a newer OpenDeezer release. Never downloads or installs
    /// anything — just reports whether one exists so the caller can point the
    /// user at the release page. Network failure -> hasUpdate == false.
    static func checkUpdate() -> UpdateInfo? {
        decode(UpdateInfo.self, takeJSON(DZCheckUpdateJSON()))
    }

    // MARK: library files

    // Liked songs and a library backup. format is csv, m3u, or json. An empty
    // name is stored as Liked Songs. The JSON is {"ok":true,"count":n},
    // {"gen":n}, a status object, or {"error":"<code>"}. A non-empty error is
    // a code, so these calls return the raw string instead of decode().
    // `make corelib` regenerates the archive that defines the symbols.

    static func exportLikes(_ listener: String, path: String, format: String) -> String {
        withC2(listener, path) { l, p in
            withC(format) { f in
                withC("") { n in takeString(DZExportLikesForJSON(l, p, f, n)) }
            }
        }
    }

    static func exportBackup(_ listener: String, path: String) -> String {
        withC2(listener, path) { takeString(DZExportBackupForJSON($0, $1)) }
    }

    static func importPreview(path: String) -> String {
        withC(path) { takeString(DZImportPreviewJSON($0)) }
    }

    static func importStatus() -> String { takeString(DZImportStatusJSON()) }

    static func importCommit(title: String, gen: Int64) -> String {
        withC(title) { takeString(DZImportCommitJSON($0, gen)) }
    }

    static func restorePreview(path: String) -> String {
        withC(path) { takeString(DZRestorePreviewJSON($0)) }
    }

    static func restoreStatus() -> String { takeString(DZRestoreStatusJSON()) }

    static func restoreCommit(gen: Int64) -> String {
        takeString(DZRestoreCommitJSON(gen))
    }
}
