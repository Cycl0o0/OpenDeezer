import Foundation
import SwiftUI
import AppKit
import Darwin

// Section is the sidebar selection.
enum Section: Hashable {
    case home, liked, playlists, search, charts, flow, podcasts, history
}

enum RepeatMode: Int {
    case off, all, one

    // Maps the engine's DZGetRepeat string ("off"|"all"|"one") to the mode; any
    // unknown/empty value falls back to .off.
    init(fromEngine s: String) {
        switch s {
        case "all": self = .all
        case "one": self = .one
        default:    self = .off
        }
    }
}

// ListKind marks the shared track-list screen as a downloadable album or
// playlist so the hero can offer a "Download album/playlist" action. nil for
// Liked / Flow / Charts / radio (which aren't a single downloadable entity).
enum ListKind: Equatable { case album, playlist }

@MainActor
final class AppState: ObservableObject {
    @Published var loggedIn = false
    @Published var loginError: String?
    // No-Internet gate: the launch login failed because the network is
    // unreachable (DZLoginErrorKind == 2), NOT because the ARL is bad. When true
    // the whole app is replaced by NoInternetView, which offers a retry. Cleared
    // on a successful login (finishLogin) or when a retry reveals a real auth
    // failure (attemptLogin drops back to LoginGate).
    @Published var noInternet = false
    @Published var busy = false
    @Published var userID = ""
    @Published var account: Account?            // plan + entitlements (DZAccountJSON)
    @Published var replayGain = false           // loudness normalization (engine-owned)
    @Published var sleepMode = 0                 // sleep timer: 0 off · N min · -1 end of track (engine-owned)
    @Published var showCredits = false
    @Published var showSettings = false

    // Update check (GitHub releases) — silent + non-intrusive: checked once in
    // the background on launch (see start()); a small dismissible banner
    // appears only when a newer version exists. `updateCheckStatus` +
    // `checkingUpdate` back the manual "Check for Updates" button in About.
    @Published var updateInfo: UpdateInfo?
    @Published var showUpdateBanner = false
    @Published var updateCheckStatus: String?
    @Published var checkingUpdate = false

    // Embedded Deezer login webview + manual-ARL fallback (LoginGate).
    @Published var showLoginWeb = false
    @Published var manualARL = ""
    private var webLoginAttempted = false  // de-dupes cookie-observer firings

    // Persisted preferences (audio quality, close-to-tray).
    @Published var settings = AppSettings.load()
    private var started = false // guards start() against repeated onAppear

    // OS Now Playing surface + menu-bar tray / background-playback controller.
    let nowPlaying = NowPlayingController()
    let tray = TrayController()

    @Published var section: Section = .home
    @Published var homeData: HomeResponse?       // loaded by loadHome() / DZHomeJSON
    @Published var homeLoading = false
    @Published var tracks: [Track] = []          // browsed track list (play queue is separate)
    @Published var listTitle = L("Liked Songs")
    @Published var listArtwork = ""              // hero artwork (empty => Liked gradient)
    @Published var listIsLiked = true            // hero style: gradient vs artwork
    @Published var listHeroSymbol = "heart.fill" // glyph drawn on the gradient hero
    @Published var listSubtitle = ""
    // When the track-list screen shows a downloadable album/playlist these carry
    // its kind + id so the hero's "Download album/playlist" action targets it.
    // Cleared (nil) for Liked / Flow / Charts / radio.
    @Published var listDownloadKind: ListKind?
    @Published var listDownloadID = ""
    // True only when the open track list is a playlist this listener owns.
    // Removal is offered there and nowhere else. Default false.
    @Published var listPlaylistOwned = false
    @Published var playlists: [Playlist] = []
    @Published var searchTracks: [Track] = []
    @Published var searchAlbums: [Album] = []
    @Published var searchArtists: [ArtistInfo] = []
    @Published var searchPlaylists: [Playlist] = []
    @Published var searchFocusRequest = 0
    @Published var query = ""

    // Liked-track ids — seeded from favorites, toggled locally for the heart UI.
    // (No is-liked query exists; this is a best-effort local mirror.)
    @Published var likedIDs: Set<String> = []

    // Charts (DZChartsJSON): tracks drive the shared hero/track-list, the rest
    // render as rails below.
    @Published var chartAlbums: [Album] = []
    @Published var chartArtists: [ArtistInfo] = []
    @Published var chartPlaylists: [Playlist] = []

    // Add-to-playlist picker (track action).
    @Published var showAddToPlaylist = false
    @Published var addTarget: Track?
    @Published var pickerPlaylists: [Playlist] = []
    @Published var pickerLoading = false

    // Playlist management (create / rename / delete on the Playlists view).
    @Published var showCreatePlaylist = false
    @Published var renameTarget: Playlist?
    @Published var deleteTarget: Playlist?

    // Recently played + listening stats (DZHistoryRecentJSON / DZHistoryStatsJSON).
    @Published var historyEntries: [HistoryEntry] = []
    @Published var historyStats: HistoryStats?
    @Published var historyLoading = false

    // Podcasts browse.
    @Published var podcastQuery = ""
    @Published var podcasts: [Podcast] = []
    @Published var podcastEpisodes: [Episode] = []
    @Published var openedPodcast: Podcast?
    @Published var podcastsLoading = false

    // Audio output devices (Settings).
    @Published var audioDevices: [AudioDevice] = []
    @Published var currentAudioDeviceID = ""

    // OpenDeezer Connect (device picker): discovered devices + connected target.
    @Published var showProfiles = false
    @Published var profiles: [FamilyProfile] = []
    @Published var profilesLoading = false
    // On-demand resume offer. Never started by itself, and never read from resume.json.
    @Published var resumeOffer: SavedSession?
    @Published var noticeTitle: String?
    @Published var noticeBody = ""
    @Published var showDevicePicker = false
    @Published var devices: [Device] = []
    @Published var devicesLoading = false
    @Published var connectedDeviceAddr = ""   // "" => playing on this computer

    // Lyrics sheet (current track's lyrics; synced highlight driven by `tick`).
    @Published var showLyrics = false
    @Published var currentLyrics: Lyrics?     // lyrics for `lyricsTrackID`; nil => none/loading
    @Published var lyricsLoading = false
    private var lyricsCache: [String: Lyrics] = [:]   // per-track-id cache
    private var lyricsTrackID: String?                 // which track currentLyrics belongs to

    // Artist detail sheet (DZArtistProfileJSON).
    @Published var showArtist = false
    @Published var artistProfile: ArtistProfile?
    @Published var artistLoading = false

    // playback
    @Published var current: Track?
    @Published var state: PlayerState = .stopped
    @Published var outputFormat = "" // human label of the current stream format
    @Published var positionMs: Int64 = 0
    @Published var durationMs: Int64 = 0
    @Published var volume: Double = 1
    @Published var shuffle = false
    @Published var repeatMode: RepeatMode = .off
    @Published var playingEpisode = false   // current item is a podcast episode (standalone)
    @Published var isPreview = false        // current track is a 30-second preview (engine truth, polled by tick)

    // Transient download status toast (RootView renders it): the file path on
    // success, an error message on failure, or the in-flight "Downloading…"
    // note. nil hides it. Auto-dismissed by setDownloadStatus.
    @Published var downloadStatus: String?

    // Play queue — playback advances through this, independent of `tracks`
    // (the browsed list), so navigating the library never stops the music.
    // @Published so the Up-Next editor (UpNextView) re-renders on every queue
    // edit / advance; still private — the editor reads it through the accessors
    // below and mutates it only via the queue-edit methods (which keep queueIndex
    // + current correct and re-mirror into the engine).
    @Published private var queue: [Track] = []
    @Published private var queueIndex = 0

    // Up-Next editor sheet + read-only views of the play queue for it.
    @Published var showQueue = false
    var queueTracks: [Track] { queue }
    var currentQueueIndex: Int { queueIndex }

    // Track ids cached for zero-network playback (DZDownloadForOffline). Populated
    // from a successful offline download; drives the "available offline" badge.
    @Published var offlineIDs: Set<String> = []
    @Published var cacheSnapshot: CacheSnapshot?
    // True once the queue has been mirrored into the engine (DZQueueSet). While
    // set, the engine owns auto-advance for natural finishes (DZFinishedCount
    // stops bumping for those) and tick() follows the engine's now-playing track
    // back into queueIndex. Stays false until the first play(_:in:), so an app
    // that never plays keeps the original app-owned advance behavior.
    // Set only once playback has actually started. Opening a list must not become
    // a session: this client mirrors a queue into the engine on play, not on browse,
    // and a quit before the first play does not call DZSessionSave.
    private var hasPlayed = false
    private var queueSynced = false
    private var lastFinished = 0
    private var lastState: PlayerState = .stopped
    private var timer: Timer?
    private var lastEngineTruthID = ""  // engine now-playing id seen last tick (adoption gate)
    private var preloadedID: String?    // track id armed for a gapless/crossfade swap
    // Coalesced volume sender — remote-routed DZSetVolume is a blocking HTTP
    // round-trip, so a slider drag must never queue one call per pixel.
    private var pendingVolume: Double?
    private var volumeSendInFlight = false

    // MARK: login

    // start() runs once on launch. If a saved ARL exists we auto-log-in;
    // otherwise we drop the user on LoginGate to log in with Deezer (or paste an
    // ARL manually). onAppear can fire more than once, hence the `started` guard.
    func start() {
        guard !started else { return }
        started = true
        Self.tightenConfig()
        checkForUpdates() // silent, backgrounded — never blocks startup
        guard let arl = Self.loadARL(), !arl.isEmpty else {
            return // no saved ARL — LoginGate offers the login options
        }
        attemptLogin(arl: arl, persist: false)
    }

    // User tapped "Log in with Deezer": open the embedded Deezer login webview.
    func beginWebLogin() {
        loginError = nil
        webLoginAttempted = false
        showLoginWeb = true
    }

    // Called by the embedded webview when a non-empty arl cookie is captured.
    // De-duped so the cookie observer can fire repeatedly without re-attempting.
    // On success the sheet dismisses into the app; on failure it stays open with
    // the error banner so the user can retry or cancel into manual entry.
    func webLoginCaptured(arl: String) {
        let v = arl.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !v.isEmpty, !webLoginAttempted, !busy else { return }
        webLoginAttempted = true
        attemptLogin(arl: v, persist: true) { ok in
            if ok { self.showLoginWeb = false }
            else { self.webLoginAttempted = false } // allow a fresh capture/retry
        }
    }

    // Manual ARL fallback (paste-the-cookie flow), kept alongside the webview.
    func loginWithManualARL() {
        let v = manualARL.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !v.isEmpty, !busy else { return }
        attemptLogin(arl: v, persist: true)
    }

    // "Retry" on the No-Internet screen: re-run the SAME launch login flow start()
    // used (the saved ARL). On success the app opens; a repeat no-internet keeps
    // the screen; any other failure drops back to LoginGate. If there's no saved
    // ARL to retry with, fall through to the login gate.
    func retryLogin() {
        guard !busy else { return }
        guard let arl = Self.loadARL(), !arl.isEmpty else {
            noInternet = false
            return
        }
        attemptLogin(arl: arl, persist: false)
    }

    // Shared login path: DZInit off the main thread, then wire up the session on
    // success or surface an error. `persist` writes the ARL to the config file the
    // frontend reads at startup so the next launch auto-logs-in.
    private func attemptLogin(arl: String, persist: Bool,
                              completion: ((Bool) -> Void)? = nil) {
        busy = true
        loginError = nil
        Task.detached {
            let ok = Core.initialize(arl: arl)
            // On failure, ask the engine WHY it failed: kind 2 means the network
            // is down (offer a retry) rather than a bad ARL (push re-auth). Only
            // meaningful when ok == false.
            let kind = ok ? 0 : Core.loginErrorKind()
            // Plan/entitlements are populated by login; fetch off the main thread.
            let acct = ok ? Core.account() : nil
            await MainActor.run {
                self.busy = false
                if ok {
                    if persist { Self.saveARL(arl) }
                    self.finishLogin(account: acct)
                } else if kind == 2 {
                    // Network loss, not a bad ARL: show the retriable No-Internet
                    // screen instead of wrongly claiming the ARL expired.
                    self.noInternet = true
                } else {
                    // Genuine auth failure (or other): drop to the login gate with
                    // the error, clearing any No-Internet state left from a retry.
                    self.noInternet = false
                    self.loginError = L("Login failed — invalid or expired ARL.")
                }
                completion?(ok)
            }
        }
    }

    // Post-login wiring shared by auto / web / manual login. Runs on the main
    // actor after a successful DZInit.
    private func finishLogin(account acct: Account?) {
        noInternet = false   // a successful login always clears the No-Internet gate
        userID = Core.userID
        account = acct
        // Free (non-premium) accounts are supported: the engine streams
        // full-length audio at standard quality (128 kbps) for them, so browsing
        // + playback are wired up like for a premium account. Premium-only
        // features (Download, HiFi/HQ) stay gated on isPremium; the "Free
        // account · standard quality (128 kbps)" note explains the quality cap.
        loggedIn = true
        volume = Core.volume
        replayGain = Core.replayGain
        // Apply persisted audio quality + gapless/crossfade, claim the OS Now
        // Playing command handlers, and wire up the tray.
        Core.setQuality(settings.quality)
        Core.setGapless(settings.gapless)
        Core.setCrossfadeMS(settings.crossfadeMS)
        currentAudioDeviceID = Core.currentAudioDevice
        connectedDeviceAddr = Core.connectedDevice
        nowPlaying.registerCommands(app: self)
        tray.closeToTray = settings.closeToTray
        tray.attach(app: self)
        startTimer()
        // A new login must not keep the previous listener's queue on screen.
        isolateListenerUI()
        loadHome()
        refreshResumeOffer()
        refreshOfflineIDs()
        // Seed the truthful heart state from the account's favorites up front, so
        // the like button is accurate on every track — even ones played from
        // Search / Charts / a shared link before the Liked view is ever opened.
        // Off the main thread (it hits the network); toggleLike reconciles later.
        Task.detached {
            let ids = Core.favoriteIDs()
            await MainActor.run { self.likedIDs = Set(ids) }
        }
    }

    static func loadARL() -> String? {
        if let v = ProcessInfo.processInfo.environment["DEEZER_ARL"], !v.isEmpty { return v }
        let home = FileManager.default.homeDirectoryForCurrentUser
        // Prefer the new config dir; fall back to the legacy one.
        for dir in ["opendeezer", "deezertui"] {
            let path = home.appendingPathComponent(".config/\(dir)/arl.txt")
            if let s = (try? String(contentsOf: path, encoding: .utf8))?
                .trimmingCharacters(in: .whitespacesAndNewlines), !s.isEmpty {
                return s
            }
        }
        return nil
    }

    // Persist the ARL to the SAME file loadARL() reads first (~/.config/opendeezer
    // /arl.txt) so the next launch auto-logs-in without the webview. Written
    // atomically via mkstemp (0600 from creation) inside a 0700 directory so the
    // session cookie is never world-readable, even briefly.
    static func saveARL(_ arl: String) {
        let dir = FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent(".config/opendeezer", isDirectory: true)
        try? FileManager.default.createDirectory(
            at: dir, withIntermediateDirectories: true,
            attributes: [.posixPermissions: 0o700]
        )
        tightenConfig()
        var template = Array((dir.path + "/arl.txt.tmp.XXXXXX").utf8CString)
        let fd = template.withUnsafeMutableBufferPointer { ptr -> Int32 in
            guard let base = ptr.baseAddress else { return -1 }
            return mkstemp(base)
        }
        guard fd >= 0 else { return }
        _ = fchmod(fd, mode_t(0o600))
        let payload = Data((arl.trimmingCharacters(in: .whitespacesAndNewlines) + "\n").utf8)
        var ok = true
        payload.withUnsafeBytes { raw in
            guard let base = raw.baseAddress else { return }
            var off = 0
            while off < raw.count {
                let n = write(fd, base.advanced(by: off), raw.count - off)
                if n <= 0 {
                    if n < 0 && errno == EINTR { continue }
                    ok = false
                    break
                }
                off += n
            }
        }
        if ok && fsync(fd) != 0 { ok = false }
        if close(fd) != 0 { ok = false }
        let tmpPath = String(cString: template)
        let destPath = dir.appendingPathComponent("arl.txt").path
        if ok {
            let moved = tmpPath.withCString { src in
                destPath.withCString { dst in rename(src, dst) == 0 }
            }
            if !moved { _ = tmpPath.withCString { unlink($0) } }
        } else {
            _ = tmpPath.withCString { unlink($0) }
        }
        tightenConfig()
    }

    // Owner-only modes for the config directories, credentials, and session files.
    // Lists names only and skips symlinks (lstat). Does not open any credential.
    static func tightenConfig() {
        let home = FileManager.default.homeDirectoryForCurrentUser
        let secrets = ["arl.txt", "control-token.txt", "peer-sessions.json", "history.jsonl", "resume.json"]
        for sub in ["opendeezer", "deezertui"] {
            let dir = home.appendingPathComponent(".config/\(sub)", isDirectory: true)
            guard restrictPath(dir.path, mode: 0o700, isDir: true) else { continue }
            for name in secrets {
                _ = restrictPath(dir.appendingPathComponent(name).path, mode: 0o600, isDir: false)
            }
            let mc = dir.appendingPathComponent("mediacache", isDirectory: true)
            if restrictPath(mc.path, mode: 0o700, isDir: true),
               let mcNames = try? FileManager.default.contentsOfDirectory(atPath: mc.path) {
                for name in mcNames {
                    _ = restrictPath((mc.path as NSString).appendingPathComponent(name), mode: 0o600, isDir: false)
                }
            }
            guard let names = try? FileManager.default.contentsOfDirectory(atPath: dir.path) else { continue }
            for name in names where name.hasPrefix("session-") && name.hasSuffix(".json") {
                _ = restrictPath((dir.path as NSString).appendingPathComponent(name), mode: 0o600, isDir: false)
            }
        }
    }

    @discardableResult
    private static func restrictPath(_ path: String, mode: mode_t, isDir: Bool) -> Bool {
        var st = stat()
        let ok = path.withCString { lstat($0, &st) == 0 }
        guard ok else { return false }
        let wantType: mode_t = isDir ? S_IFDIR : S_IFREG
        guard (st.st_mode & S_IFMT) == wantType else { return false }
        let current = st.st_mode & 0o7777
        let tight = current & mode
        if tight != current {
            path.withCString { _ = chmod($0, tight) }
        }
        return true
    }

    // MARK: update check

    // Checks GitHub for a newer OpenDeezer release off the main thread. Called
    // once, silently, on launch (start()) — a dismissible banner then appears
    // only when a newer version exists. `manual` additionally drives the
    // About "Check for Updates" button, which reports "You're up to date."
    // when there's nothing new. Never downloads or installs anything itself.
    func checkForUpdates(manual: Bool = false) {
        if manual {
            checkingUpdate = true
            updateCheckStatus = nil
        }
        Task.detached {
            let info = Core.checkUpdate()
            await MainActor.run {
                self.checkingUpdate = false
                if let info, info.hasUpdate {
                    self.updateInfo = info
                    self.showUpdateBanner = true
                    if manual { self.updateCheckStatus = Lf("OpenDeezer %@ is available.", info.latest) }
                } else if manual {
                    self.updateCheckStatus = L("You're up to date.")
                }
            }
        }
    }

    // Opens the release page in the user's default browser. Download/install
    // is intentionally out of scope — this just points the user at GitHub.
    func openUpdateURL() {
        guard let info = updateInfo, let url = URL(string: info.url) else { return }
        NSWorkspace.shared.open(url)
    }

    func dismissUpdateBanner() { showUpdateBanner = false }

    // A paid plan that can stream in HiFi/HQ (and download). False for Deezer
    // Free, which streams full-length at standard quality (128 kbps) — gates the
    // Download action and drives the "Free account · standard quality" note.
    var isPremium: Bool { account?.premium ?? false }

    // Sidebar/about label for the signed-in account, e.g. "Jane · Premium".
    var accountLabel: String {
        if let a = account, !a.name.isEmpty {
            return a.offer.isEmpty ? a.name : "\(a.name) · \(a.offer)"
        }
        return userID.isEmpty ? "—" : Lf("user %@", userID)
    }

    // Warns when the chosen quality exceeds the account's entitlement; nil otherwise.
    var qualityEntitlementNote: String? {
        guard let a = account else { return nil }
        let plan = a.offer.isEmpty ? L("plan") : Lf("%@ plan", a.offer)
        if settings.quality >= 2 && !a.canHifi {
            return Lf("Your %@ doesn't include HiFi (FLAC).", plan)
        }
        if settings.quality >= 1 && !a.canHq {
            return Lf("Your %@ doesn't include High (MP3 320).", plan)
        }
        return nil
    }

    // MARK: browse

    // loadHome fetches the Home aggregator (DZHomeJSON) off the main thread.
    // Best-effort: empty sections simply show nothing on the home screen.
    func loadHome() {
        homeLoading = true
        Task.detached {
            let h = Core.home()
            await MainActor.run {
                self.homeData = h
                self.homeLoading = false
            }
        }
    }

    func loadFavorites() {
        listTitle = L("Liked Songs")
        listArtwork = ""
        listIsLiked = true
        listHeroSymbol = "heart.fill"
        listDownloadKind = nil          // Liked isn't a single downloadable entity
        listPlaylistOwned = false
        busy = true
        Task.detached {
            let ts = Core.favorites()
            // Re-seed the heart UI from the authoritative favorite-id set rather
            // than only the displayed rows, so it stays complete (and correct for
            // tracks played elsewhere) after favorites (re)load.
            let ids = Core.favoriteIDs()
            await MainActor.run {
                self.tracks = ts
                self.likedIDs = Set(ids)
                self.busy = false
            }
        }
    }
    func loadPlaylists() {
        tracks = []                  // show the grid, not a stale track list
        busy = true
        Task.detached {
            let ps = Core.playlists()
            await MainActor.run { self.playlists = ps; self.busy = false }
        }
    }
    func openPlaylist(_ p: Playlist, owned: Bool = false) {
        section = .playlists
        listTitle = p.name
        listArtwork = p.artworkUrl
        listIsLiked = false
        listSubtitle = p.owner.isEmpty ? L("Playlist") : Lf("Playlist · %@", p.owner)
        listDownloadKind = .playlist    // enables the hero's "Download playlist"
        listDownloadID = p.id
        // Default is not owned. Callers that know the list is this listener's pass true.
        listPlaylistOwned = owned
        runList { Core.playlistTracks(p.id) }
    }
    // Global charts: tracks drive the shared hero/track-list; albums, artists and
    // playlists render as rails below (see ChartsView).
    func loadCharts() {
        section = .charts
        listTitle = L("Charts")
        listIsLiked = false
        listSubtitle = L("Top worldwide")
        listDownloadKind = nil
        listPlaylistOwned = false
        busy = true
        Task.detached {
            let c = Core.charts()
            await MainActor.run {
                self.tracks = c?.tracks ?? []
                self.chartAlbums = c?.albums ?? []
                self.chartArtists = c?.artists ?? []
                self.chartPlaylists = c?.playlists ?? []
                self.listArtwork = self.tracks.first?.artworkUrl ?? ""
                self.busy = false
            }
        }
    }

    // Flow: load the personalized stream and start playing immediately.
    func loadFlow() {
        section = .flow
        listTitle = "Flow"
        listArtwork = ""
        listIsLiked = true            // gradient hero
        listHeroSymbol = "infinity"
        listSubtitle = ""
        listDownloadKind = nil        // Flow is an endless stream, not downloadable
        listPlaylistOwned = false
        busy = true
        Task.detached {
            let ts = Core.flow()
            await MainActor.run {
                self.tracks = ts
                self.busy = false
                if let first = ts.first {
                    self.applyShuffle(false)
                    self.play(first, in: ts)
                }
            }
        }
    }
    func openAlbum(_ a: Album) {
        // Search renders its own results screen; route to the shared track-list
        // screen so the opened album is actually visible.
        if section == .search { section = .playlists }
        listTitle = a.name
        listArtwork = a.artworkUrl
        listIsLiked = false
        listSubtitle = a.artistLine.isEmpty ? L("Album") : Lf("Album · %@", a.artistLine)
        listDownloadKind = .album       // enables the hero's "Download album"
        listDownloadID = a.id
        listPlaylistOwned = false
        runList { Core.albumTracks(a.id) }
    }

    // MARK: radio (v2.2)

    // Start radio: fetch a track/artist "mix" (same {tracks:[…]} wire shape as
    // Flow) then load + play it through the EXACT Flow code path (surface the
    // mix in the shared track-list screen and play the first track).
    func startTrackRadio(_ track: Track) {
        beginRadio(title: Lf("%@ Radio", track.name), symbol: "dot.radiowaves.left.and.right",
                   fetch: { [id = track.id] in Core.trackMix(id) })
    }
    func startArtistRadio(id: String, name: String) {
        guard !id.isEmpty else { return }
        beginRadio(title: Lf("%@ Radio", name), symbol: "dot.radiowaves.left.and.right",
                   fetch: { Core.artistMix(id) })
    }

    // Shared radio launcher — mirrors loadFlow(): gradient-hero track-list screen
    // that starts playing immediately once the mix loads.
    private func beginRadio(title: String, symbol: String,
                            fetch: @escaping @Sendable () -> [Track]) {
        showArtist = false            // dismiss the artist sheet if it launched this
        section = .flow               // routes to the shared TrackListScreen
        listTitle = title
        listArtwork = ""
        listIsLiked = true            // gradient hero
        listHeroSymbol = symbol
        listSubtitle = ""
        listDownloadKind = nil
        listPlaylistOwned = false
        busy = true
        Task.detached {
            let ts = fetch()
            await MainActor.run {
                self.tracks = ts
                self.busy = false
                if let first = ts.first {
                    self.applyShuffle(false)
                    self.play(first, in: ts)
                }
            }
        }
    }

    // MARK: recently played + stats (v2.2)

    // Load the machine-local listening history (newest first) plus the 30-day
    // stats summary off the main thread; both back the Recently-played screen.
    func loadHistory() {
        section = .history
        listDownloadKind = nil
        listPlaylistOwned = false
        historyLoading = true
        Task.detached {
            let recent = Core.historyRecent(100)
            let stats = Core.historyStats(sinceDays: 30)
            await MainActor.run {
                self.historyEntries = recent
                self.historyStats = stats
                self.historyLoading = false
            }
        }
    }

    // Play a recently-played row. Podcast episodes (kind == "episode") replay
    // through the plain-stream episode path — the encrypted music-track resolver
    // would fail on an episode id — and stay standalone. Music tracks walk a
    // lightweight queue built from the history's track rows (episodes excluded so
    // next/prev never land on one); the engine reports the real duration/format
    // via tick() once playback starts.
    func playHistory(_ entry: HistoryEntry) {
        if entry.isEpisode {
            playHistoryEpisode(entry)
            return
        }
        let list = historyEntries
            .filter { !$0.isEpisode }
            .map { h in
                Track(id: h.trackId, name: h.title, durationMs: 0, artists: [],
                      artistLine: h.artist, albumName: h.album ?? "",
                      artworkUrl: "", explicit: false)
            }
        guard let t = list.first(where: { $0.id == entry.trackId }) else { return }
        play(t, in: list)
    }

    // Replay a podcast-episode history row via the episode play path (mirrors
    // playEpisode(_:), but sourced from a HistoryEntry rather than an Episode).
    private func playHistoryEpisode(_ entry: HistoryEntry) {
        playingEpisode = true
        let t = Track(id: entry.trackId, name: entry.title, durationMs: 0, artists: [],
                      artistLine: entry.artist,
                      albumName: entry.album ?? "", artworkUrl: "", explicit: false)
        current = t
        durationMs = 0
        positionMs = 0
        lastState = .loading
        nowPlaying.update(track: t, state: .loading, positionMs: 0, durationMs: 0)
        let id = entry.trackId
        Task.detached { Core.playEpisode(id, durationMs: 0) }
    }

    // Play a top-track stat row by track id (single-track queue).
    func playTrackStat(_ stat: TrackStat) {
        guard !stat.trackId.isEmpty else { return }
        let t = Track(id: stat.trackId, name: stat.title, durationMs: 0, artists: [],
                      artistLine: stat.artist, albumName: "", artworkUrl: "", explicit: false)
        play(t, in: [t])
    }

    // Play-all / shuffle-all from a hero header.
    func playAll() {
        guard let first = tracks.first else { return }
        applyShuffle(false)
        play(first, in: tracks)
    }
    func shuffleAll() {
        guard !tracks.isEmpty else { return }
        applyShuffle(true)
        play(tracks.randomElement()!, in: tracks)
    }
    func runSearch() {
        let q = query.trimmingCharacters(in: .whitespaces)
        guard !q.isEmpty else { return }
        busy = true
        Task.detached {
            let r = Core.search(q)
            await MainActor.run {
                self.searchTracks = r?.tracks ?? []
                self.searchAlbums = r?.albums ?? []
                self.searchArtists = r?.artists ?? []
                self.searchPlaylists = r?.playlists ?? []
                self.busy = false
            }
        }
    }

    private func runList(_ fetch: @escaping @Sendable () -> [Track]) {
        busy = true
        Task.detached {
            let ts = fetch()
            await MainActor.run { self.tracks = ts; self.busy = false }
        }
    }

    // MARK: lyrics

    // Fetch the current track's lyrics (cached per track id). Called from the
    // lyrics sheet on appear and whenever the playing track changes. A nil
    // result is cached as "no lyrics" so we don't refetch on every tick.
    func loadLyricsIfNeeded() {
        guard let id = current?.id, !id.isEmpty else {
            currentLyrics = nil; lyricsTrackID = nil; lyricsLoading = false
            return
        }
        if lyricsTrackID == id { return }   // already loaded / loading this track
        lyricsTrackID = id
        if let cached = lyricsCache[id] {
            currentLyrics = cached
            return
        }
        currentLyrics = nil
        lyricsLoading = true
        Task.detached {
            let ly = Core.lyrics(id)
            await MainActor.run {
                self.lyricsLoading = false
                // Ignore a stale fetch if the track changed meanwhile.
                guard self.lyricsTrackID == id else { return }
                if let ly { self.lyricsCache[id] = ly }
                self.currentLyrics = ly
            }
        }
    }

    // MARK: artist

    func openArtist(_ id: String) {
        guard !id.isEmpty else { return }
        showArtist = true
        artistProfile = nil
        artistLoading = true
        Task.detached {
            let p = Core.artistProfile(id)
            await MainActor.run {
                self.artistLoading = false
                self.artistProfile = p
            }
        }
    }

    // Open the artist of the now-playing track (first credited artist).
    func openArtistForCurrent() {
        guard let id = current?.artists.first?.id else { return }
        openArtist(id)
    }

    // Navigate from the artist sheet into an album, surfacing it in the main
    // detail column (reuses the existing album-tracks path).
    func openAlbumFromArtist(_ a: Album) {
        showArtist = false
        if section == .search { section = .playlists }  // ensure the track list shows
        openAlbum(a)
    }

    // Open an album from the Charts rails. Route to the shared track-list screen
    // (the charts screen itself only renders chart data).
    func openAlbumFromChart(_ a: Album) {
        section = .playlists
        openAlbum(a)
    }

    // MARK: likes

    func isLiked(_ track: Track) -> Bool { likedIDs.contains(track.id) }
    var isCurrentLiked: Bool {
        guard let c = current, !playingEpisode else { return false }
        return likedIDs.contains(c.id)
    }

    // Like/unlike with optimistic local state, reconciled against the engine:
    // flip the heart immediately, then revert if the add/remove call fails so the
    // UI never claims a like the account doesn't actually have.
    func toggleLike(_ track: Track) {
        let id = track.id
        let wasLiked = likedIDs.contains(id)
        if wasLiked { likedIDs.remove(id) } else { likedIDs.insert(id) }
        Task.detached {
            let ok = wasLiked ? Core.removeFavorite(id) : Core.addFavorite(id)
            if !ok {
                await MainActor.run {
                    if wasLiked { self.likedIDs.insert(id) } else { self.likedIDs.remove(id) }
                }
            }
        }
    }
    func toggleLikeCurrent() {
        guard let c = current, !playingEpisode else { return }
        toggleLike(c)
    }

    // MARK: downloads

    // Result of DZDownloadTrack — {"path":"..."} on success, {"error":"..."} else.
    private struct DownloadResult: Decodable {
        let path: String?
        let error: String?
    }

    // Download a track to the shared download folder off the main thread, then
    // surface a transient status toast with the result. Premium-only: free
    // accounts can browse/play (standard 128 kbps) but can't download, so guard
    // here as well as disabling the menu item.
    func download(_ track: Track) {
        guard isPremium else {
            setDownloadStatus(L("Requires a paid Deezer plan"))
            return
        }
        let id = track.id
        let name = track.name
        setDownloadStatus(Lf("Downloading “%@”…", name), autoDismiss: false)
        Task.detached {
            let js = Core.download(id, to: "")
            let res = try? JSONDecoder().decode(DownloadResult.self, from: Data(js.utf8))
            await MainActor.run {
                if let path = res?.path, !path.isEmpty {
                    self.setDownloadStatus(Lf("Saved “%@”", name))
                } else {
                    self.setDownloadStatus(res?.error ?? L("Download failed."))
                }
            }
        }
    }

    // Download every track of the album/playlist currently shown in the
    // track-list screen (listDownloadKind/listDownloadID). Blocking + premium-
    // only like the single-track download, so it runs on a background queue and
    // surfaces the batch {saved,failed,error} summary as a toast.
    func downloadCurrentList() {
        guard let kind = listDownloadKind, !listDownloadID.isEmpty else { return }
        guard isPremium else {
            setDownloadStatus(L("Requires a paid Deezer plan"))
            return
        }
        let id = listDownloadID
        setDownloadStatus(Lf("Downloading “%@”…", listTitle), autoDismiss: false)
        Task.detached {
            let js = kind == .album ? Core.downloadAlbum(id) : Core.downloadPlaylist(id)
            let res = try? JSONDecoder().decode(BatchDownloadResult.self, from: Data(js.utf8))
            await MainActor.run {
                guard let res else { self.setDownloadStatus(L("Download failed.")); return }
                if res.saved == 0, let err = res.error, !err.isEmpty {
                    self.setDownloadStatus(err)
                } else if res.failed > 0 {
                    self.setDownloadStatus(Lf("Saved %1$d, %2$d failed", res.saved, res.failed))
                } else {
                    self.setDownloadStatus(Lp("Saved %d tracks", res.saved))
                }
            }
        }
    }

    // MARK: offline download (cache-for-offline)

    // Result of DZDownloadForOffline — {"status":...,"key":...} or {"error":...}.
    private struct OfflineResult: Decodable {
        let status: String?
        let key: String?
        let error: String?
    }

    // True when `track` is cached for zero-network playback.
    func isOffline(_ track: Track) -> Bool { offlineIDs.contains(track.id) }

    // Cache a track's ciphertext for offline (zero-network) playback via
    // DZDownloadForOffline, off the main thread, with a status toast. Premium-only
    // + gated exactly like download(_:). On success (freshly "downloaded" or
    // already "cached") the id joins offlineIDs, lighting the "available offline"
    // badge on its rows.
    func downloadForOffline(_ track: Track) {
        guard isPremium else {
            setDownloadStatus(L("Requires a paid Deezer plan"))
            return
        }
        let name = track.name
        if offlineIDs.contains(track.id) {
            setDownloadStatus(Lf("“%@” is available offline", name))
            return
        }
        let id = track.id
        setDownloadStatus(Lf("Saving “%@” for offline…", name), autoDismiss: false)
        Task.detached {
            let js = Core.downloadForOffline(id)
            let res = try? JSONDecoder().decode(OfflineResult.self, from: Data(js.utf8))
            await MainActor.run {
                if let status = res?.status, status == "downloaded" || status == "cached" {
                    self.offlineIDs.insert(id)
                    self.setDownloadStatus(Lf("“%@” available offline", name))
                } else {
                    self.setDownloadStatus(res?.error ?? L("Offline download failed."))
                }
            }
        }
    }

    // Guards against a stale auto-dismiss clearing a newer message.
    private var downloadStatusToken = 0

    // Show the download toast. autoDismiss (default) clears it after a few
    // seconds; the in-flight "Downloading…" note passes false so it stays up
    // until the result replaces it.
    func setDownloadStatus(_ msg: String?, autoDismiss: Bool = true) {
        downloadStatus = msg
        downloadStatusToken += 1
        guard autoDismiss, msg != nil else { return }
        let token = downloadStatusToken
        Task { @MainActor in
            try? await Task.sleep(nanoseconds: 4_000_000_000)
            if self.downloadStatusToken == token { self.downloadStatus = nil }
        }
    }

    func dismissDownloadStatus() { setDownloadStatus(nil) }

    // MARK: add-to-playlist

    func beginAddToPlaylist(_ track: Track) {
        addTarget = track
        pickerPlaylists = []
        pickerLoading = true
        showAddToPlaylist = true
        Task.detached {
            let ps = Core.playlists()
            await MainActor.run {
                self.pickerPlaylists = ps
                self.pickerLoading = false
            }
        }
    }
    func addTargetTrack(toPlaylist playlistID: String) {
        guard let t = addTarget else { return }
        let tid = t.id
        showAddToPlaylist = false
        addTarget = nil
        Task.detached { Core.addToPlaylist(playlistID, tid) }
    }
    func createPlaylistAndAddTarget(title: String) {
        let name = title.trimmingCharacters(in: .whitespaces)
        guard !name.isEmpty, let t = addTarget else { return }
        let tid = t.id
        showAddToPlaylist = false
        addTarget = nil
        Task.detached {
            if let pid = Core.createPlaylist(name) { Core.addToPlaylist(pid, tid) }
        }
    }

    // MARK: playlist management

    func beginRename(_ p: Playlist) { renameTarget = p }

    func createPlaylist(title: String) {
        let name = title.trimmingCharacters(in: .whitespaces)
        guard !name.isEmpty else { return }
        busy = true
        Task.detached {
            _ = Core.createPlaylist(name)
            let ps = Core.playlists()
            await MainActor.run { self.playlists = ps; self.busy = false }
        }
    }
    func renamePlaylist(_ p: Playlist, to title: String) {
        let name = title.trimmingCharacters(in: .whitespaces)
        guard !name.isEmpty else { return }
        let id = p.id
        Task.detached {
            Core.renamePlaylist(id, name)
            let ps = Core.playlists()
            await MainActor.run { self.playlists = ps }
        }
    }
    func deletePlaylist(_ p: Playlist) {
        let id = p.id
        Task.detached {
            Core.deletePlaylist(id)
            let ps = Core.playlists()
            await MainActor.run { self.playlists = ps }
        }
    }

    // MARK: podcasts

    func runPodcastSearch() {
        let q = podcastQuery.trimmingCharacters(in: .whitespaces)
        guard !q.isEmpty else { return }
        openedPodcast = nil
        podcastEpisodes = []
        podcastsLoading = true
        Task.detached {
            let ps = Core.searchPodcasts(q)
            await MainActor.run {
                self.podcasts = ps
                self.podcastsLoading = false
            }
        }
    }
    func openPodcast(_ p: Podcast) {
        openedPodcast = p
        podcastEpisodes = []
        podcastsLoading = true
        Task.detached {
            let eps = Core.podcastEpisodes(p.id)
            await MainActor.run {
                self.podcastEpisodes = eps
                self.podcastsLoading = false
            }
        }
    }
    func closePodcast() { openedPodcast = nil; podcastEpisodes = [] }

    // Play a podcast episode via the plain-stream path. Episodes are standalone
    // (not part of the music queue), so the finished-count handler stops rather
    // than advancing into `tracks`.
    func playEpisode(_ e: Episode) {
        playingEpisode = true
        let t = Track(id: e.id, name: e.title, durationMs: e.durationMs,
                      artists: [], artistLine: openedPodcast?.name ?? L("Podcast"),
                      albumName: openedPodcast?.name ?? "", artworkUrl: e.artworkUrl,
                      explicit: false)
        current = t
        durationMs = e.durationMs
        positionMs = 0
        lastState = .loading
        nowPlaying.update(track: t, state: .loading, positionMs: 0, durationMs: e.durationMs)
        let id = e.id, dur = e.durationMs
        Task.detached { Core.playEpisode(id, durationMs: dur) }
    }

    // MARK: audio output devices

    func loadAudioDevices() {
        Task.detached {
            let devs = Core.audioDevices()
            let cur = Core.currentAudioDevice
            await MainActor.run {
                self.audioDevices = devs
                self.currentAudioDeviceID = cur
            }
        }
    }
    func setAudioDevice(_ id: String) {
        currentAudioDeviceID = id
        Task.detached { Core.setAudioDevice(id) }
    }

    // MARK: OpenDeezer Connect (device picker)

    var isConnectedRemote: Bool { !connectedDeviceAddr.isEmpty }
    var connectedDeviceName: String {
        devices.first(where: { $0.addr == connectedDeviceAddr })?.name ?? connectedDeviceAddr
    }

    // Run a LAN discovery probe and refresh the connected-device state.
    func discoverDevices() {
        devices = []
        devicesLoading = true
        Task.detached {
            let ds = Core.discoverDevices()
            let cur = Core.connectedDevice
            await MainActor.run {
                self.devices = ds
                self.connectedDeviceAddr = cur
                self.devicesLoading = false
            }
        }
    }
    // Route playback to a device; the existing transport then drives it remotely.
    func connectDevice(_ d: Device) {
        let addr = d.addr
        Task.detached {
            let ok = Core.connectDevice(addr)
            let needsPair = !ok && Core.connectNeedsPairing()
            let cur = Core.connectedDevice
            await MainActor.run {
                if ok {
                    self.connectedDeviceAddr = cur
                } else if needsPair {
                    self.showNotice(
                        L("Pairing required"),
                        L("This device requires pairing. This computer cannot enter a pairing code."))
                }
                self.showDevicePicker = false
            }
        }
    }
    // Return playback to this computer.
    func disconnectDevice() {
        connectedDeviceAddr = ""
        showDevicePicker = false
        Task.detached { Core.disconnectDevice() }
    }

    func showNotice(_ title: String, _ body: String) {
        noticeTitle = title
        noticeBody = body
    }

    // Quit, hide-to-tray, and terminate. A browse that never played does not write.
    func saveSessionIfPlayed() {
        guard loggedIn, hasPlayed else { return }
        _ = Core.sessionSave()
    }

    func refreshResumeOffer() {
        Task.detached {
            let offer = Core.sessionJSON()
            await MainActor.run { self.resumeOffer = offer }
        }
    }

    func resumeSavedSession() {
        guard !busy else { return }
        busy = true
        Task.detached {
            let ok = Core.sessionResume()
            let snap = ok ? Core.queueJSON() : nil
            await MainActor.run {
                self.busy = false
                guard ok, let snap, !snap.tracks.isEmpty else {
                    self.showNotice(L("Couldn't resume"),
                                    L("The saved session couldn't be started."))
                    return
                }
                self.adoptResumedQueue(snap)
            }
        }
    }

    private func adoptResumedQueue(_ snap: Core.QueueSnapshot) {
        queue = snap.tracks
        queueIndex = min(max(snap.index, 0), max(snap.tracks.count - 1, 0))
        queueSynced = true
        hasPlayed = true
        if queueIndex < queue.count {
            current = queue[queueIndex]
            durationMs = current?.durationMs ?? 0
        }
        positionMs = resumeOffer?.positionMs ?? 0
        resumeOffer = nil
    }

    func loadProfiles() {
        profilesLoading = true
        showProfiles = true
        Task.detached {
            let ps = Core.profiles()
            await MainActor.run {
                self.profiles = ps
                self.profilesLoading = false
            }
        }
    }

    func switchProfile(_ id: String) {
        guard !busy, !id.isEmpty else { return }
        busy = true
        let played = hasPlayed
        Task.detached {
            if played { _ = Core.sessionSave() }
            let code = Core.switchProfile(id)
            let newUID = code != 0 ? Core.userID : ""
            let newAcct = code != 0 ? Core.account() : nil
            let offer = code != 0 ? Core.sessionJSON() : nil
            let cache = code != 0 ? Core.cacheJSON() : nil
            await MainActor.run {
                self.busy = false
                if code == 0 {
                    self.showNotice(
                        L("Couldn't switch profile"),
                        L("Deezer didn't let OpenDeezer open this profile. Check your connection and try again."))
                    return
                }
                self.isolateListenerUI()
                self.userID = newUID
                self.account = newAcct
                self.resumeOffer = offer
                self.applyCache(cache)
                self.showProfiles = false
                self.section = .home
                self.loadHome()
                Task.detached {
                    let ids = Core.favoriteIDs()
                    await MainActor.run { self.likedIDs = Set(ids) }
                }
                if code == 2 {
                    self.showNotice(
                        L("Profile not saved"),
                        L("You're now on this profile, but OpenDeezer couldn't save the choice. The next launch will open your previous profile."))
                }
            }
        }
    }

    func removeFromOpenPlaylist(_ track: Track) {
        guard listPlaylistOwned, listDownloadKind == .playlist, !listDownloadID.isEmpty else { return }
        let pid = listDownloadID
        let tid = track.id
        Task.detached {
            let ok = Core.removeFromPlaylist(pid, tid)
            await MainActor.run {
                guard ok else {
                    self.showNotice(L("Couldn't remove"), L("The track stayed in the playlist."))
                    return
                }
                self.tracks.removeAll { $0.id == tid }
            }
        }
    }

    func refreshOfflineIDs() {
        Task.detached {
            let cache = Core.cacheJSON()
            await MainActor.run { self.applyCache(cache) }
        }
    }

    func removeCached(_ id: String) {
        Task.detached {
            _ = Core.cacheRemove(id)
            let cache = Core.cacheJSON()
            await MainActor.run { self.applyCache(cache) }
        }
    }

    func clearCache() {
        Task.detached {
            _ = Core.cacheClear()
            let cache = Core.cacheJSON()
            await MainActor.run { self.applyCache(cache) }
        }
    }

    private func applyCache(_ cache: CacheSnapshot?) {
        cacheSnapshot = cache
        offlineIDs = Set(cache?.tracks.map(\.id) ?? [])
    }

    // Drop the previous listener's visible queue, likes, and resume. Does not
    // push that queue into the engine, and does not touch resume.json.
    private func isolateListenerUI() {
        queue = []
        queueIndex = 0
        queueSynced = false
        hasPlayed = false
        current = nil
        state = .stopped
        positionMs = 0
        durationMs = 0
        playingEpisode = false
        tracks = []
        likedIDs = []
        playlists = []
        homeData = nil
        resumeOffer = nil
        offlineIDs = []
        cacheSnapshot = nil
        listPlaylistOwned = false
        listDownloadKind = nil
        listDownloadID = ""
    }

    // MARK: gapless / crossfade (persisted + applied to the engine)

    func setGapless(_ on: Bool) {
        settings.gapless = on
        Core.setGapless(on)
        settings.save()
    }
    func setCrossfadeMS(_ ms: Int) {
        settings.crossfadeMS = ms
        Core.setCrossfadeMS(ms)
        settings.save()
    }

    // MARK: sleep timer (engine-owned timing; sleepMode mirrors the armed choice)

    // Arm or replace the sleep timer. mode: 0 = off, N > 0 = pause (with a
    // fade-out) after N minutes, -1 = pause when the current track ends. The
    // engine owns the countdown; tick() clears sleepMode once it fires.
    func setSleepMode(_ mode: Int) {
        sleepMode = mode
        if mode < 0 {
            Core.setSleepTimer(minutes: 0, endOfTrack: true)
        } else {
            Core.setSleepTimer(minutes: mode, endOfTrack: false)
        }
    }

    // True when the engine performs a seamless swap (gapless or crossfade);
    // gates next-track preloading and the no-replay UI advance.
    private var seamless: Bool { settings.gapless || settings.crossfadeMS > 0 }

    // MARK: playback

    // `index`, when given, is the tapped row's position — used verbatim so a
    // duplicate track (the same id appearing more than once in `list`) starts
    // from the row the user actually clicked, not firstIndex's first match.
    func play(_ track: Track, in list: [Track], at index: Int? = nil) {
        queue = list
        if let index, index >= 0, index < list.count {
            queueIndex = index
        } else {
            queueIndex = list.firstIndex(of: track) ?? 0
        }
        syncQueueToEngine()   // queue (re)built — mirror the whole queue + cursor
        playCurrent()
    }

    // MARK: engine queue sync (v2.2)

    // Mirror the local play queue + cursor into the engine so remote /status
    // shows the real queue, /next + /prev walk it, and the engine's gapless
    // promote path tracks it. Additive: encoding failures / not-ready simply
    // leave the engine queue untouched. Runs off the main thread (DZQueueSet is
    // a blocking call when routed to a remote device).
    private func syncQueueToEngine() {
        let q = queue
        let i = queueIndex
        queueSynced = true
        Task.detached {
            Core.queueSet(q)
            Core.queueSetIndex(i)
        }
    }

    // Move only the engine cursor after an app-driven index change (next / prev /
    // seamless advance). No-op until the queue has been mirrored at least once.
    private func syncQueueIndexToEngine() {
        guard queueSynced else { return }
        let i = queueIndex
        Task.detached { Core.queueSetIndex(i) }
    }

    private func playCurrent() {
        guard queueIndex >= 0, queueIndex < queue.count else { return }
        hasPlayed = true
        playingEpisode = false
        let t = queue[queueIndex]
        current = t
        durationMs = t.durationMs
        positionMs = 0
        lastState = .loading
        // Push the new track to the OS Now Playing surface immediately.
        nowPlaying.update(track: t, state: .loading, positionMs: 0, durationMs: t.durationMs)
        // Preload the deterministic next track so the engine can swap seamlessly.
        // (DZPlay discards any previously armed preload before this one lands.)
        let next = nextTrackForPreload()
        preloadedID = next?.id
        Task.detached {
            Core.play(t.id, durationMs: t.durationMs)
            if let n = next { Core.preload(n.id, durationMs: n.durationMs) }
        }
    }

    // The next index the queue will advance to deterministically (nil if none, or
    // when shuffle / repeat-one make it non-deterministic).
    private func deterministicNextIndex() -> Int? {
        guard !queue.isEmpty, !shuffle, repeatMode != .one else { return nil }
        if queueIndex + 1 < queue.count { return queueIndex + 1 }
        if repeatMode == .all { return 0 }
        return nil
    }

    // The track to preload for a seamless transition, or nil when not applicable.
    // Never preload while routed to a remote device: the remote streams its own
    // audio, and a local preload would download a duplicate stream for nothing.
    private func nextTrackForPreload() -> Track? {
        guard seamless, !playingEpisode, !isConnectedRemote,
              let n = deterministicNextIndex() else { return nil }
        return queue[n]
    }

    // A shuffle/repeat change can invalidate an armed linear-next preload:
    // re-arm with the new deterministic next when there is one, otherwise
    // discard the stale preload (DZClearPreload) so the boundary can never
    // swap into a track the queue won't play.
    private func reconcilePreload() {
        guard seamless, !playingEpisode, !isConnectedRemote, state != .stopped else { return }
        if let w = nextTrackForPreload() {
            guard w.id != preloadedID else { return }
            preloadedID = w.id
            Task.detached { Core.preload(w.id, durationMs: w.durationMs) }
        } else if preloadedID != nil {
            preloadedID = nil
            Task.detached { Core.clearPreload() }
        }
    }

    // Transport calls are a blocking HTTP round-trip (up to the control client's
    // timeout) when routed to a remote device — keep them off the main thread
    // and update the UI optimistically; tick() reconciles against engine truth.
    func togglePause() {
        if state == .playing { state = .paused }
        else if state == .paused { state = .playing }
        Task.detached { Core.togglePause() }
    }

    func next() {
        guard !queue.isEmpty else { return }
        if shuffle && queue.count > 1 {
            var n = queueIndex
            while n == queueIndex { n = Int.random(in: 0..<queue.count) }
            queueIndex = n
        } else if queueIndex + 1 < queue.count {
            queueIndex += 1
        } else if repeatMode == .all {
            queueIndex = 0
        } else { return }
        syncQueueIndexToEngine()
        playCurrent()
    }

    func prev() {
        guard !queue.isEmpty else { return }
        if queueIndex > 0 { queueIndex -= 1 }
        syncQueueIndexToEngine()
        playCurrent()
    }

    // MARK: queue editing (Up-Next editor)

    // Every edit mutates the app-owned play queue (the list playback actually
    // walks) and re-mirrors it into the engine via syncQueueToEngine — matching
    // how AppState already manages the queue (DZQueueSet + DZQueueSetIndex). One
    // source of truth, so what's audible and what the editor shows never diverge.

    // Tap-to-jump: start the queue row at `i`.
    func jumpToQueueIndex(_ i: Int) {
        guard i >= 0, i < queue.count else { return }
        queueIndex = i
        syncQueueIndexToEngine()
        playCurrent()
    }

    // Remove the queue row at `i`. The currently-playing row is never removed (the
    // audio would outlive the queue) — the editor hides remove on it, and this
    // guards it too.
    func removeFromQueue(at i: Int) {
        guard i >= 0, i < queue.count, i != queueIndex else { return }
        queue.remove(at: i)
        if i < queueIndex { queueIndex -= 1 }
        syncQueueToEngine()
        reconcilePreload()
    }

    // Drag-to-reorder. Keep the cursor on the same audible track by following its
    // id across the move, so playback and Next/Prev stay correct.
    func moveQueue(from source: IndexSet, to destination: Int) {
        let curID = (queueIndex >= 0 && queueIndex < queue.count) ? queue[queueIndex].id : nil
        queue.move(fromOffsets: source, toOffset: destination)
        if let curID, let idx = queue.firstIndex(where: { $0.id == curID }) {
            queueIndex = idx
        }
        syncQueueToEngine()
        reconcilePreload()
    }

    // "Play next": splice `track` in right after the playing row. With nothing
    // queued yet, just start it.
    func playNext(_ track: Track) {
        guard !queue.isEmpty else { play(track, in: [track]); return }
        queue.insert(track, at: min(queueIndex + 1, queue.count))
        syncQueueToEngine()
        reconcilePreload()
    }

    // "Add to queue": append `track` to the end (or start it if the queue's empty).
    func addToQueue(_ track: Track) {
        guard !queue.isEmpty else { play(track, in: [track]); return }
        queue.append(track)
        syncQueueToEngine()
        reconcilePreload()
    }

    // "Clear": drop everything but the currently-playing track so playback keeps
    // going with an empty up-next. Empties the queue outright when nothing plays.
    func clearQueue() {
        if queueIndex >= 0, queueIndex < queue.count {
            queue = [queue[queueIndex]]
            queueIndex = 0
        } else {
            queue = []
            queueIndex = 0
        }
        syncQueueToEngine()
        reconcilePreload()
    }

    func setVolume(_ v: Double) {
        volume = v
        pendingVolume = v
        flushVolume()
    }

    // Sends at most one volume call at a time, always ending on the latest value.
    private func flushVolume() {
        guard !volumeSendInFlight, let v = pendingVolume else { return }
        pendingVolume = nil
        volumeSendInFlight = true
        Task.detached {
            Core.setVolume(v)
            await MainActor.run {
                self.volumeSendInFlight = false
                self.flushVolume()
            }
        }
    }

    func seek(toFraction f: Double) {
        seek(toMs: Int64(max(0, min(1, f)) * Double(durationMs)))
    }

    // seek(toMs:) is the absolute-position seek used by the scrubber and by the
    // OS "change playback position" remote command.
    func seek(toMs ms: Int64) {
        let clamped = max(0, min(ms, durationMs))
        positionMs = clamped          // optimistic; the timer reconciles
        Task.detached { Core.seek(clamped) }
        nowPlaying.updatePlayback(state: state, positionMs: clamped, durationMs: durationMs)
    }

    // MARK: settings

    func setQuality(_ level: Int) {
        settings.quality = level
        Core.setQuality(level)
        settings.save()
    }

    func setCloseToTray(_ on: Bool) {
        settings.closeToTray = on
        tray.closeToTray = on
        settings.save()
    }

    // ReplayGain is owned by the engine (no persisted setting); mirror its state.
    func setReplayGain(_ on: Bool) {
        replayGain = on
        Core.setReplayGain(on)
    }

    // Transport shuffle toggle: send the command and let tick() reconcile
    // `shuffle` from Core.getShuffle. Intentionally does NOT set `shuffle` here —
    // the engine is the source of truth, so a mode changed locally (another
    // client) or on the connected remote always shows correctly, even while
    // casting. (reconcilePreload runs in tick when the reconciled value changes.)
    func setShuffle(_ on: Bool) {
        Task.detached { Core.setShuffle(on) }
    }

    // Advance the repeat cycle (off → all → one → off). Like setShuffle this only
    // sends the command; tick() reconciles `repeatMode` from Core.getRepeat so
    // local and remote changes both show the truth.
    func cycleRepeat() {
        let mode = (repeatMode.rawValue + 1) % 3
        Task.detached { Core.setRepeat(mode) }
    }

    // Set shuffle locally AND forward it to the engine (the truth tick()
    // reconciles from), for compound actions like Shuffle-all / Play-all / Flow
    // where the mode is intrinsic to the action — so the next poll can't revert
    // it. The transport toggle above stays command-only by contrast.
    private func applyShuffle(_ on: Bool) {
        shuffle = on
        Task.detached { Core.setShuffle(on) }
    }

    // MARK: polling

    private func startTimer() {
        // Idempotent: finishLogin() runs on every successful login, including a
        // "Switch account" re-login, so drop any existing timer before scheduling
        // a new one — otherwise each re-login stacks another live 0.4s timer.
        timer?.invalidate()
        lastFinished = Core.finishedCount
        timer = Timer.scheduledTimer(withTimeInterval: 0.4, repeats: true) { [weak self] _ in
            Task { @MainActor in self?.tick() }
        }
    }

    private func tick() {
        let s = Core.state
        positionMs = Core.positionMs
        durationMs = Core.durationMs
        // Only re-publish to the OS when the playback state actually changes —
        // the system extrapolates elapsed time from the rate between pushes.
        if s != lastState {
            lastState = s
            nowPlaying.updatePlayback(state: s, positionMs: positionMs, durationMs: durationMs)
        }
        state = s
        outputFormat = Core.format
        isPreview = Core.isPreview()
        // Mirror volume changed externally (phone remote / control API / remote
        // device) while no local send is pending, so the slider tracks reality
        // and the next local nudge can't snap audio to a stale value.
        if pendingVolume == nil && !volumeSendInFlight {
            let v = Core.volume
            if abs(v - volume) > 0.001 { volume = v }
        }
        // Repeat / shuffle truth (B1): the engine owns the real mode — changed
        // here, by another local client (phone remote / control API), or on the
        // connected remote device — so drive the displayed controls from
        // Core.getShuffle / Core.getRepeat. A change can also invalidate an armed
        // next-track preload, so reconcile it.
        let engShuffle = Core.getShuffle()
        if engShuffle != shuffle {
            shuffle = engShuffle
            reconcilePreload()
        }
        let engRepeat = RepeatMode(fromEngine: Core.getRepeat())
        if engRepeat != repeatMode {
            repeatMode = engRepeat
            reconcilePreload()
        }
        // Casting truth: another client (or a dropped remote) can change the
        // routed device out from under us, so mirror the engine's connected
        // device each tick — this drives the "Playing on <device>" chip and keeps
        // the Connect button's active state honest.
        let dev = Core.connectedDevice
        if dev != connectedDeviceAddr { connectedDeviceAddr = dev }
        // Engine-truth now-playing sync. DZNowPlayingJSON reports the track the
        // engine is ACTUALLY playing — started here via the control API, or, when
        // routed through OpenDeezer Connect, the REMOTE device's current track.
        // Adopt it only when the engine's truth itself CHANGED to a track other
        // than what's shown: the engine never updates its current track on a
        // seamless gapless/crossfade swap, and a just-clicked track's DZPlay may
        // not have landed yet — in both cases the unchanged engine id is stale
        // and the local queue is authoritative. Keep the last display when it
        // reports nothing (nil).
        let np = Core.nowPlaying()
        let npID = np?.id ?? ""
        if let np, npID != lastEngineTruthID, npID != current?.id {
            current = np
            durationMs = np.durationMs
            lastState = s
            nowPlaying.update(track: np, state: s, positionMs: positionMs, durationMs: np.durationMs)
            // Queue-sync follow: once the queue is mirrored, the engine owns
            // auto-advance for natural finishes (DZFinishedCount won't bump for
            // them). When it advances — a natural finish, gapless promote, or a
            // remote next/prev — realign our cursor to the engine's now-playing
            // track so Next/Prev + preload stay correct without the app also
            // advancing. Keyed off the now-playing id (not the raw cursor) so it
            // never fights an app-driven advance already reflected in `current`.
            if queueSynced, !playingEpisode,
               let idx = queue.firstIndex(where: { $0.id == npID }) {
                queueIndex = idx
                reconcilePreload()
            }
        }
        lastEngineTruthID = npID
        let f = Core.finishedCount
        if f != lastFinished {
            lastFinished = f
            handleAdvance()
        }
        // Clear the sleep-timer mirror once the engine's timer has fired (it
        // pauses and disarms itself) so the Settings picker doesn't show a stale
        // arm. Cheap: the `sleepMode != 0` guard short-circuits when it's off.
        if sleepMode != 0 && !Core.sleepActive() && !Core.sleepEndOfTrack() {
            sleepMode = 0
        }
    }

    // Decide what to do when the engine reports a track finished.
    private func handleAdvance() {
        // Episodes are standalone: stop at the end rather than entering the queue.
        if playingEpisode { return }
        if repeatMode == .one { playCurrent(); return }
        // If a seamless transition was armed and the engine is STILL playing, it
        // already swapped to the preloaded next track. Advance the UI's queue
        // pointer WITHOUT re-issuing DZPlay, refresh now-playing, and preload the
        // new next. Otherwise fall back to an explicit play of the next track.
        if seamless, let n = deterministicNextIndex(), Core.state == .playing {
            queueIndex = n
            syncQueueIndexToEngine()
            let t = queue[queueIndex]
            current = t
            durationMs = t.durationMs
            positionMs = 0
            lastState = .playing
            nowPlaying.update(track: t, state: .playing, positionMs: 0, durationMs: t.durationMs)
            let next = nextTrackForPreload()
            preloadedID = next?.id
            if let next {
                Task.detached { Core.preload(next.id, durationMs: next.durationMs) }
            }
        } else {
            next()
        }
    }
}
