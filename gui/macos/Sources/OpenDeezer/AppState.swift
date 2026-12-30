import Foundation
import SwiftUI
import AppKit
import Darwin

// Section is the sidebar selection.
enum Section: Hashable {
    case home, liked, playlists, search, charts, explore, flow, podcasts, history, savedLists, downloads

    var title: String {
        switch self {
        case .home: L("Home")
        case .liked: L("Liked Songs")
        case .playlists: L("Playlists")
        case .search: L("Search")
        case .charts: L("Charts")
        case .explore: L("Explore")
        case .flow: "Flow"
        case .podcasts: L("Podcasts")
        case .history: L("Recently played")
        case .savedLists: L("Offline collections")
        case .downloads: L("Downloads")
        }
    }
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

/// Where the song is. Apart from the rest, because it moves all the time: only the scrubber
/// and the lyrics watch it, and nothing else in the window is drawn again for it.
@MainActor
final class PlaybackClock: ObservableObject {
    @Published var positionMs: Int64 = 0
}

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
    // Offline start: the engine has no Deezer session (DZOfflineMode) and plays
    // only what the media cache holds. `offlineTracks` is that list as queue
    // entries, shown under the No-Internet screen; empty whenever the engine is
    // not in offline mode, which leaves that screen as it was.
    @Published var offlineTracks: [Track] = []
    private var offlineMode = false
    @Published var busy = false
    @Published var userID = ""
    @Published var account: Account?            // plan + entitlements (DZAccountJSON)
    @Published var replayGain = false           // loudness normalization (engine-owned)
    @Published var sleepMode = 0                 // sleep timer: 0 off · N min · -1 end of track (engine-owned)
    @Published var showCredits = false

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

    @Published var section: Section = .home {
        didSet {
            path = []
            if section != oldValue { tracks = [] } // not the last section's under a new title
            if oldValue == .flow && section != .flow { leaveFlow() }
        }
    }
    // Pages opened on top of the section. The sheet that moves a song goes with its page.
    @Published var path: [Page] = [] {
        didSet { if let draft = moveDraft, path.last !== draft.page { cancelMove(draft) } }
    }
    @Published private(set) var flowPage: FlowPage?
    @Published var flowChange: FlowChange?
    @Published var flowOptions = false
    @Published private(set) var flowWorking = false
    private var playingFlow: FlowPage?
    private var flowRead = UUID()
    private var flowOpening = false
    private var flowTail: Int?
    private var flowRefill: String?
    private var flowStart: Task<Void, Never>?
    @Published var homeData: HomeResponse?       // loaded by loadHome() / DZHomeJSON
    @Published var homeLoading = false
    @Published var homeSections: [HomeSection]?  // what Deezer picks; nil until it answered
    var homeSectionsAskedAt: Date?
    @Published var homeFailed = false
    // A browse fetch failed. The previous rows stay. Retry re-runs listRetry.
    @Published var listFailed = false
    @Published var podcastsFailed = false
    private var listRetry: (() -> Void)?
    @Published var tracks: [Track] = []          // browsed track list (play queue is separate)
    @Published private(set) var moveDraft: PlaylistMove?
    @Published var listTitle = L("Liked Songs")
    @Published var listArtwork = ""              // hero artwork (empty => Liked gradient)
    @Published var listIsLiked = true            // hero style: gradient vs artwork
    @Published var listHeroSymbol = "heart.fill" // glyph drawn on the gradient hero
    @Published var listSubtitle = ""
    @Published var playlists: [Playlist] = []
    @Published var searchTracks: [Track] = []
    @Published var library: LibrarySnapshot?
    @Published var libraryLoading = false
    @Published var libraryFailed = false
    @Published var searchAlbums: [Album] = []
    @Published var searchArtists: [ArtistInfo] = []
    @Published var searchPlaylists: [Playlist] = []
    @Published var searchFocusRequest = 0
    @Published var query = ""
    @Published var searched = ""               // what the results are for
    @Published var searching = false
    @Published var searchFailed = false
    @Published var searchPodcasts: [Podcast] = []
    @Published var searchNext: [String: Int] = [:] // see SearchResponse
    @Published var recentSearches: [String] = []
    var searchAsked = ""                       // the last text sent
    var searchPause: Task<Void, Never>?

    // Liked-track ids — seeded from favorites, toggled locally for the heart UI.
    // (No is-liked query exists; this is a best-effort local mirror.)
    @Published var likedIDs: Set<String> = []
    // Goes up when a heart changes and when Deezer has answered: likes that were
    // asked for before may not have that change yet.
    private var likeChanges = 0
    private var likesUnderWay = 0
    private var likesOutdated = false // an answer was dropped: read the likes again

    // Charts (DZChartsJSON): tracks drive the shared hero/track-list, the rest
    // render as rails below.
    @Published var chartAlbums: [Album] = []
    @Published var chartArtists: [ArtistInfo] = []
    @Published var chartPlaylists: [Playlist] = []

    @Published var songSheet: Track? // the song whose details show
    @Published private(set) var playlistPicker: PlaylistPicker?

    // Playlist management (create / rename / delete on the Playlists view).
    @Published var playlistForm: PlaylistForm?
    private var additionRead = 0
    private var playlistRead = 0
    private var libraryRead = 0
    @Published var deleteTarget: Playlist?

    // Recently played + listening stats (DZHistoryRecentJSON / DZHistoryStatsJSON).
    @Published var historyEntries: [HistoryEntry] = []
    @Published var historyStats: HistoryStats?
    @Published var historyLoading = false
    @Published var historyDays = 30         // period of the stats, 0 = everything

    // Podcasts browse.
    @Published var podcastQuery = ""
    @Published var podcasts: [Podcast] = []
    @Published var podcastsLoading = false
    @Published private(set) var podcastShelf: PodcastShelf?
    @Published private(set) var podcastSaving = false
    @Published private(set) var podcastLibraryLoading = false
    @Published private(set) var podcastFeedLoading = false
    private var podcastRead = UUID()
    private var shelfRead = UUID()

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
    @Published var devicesFromTailnet = false // they come from Tailscale, not from this network
    @Published var devicesLoading = false
    private var deviceScan: Int32 = 0
    @Published var connectedDeviceAddr = ""   // "" => playing on this computer
    // Pairing prompt of the device picker. `pairingAddr` is the device a connect
    // was refused for, kept while its code is typed and checked so a refused
    // code can be typed again; `pairingFailed` switches the prompt's message.
    @Published var showPairingPrompt = false
    @Published var pairingFailed = false
    private var pairingAddr = ""

    @Published var panel: SidePanel?          // beside the page: Up Next or the lyrics

    // The current track's lyrics; synced highlight driven by `tick`.
    @Published var currentLyrics: Lyrics?     // lyrics for `lyricsTrackID`; nil => none/loading
    @Published var lyricsLoading = false
    private var lyricsCache: [String: Lyrics] = [:]   // per-track-id cache
    private var lyricsTrackID: String?                 // which track currentLyrics belongs to

    // playback
    @Published var current: Track?
    @Published var state: PlayerState = .stopped
    @Published var outputFormat = "" // human label of the current stream format
    let clock = PlaybackClock()
    var positionMs: Int64 {
        get { clock.positionMs }
        set { if newValue != clock.positionMs { clock.positionMs = newValue } }
    }
    @Published var durationMs: Int64 = 0
    @Published var volume: Double = 1
    @Published var shuffle = false
    @Published var repeatMode: RepeatMode = .off
    @Published var playingEpisode = false   // current item is a podcast episode (standalone)
    @Published private(set) var episodeSpeed = 1.0 // for every episode; the engine keeps it
    @Published var autoplayAsk = false
    private var autoplayBusy = false
    private var autoplayClosing = false
    private var autoplayEndedID = ""
    private var lastAutoplayMiss = 0
    @Published private var hadOwnMusic = false
    @Published var isPreview = false        // current track is a 30-second preview (engine truth, polled by tick)

    // Transient feedback for offline saves and queue changes.
    @Published var downloadStatus: String?

    // Play queue — playback advances through this, independent of `tracks`
    // (the browsed list), so navigating the library never stops the music.
    // @Published so the Up-Next editor (UpNextView) re-renders on every queue
    // edit / advance; still private — the editor reads it through the accessors
    // below and mutates it only via the queue-edit methods (which keep queueIndex
    // + current correct and re-mirror into the engine).
    @Published private var queue: [Track] = [] { didSet { savedQueueRevision &+= 1 } }
    @Published private var queueIndex = 0 { didSet { savedQueueRevision &+= 1 } }
    // Peer queue shown in Up Next while casting. `queue` stays the list this
    // Mac sends. Copying the peer snapshot (often one track) over it would
    // stop an album after that track.
    @Published private var castQueue: [Track] = []
    @Published private var castQueueIndex = -1
    private var seenQueueVersion: Int64 = -1
    // A local edit may still be waiting for its engine version.
    private var savedQueueRevision = 0
    func savedPlaybackGuard() -> () -> Bool {
        let revision = savedQueueRevision
        let version = Core.queueVersion
        return { [weak self] in
            guard let self else { return false }
            return self.savedQueueRevision == revision && !self.queuePushInFlight &&
                self.connectedDeviceAddr.isEmpty && Core.queueVersion == version
        }
    }

    private var queuePushInFlight = false
    private var castEditInFlight = false

    // Read-only views of the play queue for the Up-Next panel.
    // While casting, the panel shows the other device.
    var queueTracks: [Track] { isConnectedRemote ? castQueue : queue }
    var currentQueueIndex: Int { isConnectedRemote ? castQueueIndex : queueIndex }

    // Track ids cached for zero-network playback (DZDownloadForOffline). Populated
    // from a successful offline download; drives the "available offline" badge.
    @Published var offlineIDs: Set<String> = []
    @Published var cacheSnapshot: CacheSnapshot?
    @Published private(set) var cacheChanges = 0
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
    // Last DZCacheVersion whose track list was published. -1 forces the next
    // tick to read again. cacheReloadGen drops a read that a newer one replaced.
    private var lastCacheVersion: Int64 = -1
    private var cacheReloadGen = 0
    private var lastEngineTruthID = ""  // engine now-playing id seen last tick (adoption gate)
    private var preloadedID: String?    // track id armed for a gapless/crossfade swap
    // Changes whenever the listener does (login, profile switch, sign-out): see
    // forListener.
    @Published private(set) var listenerGen = 0
    private(set) var listenerKey = "" { didSet { bindExports() } }
    // Whose saved lists show. After a start without a network too, when nobody is logged in.
    @Published private(set) var savedOwner = ""
    var saveRequest: SavedSource?
    // Names of the songs in `saveRequest`: Deezer gives only the id of one it leaves out.
    private(set) var saveNames: [String: String] = [:]

    func reviewOffline(_ source: SavedSource, songs: [Track]) {
        guard loggedIn, !busy, !savedOwner.isEmpty else { return }
        saveRequest = source
        saveNames = Dictionary(songs.map { ($0.id, $0.name) }, uniquingKeysWith: { name, _ in name })
        section = .savedLists
    }
    // Coalesced volume sender — remote-routed DZSetVolume is a blocking HTTP
    // round-trip, so a slider drag must never queue one call per pixel.
    private var pendingVolume: Double?
    private var volumeSendInFlight = false
    var volumeBeforeMute = 0.0

    // MARK: login

    // Saves and deletes the login, one after the other. Not on the main thread: the
    // keychain may ask for its password first.
    private let loginKeeper = DispatchQueue(label: "login")
    // Meanwhile the listener can log in on the web.
    @Published private(set) var waitsForSavedARL = false
    // A login that found no internet, and is not saved: Retry takes it.
    private var unsavedARL: String?

    // start() runs once on launch. If a saved ARL exists we auto-log-in;
    // otherwise we drop the user on LoginGate to log in with Deezer (or paste an
    // ARL manually). onAppear can fire more than once, hence the `started` guard.
    func start() {
        guard !started else { return }
        started = true
        Self.tightenConfig()
        checkForUpdates() // silent, backgrounded — never blocks startup
        // Quitting right after signing out must not leave the login behind.
        NotificationCenter.default.addObserver(forName: NSApplication.willTerminateNotification,
                                               object: nil, queue: nil) { [loginKeeper] _ in
            let done = DispatchSemaphore(value: 0)
            loginKeeper.async { done.signal() }
            _ = done.wait(timeout: .now() + 2)
        }
        loginWithSavedARL()
    }

    // Without a saved login this ends at LoginGate, which offers the ways to log in.
    // The keychain may ask for its password first, so this can take a while.
    private func loginWithSavedARL() {
        busy = true
        waitsForSavedARL = true
        Task.detached {
            let (arl, refused) = Core.savedARL()
            await MainActor.run {
                guard self.waitsForSavedARL else { return } // logged in on the web meanwhile
                self.waitsForSavedARL = false
                self.busy = false
                guard arl.isEmpty else {
                    self.attemptLogin(arl: arl, persist: false)
                    return
                }
                self.noInternet = false
                self.loginError = refused
                    ? L("Your saved login could not be read: the system's keychain may be locked.") : nil
            }
        }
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
        guard !v.isEmpty, !webLoginAttempted, !busy || waitsForSavedARL else { return }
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

    // "Retry" on the No-Internet screen: try the login again that was typed or captured,
    // else the launch login flow start() used (the saved ARL). On success the app opens;
    // a repeat no-internet keeps the screen; any other failure drops back to LoginGate.
    // If there's no saved ARL to retry with, fall through to the login gate.
    func retryLogin() {
        guard !busy else { return }
        if let arl = unsavedARL { attemptLogin(arl: arl, persist: true) } else { loginWithSavedARL() }
    }

    // Shared login path: DZInit off the main thread, then wire up the session on
    // success or surface an error. `persist` writes the ARL to the config file the
    // frontend reads at startup so the next launch auto-logs-in.
    private func attemptLogin(arl: String, persist: Bool,
                              completion: ((Bool) -> Void)? = nil) {
        busy = true
        accountEpoch = nil
        waitsForSavedARL = false
        unsavedARL = nil
        loginError = nil
        Task.detached {
            let ok = Core.initialize(arl: arl)
            // On failure, ask the engine WHY it failed: kind 2 means the network
            // is down (offer a retry) rather than a bad ARL (push re-auth). Only
            // meaningful when ok == false.
            let kind = ok ? 0 : Core.loginErrorKind()
            // Plan/entitlements are populated by login; fetch off the main thread.
            let acct = ok ? Core.account() : nil
            // No network and nobody logged in: the engine can still play what the
            // media cache holds, so read that list for the No-Internet screen.
            let offline = kind == 2 && Core.offlineMode()
            let cache = offline ? Core.cacheJSON() : nil
            let saved = offline ? Core.savedOwner() : ""
            await MainActor.run {
                self.busy = false
                self.accountEpoch = UUID()
                if ok {
                    if persist { self.loginKeeper.async { Core.saveARL(arl) } }
                    self.finishLogin(account: acct)
                } else if kind == 2 {
                    // Network loss, not a bad ARL: show the retriable No-Internet
                    // screen instead of wrongly claiming the ARL expired.
                    self.noInternet = true
                    self.unsavedARL = persist ? arl : nil
                    self.loginError = L("Check your connection and try again.") // for the web login over it
                    // Switching accounts without a network leaves this listener logged in.
                    if !self.loggedIn { self.savedOwner = saved }
                    self.beginOffline(offline, cache: cache)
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
        // Songs started from the No-Internet screen keep playing through the
        // login (the engine does not stop them), so their queue stays with them:
        // it came from the cache every profile shares, not from another listener.
        let carried = offlineMode && hasPlayed
            ? (queue: queue, index: queueIndex, current: current, state: state,
               positionMs: positionMs, durationMs: durationMs)
            : nil
        offlineMode = false
        offlineTracks = []
        // A new login must not keep the previous listener's queue on screen.
        isolateListenerUI()
        listenerKey = Core.listenerKey
        savedOwner = listenerKey
        section = .home // the only one that is read again here
        if let carried {
            queue = carried.queue
            queueIndex = carried.index
            queueSynced = true
            hasPlayed = true
            current = carried.current
            state = carried.state
            positionMs = carried.positionMs
            durationMs = carried.durationMs
        }
        loadHome()
        refreshResumeOffer()
        refreshOfflineIDs()
        // Seed the truthful heart state from the account's favorites up front, so
        // the like button is accurate on every track — even ones played from
        // Search / Charts / a shared link before the Liked view is ever opened.
        // Off the main thread (it hits the network); toggleLike reconciles later.
        refreshLikedIDs()
    }

    // The account's favourites, for the heart on every track. Off the main
    // thread (it hits the network).
    private func refreshLikedIDs() {
        let changes = likeChanges
        forListener({ Core.favoriteIDs() }) { self.gotLikedIDs($0, askedAt: changes) }
    }

    private func gotLikedIDs(_ ids: [String]?, askedAt changes: Int) {
        guard let ids else { return } // not read: the hearts stay
        if changes == likeChanges, likesUnderWay == 0 {
            likedIDs = Set(ids)
            return
        }
        likesOutdated = likesUnderWay > 0 // then the last answer reads them again
        if !likesOutdated { refreshLikedIDs() }
    }

    // Offline start, called each time a launch login or a Retry ends on "no
    // network". With cached songs to play it wires the same transport a login
    // does (poll timer, media keys, tray), so playing them goes through the
    // usual play(_:in:at:) path. Nothing that needs Deezer is started. Without
    // cached songs, or when the engine is not in offline mode, nothing changes.
    private func beginOffline(_ offline: Bool, cache: CacheSnapshot?) {
        offlineMode = offline
        guard offline else {
            offlineTracks = []
            return
        }
        // A repeat Retry keeps the list it already shows: the cache lists the
        // most recently played first, and rows should not move under the pointer.
        if offlineTracks.isEmpty { applyCache(cache) }
        guard !offlineTracks.isEmpty, timer == nil else { return }
        volume = Core.volume
        Core.setGapless(settings.gapless)
        Core.setCrossfadeMS(settings.crossfadeMS)
        nowPlaying.registerCommands(app: self)
        tray.closeToTray = settings.closeToTray
        tray.attach(app: self)
        startTimer()
    }

    // A login handed over in DEEZER_ARL wins over the saved one at every launch,
    // and nothing the app does can remove it.
    static var loginFromEnvironment: Bool {
        !(ProcessInfo.processInfo.environment["DEEZER_ARL"] ?? "").isEmpty
    }

    // MARK: sign out

    // "Sign Out…" in the app menu. Asks first: it stops the music and forgets
    // the login. An app-modal alert, so it also shows over an open sheet.
    func confirmSignOut() {
        guard loggedIn, !busy, accountEpoch != nil else { return }
        let alert = NSAlert()
        alert.messageText = L("Sign out of OpenDeezer?")
        alert.informativeText = L("Playback stops and this Mac forgets your Deezer login. You will need to log in again to listen.")
        alert.addButton(withTitle: L("Sign Out"))
        alert.addButton(withTitle: L("Cancel"))
        alert.window.appearance = NSAppearance(named: .darkAqua)
        guard alert.runModal() == .alertFirstButtonReturn else { return }
        signOut()
    }

    // Leave the account: stop what is playing, forget the saved login and the
    // web session, drop everything of this listener from the UI, and go back to
    // the login screen. The engine ends its own session too (Core.logout): it
    // closes remote control and the phone remote and lets go of the login, so
    // nothing can keep using this account while the login screen is showing.
    func signOut() {
        guard loggedIn, !busy, accountEpoch != nil else { return }
        timer?.invalidate()
        timer = nil
        // The keychain may ask for its password first, so what is left is said later.
        loginKeeper.async {
            let kept = Core.forgetARL()
            Task { @MainActor in self.sayLoginIsKept(kept) }
        }
        DeezerWebView.forgetStoredSession()
        loggedIn = false
        noInternet = false // left from switching accounts
        unsavedARL = nil
        isolateListenerUI()
        userID = ""
        account = nil
        section = .home
        manualARL = ""
        loginError = nil
        connectedDeviceAddr = ""
        nowPlaying.update(track: nil, state: .stopped, positionMs: 0, durationMs: 0)
        // No login may start before the engine has let go of this listener: its
        // logout would otherwise run into the new session and empty that one.
        busy = true
        Task.detached {
            // Saves the resume point, then stops and empties the queue, so that
            // nothing saves this listener's session a second time from a stopped
            // player (position 0) at the next login or on quit. Then closes the
            // control API and forgets the login.
            Core.logout()
            await MainActor.run { self.busy = false }
        }
    }

    // Signed out here, but not forgotten: say so, and what brings the login back,
    // instead of letting the next launch sign in again unexplained.
    private func sayLoginIsKept(_ kept: [String]) {
        guard !loggedIn else { return } // logged in again meanwhile
        if !kept.isEmpty {
            showNotice(
                L("Your login is still saved"),
                Lf("OpenDeezer couldn't delete your saved login, so it will sign in again the next time it opens. Delete this file to stay signed out: %@",
                   kept.joined(separator: ", ")))
        } else if Self.loginFromEnvironment {
            showNotice(
                L("Your login is still set"),
                L("OpenDeezer was started with a login in the DEEZER_ARL environment variable, so it will sign in again the next time it opens. Remove that variable to stay signed out."))
        }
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

    // Runs `fetch` off the main thread and hands its result to `apply`, unless
    // another account or Family profile took over in the meantime: a slow answer
    // would otherwise put the previous one's lists back on screen, or start their
    // music. A switch reaches the engine before it reaches this window, so an answer
    // counts only while the engine still plays for the listener on screen. What does
    // not come through here is the same for everybody, names its listener itself, or
    // belongs to something that ends with them: a page, a sheet, a model.
    func forListener<T>(_ fetch: @escaping @Sendable () -> T,
                        then apply: @escaping @MainActor (T) -> Void) {
        let gen = listenerGen, shown = listenerKey
        Task.detached {
            let result = fetch()
            let theirs = shown.isEmpty || Core.listenerKey == shown // after the fetch, not before
            await MainActor.run {
                guard theirs, gen == self.listenerGen else { return }
                apply(result)
            }
        }
    }

    // loadHome fetches the Home aggregator (DZHomeJSON) off the main thread.
    // Best-effort: empty sections simply show nothing on the home screen.
    func loadHome() {
        loadHomeSections()
        homeLoading = true
        forListener({ Core.home() }) { h in
            // Home can swallow a charts failure into an empty payload, so an
            // all-empty home is a failed load. Albums alone are a real home.
            let empty = h == nil || (
                h?.topTracks.isEmpty == true &&
                h?.topAlbums.isEmpty == true &&
                h?.playlists.isEmpty == true
            )
            if empty {
                self.homeFailed = true
            } else {
                self.homeData = h
                self.homeFailed = false
            }
            self.homeLoading = false
        }
    }

    func retryList() { listRetry?() }

    func loadFavorites() {
        listTitle = L("Liked Songs")
        listArtwork = ""
        listIsLiked = true
        listHeroSymbol = "heart.fill"
        listFailed = false
        busy = true
        let changes = likeChanges
        // Re-seed the heart UI from the authoritative favorite-id set rather
        // than only the displayed rows, so it stays complete (and correct for
        // tracks played elsewhere) after favorites (re)load.
        forListener({ (Core.favorites(), Core.favoriteIDs()) }) { ts, ids in
            self.busy = false
            self.gotLikedIDs(ids, askedAt: changes)
            guard self.section == .liked else { return } // another section is open by now
            if let ts {
                self.tracks = ts
                self.listFailed = false
            } else {
                self.listFailed = true
                self.listRetry = { self.loadFavorites() }
            }
        }
    }
    func loadPlaylists() {
        listFailed = false
        busy = true
        playlistRead += 1
        let request = playlistRead
        forListener({ Core.playlists() }) { ps in
            guard request == self.playlistRead else { return }
            self.busy = false
            if let ps { self.playlists = ps }
            guard self.section == .playlists else { return } // the note is not another section's
            if ps != nil {
                self.listFailed = false
            } else {
                self.listFailed = true
                self.listRetry = { self.loadPlaylists() }
            }
        }
    }
    // Default is not owned. Callers that know the list is this listener's pass true.
    func openPlaylist(_ p: Playlist, owned: Bool = false) {
        open(ListPage(title: p.name, subtitle: p.owner.isEmpty ? L("Playlist") : Lf("Playlist · %@", p.owner),
                      artwork: p.artworkUrl, symbol: "music.note.list", kind: .playlist, id: p.id, owned: owned,
                      count: p.trackCount)) {
            Core.playlistTracks(p.id)
        }
    }
    // Global charts: tracks drive the shared hero/track-list; albums, artists and
    // playlists render as rails below (see ChartsView).
    func loadCharts() {
        section = .charts
        listTitle = L("Charts")
        listIsLiked = false
        listSubtitle = L("Top worldwide")
        listFailed = false
        busy = true
        forListener({ Core.charts() }) { c in
            self.busy = false
            guard self.section == .charts else { return }
            guard let c else {
                self.listFailed = true
                self.listRetry = { self.loadCharts() }
                return
            }
            self.tracks = c.tracks
            self.chartAlbums = c.albums
            self.chartArtists = c.artists
            self.chartPlaylists = c.playlists
            self.listArtwork = self.tracks.first?.artworkUrl ?? ""
            self.listFailed = false
        }
    }

    // Browsing a mix leaves the playing queue alone until a play gesture.
    func loadFlow(_ choice: FlowChoice? = nil) {
        guard loggedIn, !listenerKey.isEmpty, !flowWorking else { return }
        let source = flowPage
        if let choice, source?.choices.contains(where: { $0.id == choice.id }) != true { return }
        leaveFlow(preservePreview: choice != nil)
        section = .flow
        listTitle = choice?.title ?? "Flow"
        listArtwork = ""
        listIsLiked = true
        listHeroSymbol = "infinity"
        listSubtitle = ""
        listFailed = false
        tracks = []
        busy = true
        flowOpening = true
        let key = listenerKey, request = flowRead
        let previous = flowStart
        // The bridge has a single preview slot. Preserve the order of taps
        // even if the worker for the first tap hasn't started yet.
        flowStart = Task {
            await previous?.value
            guard request == flowRead else {
                if let source, source.id != playingFlow?.id { source.close() }
                return
            }
            let command = FlowRequest(action: choice == nil ? "start" : "tune",
                                      handle: choice == nil ? nil : source?.id, tuner: choice?.id)
            let result = await Task.detached { Core.flowRequest(key, command) }.value
            if let source, source.id != playingFlow?.id { source.close() }
            let page = result?.handle.map { FlowPage(id: $0, listener: key) }
            guard request == flowRead, section == .flow else {
                page?.close()
                return
            }
            flowOpening = false
            busy = false
            guard result?.status == "ok", let page, let rows = result?.tracks, !rows.isEmpty else {
                showNotice("Flow", L("No mix available"))
                return
            }
            tracks = rows
            flowPage = page
            let reply = await page.request(.init(action: "tuners"))
            guard request == flowRead, flowPage?.id == page.id else { return }
            if reply?.status == "ok" || reply?.status == "partial" {
                flowPage?.choices = reply?.tuners ?? []
            }
        }
    }

    // A failed switch keeps listenerGen and the same library. Revoke account
    // controls separately so queued edits cannot outlive the switch attempt.
    // nil while a switch or a login is under way: no switch and no sign-out begins
    // then. `busy` does not tell, a list that loads meanwhile ends it.
    @Published private(set) var accountEpoch: UUID? = UUID()

    /// For the Settings window. `dismiss` is called when the setting is not this listener's any more.
    func settingsFilter(dismiss: @escaping () -> Void) -> AIContentSetting? {
        guard let epoch = accountEpoch else { return nil }
        guard loggedIn, !offlineMode, !listenerKey.isEmpty else { return nil }
        let generation = listenerGen, owner = listenerKey
        return AIContentSetting(owner: owner, current: { [weak self] in
            guard let self else { return false }
            return self.accountEpoch == epoch &&
                self.listenerGen == generation && self.listenerKey == owner &&
                self.loggedIn && !self.offlineMode
        }, dismiss: dismiss)
    }

    @Published var recommendations: RecommendationReview? // its sheet, over the main window

    func recommendationReview() -> RecommendationReview? {
        guard loggedIn, !offlineMode, !busy, !listenerKey.isEmpty else { return nil }
        let generation = listenerGen, owner = listenerKey
        return RecommendationReview(owner: owner) { [weak self] in
            guard let self else { return false }
            return self.listenerGen == generation && self.listenerKey == owner && self.loggedIn && !self.offlineMode
        }
    }

    private func leaveFlow(preservePreview: Bool = false) {
        if flowOpening { busy = false }
        flowOpening = false
        flowWorking = false
        flowRead = UUID()
        flowChange = nil
        flowOptions = false
        if !preservePreview, let page = flowPage, page.id != playingFlow?.id { page.close() }
        flowPage = nil
    }

    private func endFlowQueue() {
        if let active = playingFlow {
            if flowPage?.id == active.id { leaveFlow() }
            active.close()
        }
        playingFlow = nil
        flowRefill = nil
        flowTail = nil
    }

    func playSelection(_ index: Int, shuffled: Bool? = nil) {
        guard tracks.indices.contains(index) else { return }
        guard let page = flowPage else {
            if let shuffled { applyShuffle(shuffled) }
            play(tracks[index], in: tracks, at: index)
            return
        }
        guard !flowWorking, page.listener == listenerKey, !listenerKey.isEmpty else { return }
        guard !isConnectedRemote else {
            showNotice("Flow", L("Play Flow on this Mac to keep the mix going."))
            return
        }
        if let version = page.version {
            guard Core.queueVersion == version, playingFlow?.id == page.id else { endFlowQueue(); return }
            if let shuffled { applyShuffle(shuffled) }
            jumpToQueueIndex(index)
            return
        }
        let version = Core.queueVersion
        flowWorking = true
        Task {
            let result = await page.request(.init(action: "activate", version: version, index: index))
            guard flowPage?.id == page.id else { return }
            flowWorking = false
            guard result?.status == "ok", let installed = result?.version,
                  Core.queueVersion == installed, !isConnectedRemote,
                  let snap = Core.queueJSON(), snap.version == installed, snap.index == index,
                  snap.tracks.indices.contains(index), tracks.indices.contains(index),
                  snap.tracks[index].id == tracks[index].id, Core.queueVersion == installed else {
                showNotice("Flow", L("The queue changed. Open Flow again."))
                return
            }
            queueSynced = true
            queue = snap.tracks
            queueIndex = snap.index
            flowPage?.version = installed
            playingFlow = flowPage
            flowRefill = nil
            flowTail = nil
            applyShuffle(shuffled ?? false)
            playCurrent()
        }
    }

    // Only the engine appends. A tail reply can update the list and preload
    // but must never trigger Play, even if the last song ended while waiting.
    private func refillFlow() {
        guard let page = playingFlow, let version = page.version, flowRefill == nil else { return }
        guard !isConnectedRemote, !playingEpisode, Core.queueVersion == version else {
            endFlowQueue()
            return
        }
        guard !shuffle, repeatMode == .off, state == .playing,
              queue.indices.contains(queueIndex), queue.count - queueIndex <= 3 else {
            flowTail = nil
            return
        }
        guard flowTail != queueIndex else { return }
        flowTail = queueIndex
        flowRefill = page.id
        Task {
            let result = await page.request(.init(action: "next", version: version))
            guard flowRefill == page.id, playingFlow?.id == page.id else { return }
            flowRefill = nil
            if result?.status == "paused" || result?.status == "busy" {
                // A pause or cursor move during the request can end before
                // the reply reaches the main actor. Let the next tick retry.
                flowTail = nil
                return
            }
            guard result?.status == "ok", let installed = result?.version,
                  let snap = Core.queueJSON(), snap.version == installed, Core.queueVersion == installed,
                  snap.tracks.indices.contains(snap.index) else {
                if result?.status == "changed" || result?.status == "listener" || Core.queueVersion != version {
                    endFlowQueue()
                } else {
                    playingFlow?.version = nil
                }
                return
            }
            playingFlow?.version = installed
            queue = snap.tracks
            queueIndex = snap.index
            if flowPage?.id == page.id {
                flowPage?.version = installed
                tracks = snap.tracks
            }
            reconcilePreload()
        }
    }

    func submitFlowChange(_ change: FlowChange) {
        guard flowChange?.id == change.id, flowPage?.id == change.page.id,
              !flowWorking, listenerKey == change.page.listener else { return }
        flowChange = nil
        flowWorking = true
        Task {
            let result = await change.page.request(.init(action: change.block ? "ban" : "allow",
                                                         track: change.track.id, confirmed: true))
            guard flowPage?.id == change.page.id else { return }
            flowWorking = false
            showNotice("Flow", result?.status == "ok" ? L("Flow preferences saved.") : L("Could not confirm the Flow change."))
        }
    }

    func openAlbum(_ a: Album) {
        guard (path.last as? ListPage)?.isAlbum(a.id) != true else { return } // already there
        let page = ListPage(title: a.name,
                            subtitle: a.artistLine.isEmpty ? L("Album") : Lf("Album · %@", a.artistLine),
                            artwork: a.artworkUrl, kind: .album, id: a.id)
        open(page) { Core.albumTracks(a.id) }
        loadDetails(of: page)
    }

    // Shows the page at once and fills it when its tracks arrive.
    private func open(_ page: ListPage, then: (([Track]) -> Void)? = nil,
                      fetch: @escaping @Sendable () -> [Track]?) {
        path.append(page)
        fill(page, then: then, fetch: fetch)
    }
    func fill(_ page: ListPage, then: (([Track]) -> Void)? = nil,
              fetch: @escaping @Sendable () -> [Track]?) {
        page.loading = true
        page.failed = false
        page.retry = { [weak page] in
            if let page { self.fill(page, then: then, fetch: fetch) }
        }
        let epoch = accountEpoch, edition = page.edition
        forListener(fetch) { ts in
            page.loading = false
            guard edition == page.edition else { return } // newer rows are there already
            guard let ts else { page.failed = true; return }
            self.show(ts, in: page)
            if page.count == ts.count { self.allowMoves(in: page, since: epoch) }
            then?(ts)
        }
    }

    func goBack() {
        if !path.isEmpty { path.removeLast() }
    }

    // MARK: radio (v2.2)

    // Start radio: fetch a track/artist "mix" (same {tracks:[…]} wire shape as
    // Flow), show it on a page and play its first track.
    func startTrackRadio(_ track: Track) {
        beginRadio(title: Lf("%@ Radio", track.name)) { [id = track.id] in Core.trackMix(id) }
    }
    func startArtistRadio(id: String, name: String) {
        guard !id.isEmpty else { return }
        beginRadio(title: Lf("%@ Radio", name)) { Core.artistMix(id) }
    }

    func startStation(_ s: Theme) {
        beginRadio(title: s.name) { Core.stationTracks(s.id) }
    }

    private weak var radioPage: ListPage? // plays when its songs are here
    private func beginRadio(title: String, fetch: @escaping @Sendable () -> [Track]?) {
        let page = ListPage(title: title, symbol: "dot.radiowaves.left.and.right")
        radioPage = page
        open(page, then: { [weak page] ts in
            // Back, or something else started, before its songs were here: what plays goes on.
            guard let page, page === self.radioPage, self.path.contains(page), let first = ts.first else { return }
            self.applyShuffle(false)
            self.play(first, in: ts)
        }, fetch: fetch)
    }

    // MARK: recently played + stats (v2.2)

    // Load the machine-local listening history (newest first) plus the
    // stats of the chosen period off the main thread; both back the Recently-played screen.
    func loadHistory() {
        section = .history
        historyLoading = true
        let days = historyDays
        forListener({ (Core.historyRecent(100), Core.historyStats(sinceDays: days)) }) { recent, stats in
            self.historyLoading = false
            self.historyEntries = recent
            if self.historyDays == days { self.historyStats = stats }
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
        playEpisode(Track(id: entry.trackId, name: entry.title, durationMs: 0, artists: [],
                          artistLine: entry.artist,
                          albumName: entry.album ?? "", artworkUrl: "", explicit: false))
    }

    // Play a top-track stat row by track id (single-track queue).
    func playTrackStat(_ stat: TrackStat) {
        guard !stat.trackId.isEmpty else { return }
        let t = Track(id: stat.trackId, name: stat.title, durationMs: 0, artists: [],
                      artistLine: stat.artist, albumName: "", artworkUrl: "", explicit: false)
        play(t, in: [t])
    }

    // Play-all / shuffle-all from a hero header.
    // `mix` is the Flow they are the songs of: it plays through its own queue.
    func playAll(_ tracks: [Track], of mix: FlowPage? = nil) {
        if mix != nil { playSelection(0, shuffled: false); return }
        guard let first = tracks.first else { return }
        applyShuffle(false)
        play(first, in: tracks)
    }
    func shuffleAll(_ tracks: [Track], of mix: FlowPage? = nil) {
        guard !tracks.isEmpty else { return }
        if mix != nil { playSelection(Int.random(in: tracks.indices), shuffled: true); return }
        applyShuffle(true)
        play(tracks.randomElement()!, in: tracks)
    }
    func refreshLibrary() {
        guard !libraryLoading, loggedIn else { return }
        libraryLoading = true
        libraryFailed = false
        libraryRead += 1
        let request = libraryRead
        forListener({ Core.library() }) { result in
            guard request == self.libraryRead else { return }
            self.library = result
            self.libraryLoading = false
            self.libraryFailed = result?.albums == nil || result?.artists == nil || result?.playlists == nil
        }
    }

    func changeFavorite(_ kind: String, id: String, on: Bool) {
        guard let listener = library?.listener, !libraryLoading, !busy else { return }
        libraryLoading = true
        forListener({ Core.setFavorite(listener, kind: kind, id: id, on: on) }) { confirmed in
            self.libraryLoading = false
            if !confirmed {
                self.showNotice(L("Library"), L("Couldn't confirm the change."))
            }
            // A failed acknowledgement may still have changed the account.
            // Re-read membership without repeating the mutation.
            self.library = nil
            self.refreshLibrary()
            if kind == "playlist" {
                self.playlists = []
            }
        }
    }

    /// Opens a resolved link. False when this app does not play that kind.
    /// A link has only the id: `song` is what Deezer says about a track, if it does.
    /// The title of an album, playlist, or show stays blank.
    func openResolved(_ link: ResolvedLink, song: Track?) -> Bool {
        switch link.kind {
        case "track":
            let t = song ?? Track(id: link.id, name: "", durationMs: 0, artists: [],
                          artistLine: "", albumName: "", artworkUrl: "", explicit: false)
            play(t, in: [t])
        case "episode":
            playEpisode(Track(id: link.id, name: "", durationMs: 0, artists: [],
                              artistLine: "", albumName: "", artworkUrl: "", explicit: false))
        case "album":
            openAlbum(Album(id: link.id, name: "", artists: [], artworkUrl: ""))
        case "playlist":
            openPlaylist(Playlist(id: link.id, name: "", owner: "", trackCount: 0, artworkUrl: ""))
        case "artist":
            openArtist(link.id)
        case "show":
            openPodcast(Podcast(id: link.id, name: "", description: "", artworkUrl: "", episodeCount: 0))
        default:
            return false
        }
        return true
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
        forListener({ Core.lyrics(id) }) { ly in
            self.lyricsLoading = false
            // Ignore a stale fetch if the track changed meanwhile.
            guard self.lyricsTrackID == id else { return }
            if let ly { self.lyricsCache[id] = ly }
            self.currentLyrics = ly
        }
    }

    // MARK: artist

    func openArtist(_ id: String) {
        guard !id.isEmpty, (path.last as? ArtistPage)?.id != id else { return }
        let page = ArtistPage(id: id)
        path.append(page)
        loadReleases(of: page)
        Task.detached {
            let p = Core.artistProfile(id)
            await MainActor.run {
                page.profile = p
                page.loading = false
            }
        }
    }

    // Open the artist of the now-playing track (first credited artist).
    func openArtistForCurrent() {
        guard let id = current?.artists.first?.id else { return }
        openArtist(id)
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
    // The key is the listener's whose page this is: the engine refuses the change
    // once somebody else is listening.
    func toggleLike(_ track: Track) {
        guard accountEpoch != nil, !listenerKey.isEmpty else { return }
        let id = track.id, key = listenerKey
        let wasLiked = likedIDs.contains(id)
        if wasLiked { likedIDs.remove(id) } else { likedIDs.insert(id) }
        likeChanges += 1
        likesUnderWay += 1
        forListener({ Core.setFavorite(key, kind: "track", id: id, on: !wasLiked) }) { ok in
            self.likeChanges += 1
            self.likesUnderWay -= 1
            if !ok {
                if wasLiked { self.likedIDs.insert(id) } else { self.likedIDs.remove(id) }
            }
            if self.likesOutdated, self.likesUnderWay == 0 {
                self.likesOutdated = false
                self.refreshLikedIDs()
            }
        }
    }
    func toggleLikeCurrent() {
        guard let c = current, !playingEpisode else { return }
        toggleLike(c)
    }

    // MARK: downloads

    @Published private(set) var exportSession: FileDownloads?
    @Published private(set) var exportDraft: ExportDraft?

    private func bindExports() {
        exportDraft = nil
        exportSession?.retire()
        exportSession = listenerKey.isEmpty ? nil : FileDownloads(owner: listenerKey)
    }

    // Not stopped by `busy`: that can be the section under the page, still loading.
    private func prepareExport(_ kind: String, _ id: String, _ title: String) {
        guard loggedIn, !offlineMode, !id.isEmpty, exportDraft == nil,
              let session = exportSession, !session.retired else { return }
        guard isPremium else {
            setDownloadStatus(L("Requires a paid Deezer plan"))
            return
        }
        guard session.ready || session.issue != "unconfirmed" else {
            section = .downloads
            return
        }
        exportDraft = ExportDraft(session: session, kind: kind, source: id, title: title)
    }

    func download(_ track: Track, session: FileDownloads?) {
        guard let session, exportSession === session, let id = UInt64(track.id), id > 0 else { return }
        prepareExport("track", track.id, track.name)
    }

    /// Every song of the album or playlist that `page` shows.
    func downloadList(_ page: ListPage, session: FileDownloads?) {
        guard let session, exportSession === session, let kind = page.kind else { return }
        prepareExport(kind == .album ? "album" : "playlist", page.id, page.title)
    }

    var exportBinding: Binding<ExportDraft?> {
        let presented = exportDraft
        return Binding(get: { self.exportDraft }, set: { value in
            if value == nil, let presented { self.endExport(presented) }
        })
    }

    func endExport(_ draft: ExportDraft, showJobs: Bool = false) {
        guard exportDraft?.id == draft.id, exportSession === draft.session else { return }
        exportDraft = nil
        if showJobs { section = .downloads }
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
    // + gated exactly like download(_:). offlineIDs is not consulted: a badge can
    // outlive the body. The engine answers "cached" when the body is still there.
    func downloadForOffline(_ track: Track) {
        guard isPremium else {
            setDownloadStatus(L("Requires a paid Deezer plan"))
            return
        }
        let name = track.name
        let id = track.id
        setDownloadStatus(Lf("Saving “%@” for offline…", name), autoDismiss: false)
        forListener({
            try? JSONDecoder().decode(OfflineResult.self, from: Data(Core.downloadForOffline(id).utf8))
        }) { res in
            if let status = res?.status, status == "downloaded" || status == "cached" {
                // The id just pinned. A discarded reload leaves the previous
                // set; this does not put a different track back.
                self.offlineIDs.insert(id)
                self.refreshOfflineIDs()
                self.setDownloadStatus(status == "cached"
                    ? Lf("“%@” is available offline", name)
                    : Lf("“%@” available offline", name))
            } else {
                self.setDownloadStatus(res?.error ?? L("Offline download failed."))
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
        presentPicker(.track(track.id), title: track.name, artwork: track.artworkUrl)
    }

    func addAlbumToPlaylist(id: String, title: String, artwork: String) {
        presentPicker(.album(id), title: title, artwork: artwork)
    }

    func saveQueueAsPlaylist() {
        guard !queue.isEmpty else { return }
        // Capture every occurrence, including the playing track and earlier rows.
        let ids = queue.map(\.id)
        presentPicker(.queue(ids), title: Lf("%d in queue", ids.count), artwork: queue.first?.artworkUrl ?? "")
    }

    private func presentPicker(_ source: PlaylistPicker.Source, title: String, artwork: String) {
        guard loggedIn, !listenerKey.isEmpty, playlistPicker == nil, playlistForm == nil else { return }
        playlistPicker = PlaylistPicker(source: source, title: title, artwork: artwork,
                                        listener: listenerKey) { [weak self] picker, destination in
            self?.refreshAfterAddition(picker, destination: destination)
        }
    }

    // An old dismissal cannot close a new picker.
    var playlistPickerBinding: Binding<PlaylistPicker?> {
        let presented = playlistPicker
        return Binding(get: { self.playlistPicker }, set: { value in
            if value == nil, let presented { self.closePlaylistPicker(presented) }
        })
    }

    func closePlaylistPicker(_ picker: PlaylistPicker) {
        guard playlistPicker === picker else { return }
        playlistPicker = nil
        picker.close()
    }

    func refreshAfterAddition(_ picker: PlaylistPicker, destination: String?) {
        guard playlistPicker === picker, picker.listener == listenerKey else { return }
        // Reading back a possibly successful write must not repeat it or
        // navigate away from the album, search results or queue that launched it.
        libraryRead += 1
        libraryLoading = false
        library = nil
        refreshLibrary()
        let key = listenerKey
        // A foreground grid read owns busy until it finishes.
        additionRead += 1
        let request = additionRead
        let read = playlistRead
        let open = path.lazy.compactMap { $0 as? ListPage }
            .first { $0.kind == .playlist && $0.id == destination }
        let edition = open?.edition
        let epoch = accountEpoch
        let reads = open != nil
        forListener({
            (Core.playlistRows(key), reads ? destination.flatMap { Core.playlistTracks($0) } : nil)
        }) { lists, rows in
            guard self.playlistRead == read, self.additionRead == request else { return }
            if let lists { self.playlists = lists }
            // Rows that changed meanwhile are newer than these.
            if let rows, !rows.isEmpty, let open, open.edition == edition {
                self.show(rows, in: open)
                if let p = lists?.first(where: { $0.id == destination }), p.canEdit == true, p.trackCount == rows.count {
                    self.allowMoves(in: open, since: epoch)
                }
            }
        }
    }

    // MARK: playlist order

    // Other rows for a page. A song that is being moved in the old ones stays where it is.
    private func show(_ rows: [Track], in page: ListPage) {
        if let draft = moveDraft, draft.page === page { cancelMove(draft) }
        page.tracks = rows
        page.failed = false
    }

    // Songs can be moved in a page that shows a playlist just as Deezer has it.
    // `epoch` is from before its rows were asked for.
    private func allowMoves(in page: ListPage, since epoch: UUID?) {
        guard loggedIn, !offlineMode, page.owned, page.kind == .playlist,
              let epoch, epoch == accountEpoch else { return }
        page.order = PlaylistOrder(owner: listenerKey, playlist: page.id, rows: page.tracks)
    }

    // For a profile switch, also one that fails.
    private func retireOrders() {
        if let draft = moveDraft { cancelMove(draft) }
        for case let page as ListPage in path { page.order = nil }
    }

    private func canMove(_ order: PlaylistOrder, in page: ListPage) -> Bool {
        loggedIn && !offlineMode && !busy && path.last === page &&
            page.order === order && order.owner == listenerKey
    }

    func beginMove(_ order: PlaylistOrder, in page: ListPage, from: Int) {
        guard canMove(order, in: page), moveDraft == nil else { return }
        moveDraft = PlaylistMove(order: order, page: page, from: from)
    }

    func cancelMove(_ draft: PlaylistMove) {
        guard moveDraft === draft else { return }
        draft.close()
        moveDraft = nil
    }

    var moveBinding: Binding<PlaylistMove?> {
        let presented = moveDraft
        return Binding(get: { self.moveDraft }, set: { value in
            if value == nil, let presented { self.cancelMove(presented) }
        })
    }

    func saveMove(_ draft: PlaylistMove, to destination: Int) async {
        let page = draft.page, order = draft.order
        guard moveDraft === draft, canMove(order, in: page) else { cancelMove(draft); return }
        let owner = order.owner, id = order.playlist, epoch = accountEpoch
        let result = await Task.detached { () -> (String, [String]?, [Track]?)? in
            guard Core.listenerKey == owner else { return ("listener", nil, nil) }
            guard let request = draft.claim(destination) else { return nil }
            let reply = Core.playlistForm(owner, request)
            guard reply?.status != "listener", Core.listenerKey == owner else { return ("listener", nil, nil) }
            let rows = Core.playlistTracks(id)
            guard Core.listenerKey == owner else { return ("listener", nil, nil) }
            if reply?.status == "ok" {
                // A later edit can supersede even a verified gateway move.
                let expected = draft.preview(destination).map(\.id)
                guard reply?.id == id, reply?.order == expected else { return ("unconfirmed", nil, rows) }
                guard rows?.map(\.id) == expected else { return ("differs", nil, rows) }
            }
            return (reply?.status ?? "unconfirmed", reply?.order, rows)
        }.value
        // A second Save cannot dismiss the sheet that owns the first reply.
        guard let (status, ids, fresh) = result else { return }
        cancelMove(draft)
        // The page can be under another one by now: the rows it comes back with are these.
        guard path.contains(page) else { return }
        guard status != "listener" else { page.order = nil; return }
        additionRead += 1
        if status == "readonly" { page.owned = false }
        // Browse again for names and artwork. A filtered or lagging browse
        // response must not re-enable moves against a different order.
        if let fresh {
            show(fresh, in: page)
            if let ids, ids == fresh.map(\.id) { allowMoves(in: page, since: epoch) }
        } else {
            page.tracks = []
            page.failed = true
            page.count = nil // what Retry gets can still be the old order
        }
        let message: String
        switch status {
        case "ok": return
        case "changed": message = L("The playlist changed. Review the order before moving a song.")
        case "differs" where fresh != nil:
            message = L("The order on Deezer may differ from the one you chose. This is the order there now.")
        case "readonly": message = L("You can’t edit this playlist.")
        case "repeated": message = L("You can’t move songs in a playlist with repeated tracks.")
        default: message = L("Check Playlists before trying again. Deezer didn’t confirm the change.")
        }
        showNotice(L("Playlists"), message)
    }

    // MARK: playlist management

    func beginPlaylistForm(_ playlist: Playlist? = nil) {
        guard !busy, !libraryLoading, !listenerKey.isEmpty, playlistForm == nil else { return }
        if let playlist, userID.isEmpty || playlist.ownerId != userID { return }
        playlistForm = PlaylistForm(listener: listenerKey, playlistID: playlist?.id)
    }

    func finishPlaylistForm(_ form: PlaylistForm) {
        guard playlistForm?.id == form.id, listenerKey == form.listener else { return }
        playlistForm = nil
        // Discard any shelf read started before the settings were saved.
        libraryRead += 1
        libraryLoading = false
        library = nil
        loadPlaylists()
    }

    func deletePlaylist(_ p: Playlist) {
        guard p.ownerId == userID else { return }
        editAndReload(.delete, p.id)
    }

    private func editAndReload(_ action: Core.PlaylistAction, _ item: String, _ value: String = "") {
        guard !busy, !listenerKey.isEmpty else { return }
        busy = true
        let key = listenerKey
        forListener({ Core.editPlaylist(key, action, item, value) }) { ok in
            self.busy = false
            if ok {
                self.library = nil
                self.loadPlaylists()
            }
        }
    }

    // MARK: podcasts

    func refreshPodcasts(feed: Bool = false) {
        // A show also opens over other sections: from Search, from Home, from a link.
        guard !podcastSaving, !listenerKey.isEmpty,
              section == .podcasts || path.contains(where: { $0 is PodcastPage }) else { return }
        let key = listenerKey, request = UUID()
        shelfRead = request
        podcastLibraryLoading = podcastShelf == nil
        podcastFeedLoading = feed
        forListener({ Core.podcastShelf(key, .init(action: feed ? "feed" : "library")) }) { shelf in
            guard self.shelfRead == request else { return }
            self.podcastShelf = shelf
            self.podcastLibraryLoading = false
            self.podcastFeedLoading = false
        }
    }

    func isActiveEpisode(_ id: String) -> Bool {
        playingEpisode && current?.id == id && (state == .playing || state == .paused || state == .loading)
    }

    func changePodcast(_ request: PodcastShelf.Request, from displayed: PodcastShelf) {
        let owner = displayed.listener
        guard !busy, !podcastSaving, owner == listenerKey, podcastShelf === displayed else { return }
        // Playback may have started since the row was drawn. Its checkpoints
        // now own this marker until playback ends or the episode is replaced.
        if let id = request.id, isActiveEpisode(id) { return }
        shelfRead = UUID()
        podcastLibraryLoading = false
        podcastFeedLoading = false
        podcastSaving = true
        forListener({ Core.podcastShelf(owner, request) }) { result in
            self.podcastSaving = false
            self.podcastShelf = result
            if result == nil {
                self.showNotice(L("Couldn’t update podcasts"), L("Refresh"))
            } else if self.showsLatestEpisodes {
                self.refreshPodcasts(feed: true)
            }
        }
    }

    enum PodcastTab { case shows, latest, search }
    @Published var podcastTab: PodcastTab = .shows
    var podcastLatest: Bool { podcastTab == .latest }
    private var showsLatestEpisodes: Bool { podcastLatest && section == .podcasts && path.isEmpty }

    func runPodcastSearch() {
        let q = podcastQuery.trimmingCharacters(in: .whitespaces)
        guard !q.isEmpty else { return }
        podcastTab = .search
        cancelPodcastSearch()
        let request = podcastRead
        podcastsLoading = true
        Task.detached {
            let ps = Core.searchPodcasts(q)
            await MainActor.run {
                guard self.podcastRead == request else { return }
                self.podcasts = ps ?? []
                self.podcastsFailed = ps == nil
                self.podcastsLoading = false
            }
        }
    }

    func openPodcast(_ p: Podcast) {
        let page = PodcastPage(show: p)
        path.append(page)
        loadEpisodes(of: page)
    }

    private func loadEpisodes(of page: PodcastPage) {
        page.loading = true
        page.failed = false
        page.retry = { [weak page] in
            if let page { self.loadEpisodes(of: page) }
        }
        Task.detached {
            let eps = Core.podcastEpisodes(page.show.id)
            await MainActor.run {
                page.episodes = eps ?? []
                page.failed = eps == nil
                page.loading = false
            }
        }
    }

    // Drops a search that is still under way.
    func cancelPodcastSearch() {
        podcastRead = UUID()
        podcastsLoading = false
        podcastsFailed = false
    }

    // Play a podcast episode via the plain-stream path. Episodes are standalone
    // (not part of the music queue), so the finished-count handler stops rather
    // than advancing into `tracks`.
    func playEpisode(_ e: Episode, of show: Podcast? = nil) {
        let name = e.podcastName ?? show?.name ?? ""
        playEpisode(Track(id: e.id, name: e.title, durationMs: e.durationMs,
                          artists: [], artistLine: name.isEmpty ? L("Podcast") : name,
                          albumName: name, artworkUrl: e.artworkUrl,
                          explicit: false))
    }
    private func playEpisode(_ t: Track) {
        if refusedByDevice() { return }
        endFlowQueue()
        playingEpisode = true
        current = t
        durationMs = t.durationMs
        positionMs = 0
        lastState = .loading
        nowPlaying.update(track: t, state: .loading, positionMs: 0, durationMs: t.durationMs)
        Task.detached { Core.playEpisode(t.id, durationMs: t.durationMs) }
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

    func cancelDeviceScan() {
        Core.cancelDeviceScan(deviceScan)
        deviceScan = 0
        devicesLoading = false
    }

    // Look for devices and refresh the connected-device state.
    func discoverDevices() {
        cancelDeviceScan()
        let id = Core.newDeviceScan()
        deviceScan = id
        devices = []
        devicesLoading = true
        Task.detached {
            let tailnet = Core.tailnetStatus()?.on ?? false
            let ds = Core.discoverDevices(id)
            let cur = Core.connectedDevice
            await MainActor.run {
                guard self.deviceScan == id else { return }
                self.deviceScan = 0
                self.devices = ds
                self.devicesFromTailnet = tailnet
                self.connectedDeviceAddr = cur
                self.devicesLoading = false
            }
        }
    }
    // Route playback to a device; the existing transport then drives it remotely.
    func connectDevice(_ d: Device) { connect(to: d.addr) }

    // A device that requires pairing keeps the picker open and asks for its code
    // there (DevicePickerView); any other outcome closes the picker.
    private func connect(to addr: String) {
        forListener({
            let ok = Core.connectDevice(addr)
            return (ok, !ok && Core.connectNeedsPairing(), Core.connectedDevice)
        }) { ok, needsPair, cur in
            if ok {
                self.connectedDeviceAddr = cur
            } else if needsPair, self.showDevicePicker {
                self.pairingAddr = addr
                self.pairingFailed = false
                self.showPairingPrompt = true
                return
            }
            self.pairingAddr = ""
            self.showDevicePicker = false
        }
    }

    // Confirmed pairing prompt: trade the typed code for a session (blocking, so
    // off the main thread), then run the normal connect again. A refused code
    // reopens the prompt for the same device; the engine gives no reason.
    func submitPairingCode(_ typed: String) {
        let code = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        let addr = pairingAddr
        guard !code.isEmpty, !addr.isEmpty else { return }
        forListener({ Core.pairDevice(addr, code: code) }) { paired in
            if paired {
                self.connect(to: addr)
            } else if self.showDevicePicker {
                self.pairingFailed = true
                self.showPairingPrompt = true
            } else {
                self.pairingAddr = ""
            }
        }
    }

    func cancelPairing() {
        pairingAddr = ""
        pairingFailed = false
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
        forListener({ Core.sessionJSON() }) { self.resumeOffer = $0 }
    }

    func resumeSavedSession() {
        guard !busy, accountEpoch != nil else { return }
        busy = true
        let listener = listenerKey
        forListener({ Core.sessionResume(listener) ? Core.queueJSON() : nil }) { snap in
            self.busy = false
            guard let snap, !snap.tracks.isEmpty else {
                self.showNotice(L("Couldn't resume"),
                                L("The saved session couldn't be started."))
                return
            }
            self.adoptResumedQueue(snap)
        }
    }

    func dismissSavedSession() {
        guard accountEpoch != nil else { return } // the engine may have the next listener
        let listener = listenerKey
        forListener({ Core.sessionClear(listener) }) { ok in
            if ok {
                self.resumeOffer = nil
            } else {
                self.showNotice(L("Couldn't delete the saved session"), "")
            }
        }
    }

    private func adoptResumedQueue(_ snap: Core.QueueSnapshot) {
        endFlowQueue()
        queue = snap.tracks
        queueIndex = min(max(snap.index, 0), max(snap.tracks.count - 1, 0))
        queueSynced = true
        seenQueueVersion = snap.version
        queuePushInFlight = false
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
        forListener({ Core.profiles() }) {
            self.profiles = $0
            self.profilesLoading = false
        }
    }

    func switchProfile(_ id: String) {
        guard !busy, accountEpoch != nil, !id.isEmpty else { return }
        retireOrders()
        accountEpoch = nil
        // A failed switch can retire the queue even when the owner ID survives.
        exportDraft = nil
        exportSession?.retire()
        exportSession = nil
        busy = true
        Task.detached {
            // It saves the outgoing session itself, before it switches.
            let code = Core.switchProfile(id)
            let newKey = code != 0 ? Core.listenerKey : ""
            let newUID = code != 0 ? Core.userID : ""
            let newAcct = code != 0 ? Core.account() : nil
            let offer = code != 0 ? Core.sessionJSON() : nil
            let cache = code != 0 ? Core.cacheJSON() : nil
            await MainActor.run {
                self.busy = false
                self.accountEpoch = UUID()
                if code == 0 {
                    self.bindExports()
                    self.showNotice(
                        L("Couldn't switch profile"),
                        L("Deezer didn't let OpenDeezer open this profile. Check your connection and try again."))
                    return
                }
                self.isolateListenerUI()
                // Otherwise Control Center goes on showing the song.
                self.nowPlaying.update(track: nil, state: .stopped, positionMs: 0, durationMs: 0)
                self.listenerKey = newKey
                self.savedOwner = newKey
                self.userID = newUID
                self.account = newAcct
                self.resumeOffer = offer
                self.applyCache(cache)
                self.section = .home
                self.loadHome()
                self.refreshLikedIDs()
                if code == 2 {
                    self.showNotice(
                        L("Profile not saved"),
                        L("You're now on this profile, but OpenDeezer couldn't save the choice. The next launch will open your previous profile."))
                }
            }
        }
    }

    func remove(_ track: Track, from page: ListPage) {
        guard page.owned, page.kind == .playlist, !page.id.isEmpty else { return }
        let pid = page.id
        let tid = track.id
        let key = listenerKey
        forListener({ Core.editPlaylist(key, .remove, pid, tid) }) { ok in
            guard ok else {
                self.showNotice(L("Couldn't remove"), L("The track stayed in the playlist."))
                return
            }
            let rows = page.tracks.filter { $0.id != tid }
            guard rows.count < page.tracks.count else { return } // read again meanwhile
            let ordered = page.order != nil && rows.count == page.tracks.count - 1
            self.show(rows, in: page)
            if ordered { self.allowMoves(in: page, since: self.accountEpoch) }
        }
    }

    func refreshOfflineIDs() {
        reloadOfflineIDs(force: true)
    }

    func removeCached(_ id: String) {
        Task.detached {
            _ = Core.cacheRemove(id)
            await MainActor.run { self.cacheChanged() }
        }
    }

    func clearCache() {
        Task.detached {
            _ = Core.cacheClear()
            await MainActor.run { self.cacheChanged() }
        }
    }

    func setCacheMB(_ mb: Int) {
        Task.detached {
            _ = Core.setMediaCacheMB(mb)
            await MainActor.run { self.cacheChanged() }
        }
    }

    // Settings changed what is stored, or how much can be: the saved lists read it again.
    private func cacheChanged() {
        cacheChanges += 1
        refreshOfflineIDs()
    }

    // force reads even when the counter has not moved (a profile switch just
    // cleared the set). A commit during the read is not published.
    private func reloadOfflineIDs(force: Bool) {
        let version = Core.cacheVersion
        if !force && version == lastCacheVersion { return }
        cacheReloadGen += 1
        let gen = cacheReloadGen
        if !force { lastCacheVersion = version }
        forListener({ (Core.cacheVersion, Core.cacheJSON(), Core.cacheVersion) }) { seen, cache, after in
            guard gen == self.cacheReloadGen else { return }
            if after != seen {
                self.lastCacheVersion = -1
                return
            }
            self.lastCacheVersion = seen
            self.applyCache(cache)
        }
    }

    private func applyCache(_ cache: CacheSnapshot?) {
        cacheSnapshot = cache
        offlineIDs = Set(cache?.tracks.map(\.id) ?? [])
        // The No-Internet screen lists the same songs, so a removal made in
        // Settings while offline leaves it too.
        if offlineMode { offlineTracks = cache?.tracks.map(\.asTrack) ?? [] }
    }

    // Drop everything of the previous listener from the UI: the queue, the
    // library, likes, resume, what they searched for, what they listened to and
    // what was open. The one place that does it, for a login, a profile switch and
    // a sign-out alike; results still on their way for that listener are dropped
    // when they arrive (forListener), so what waits for them ends here too. Does not
    // push the queue into the engine, and does not touch resume.json.
    private func isolateListenerUI() {
        leaveFlow()
        endFlowQueue()
        listenerGen += 1
        busy = false
        homeLoading = false
        historyLoading = false
        profilesLoading = false
        castEditInFlight = false
        autoplayBusy = false
        autoplayAsk = false
        autoplayEndedID = ""
        panel = nil
        songSheet = nil
        showProfiles = false
        showDevicePicker = false
        showPairingPrompt = false
        pairingAddr = ""
        noticeTitle = nil
        setDownloadStatus(nil)
        lyricsTrackID = nil
        currentLyrics = nil
        lyricsLoading = false
        listenerKey = ""
        savedOwner = ""
        saveRequest = nil
        saveNames = [:]
        recommendations?.close()
        recommendations = nil
        playlistForm = nil
        deleteTarget = nil
        playlistPicker?.close()
        playlistPicker = nil
        library = nil
        libraryLoading = false
        libraryFailed = false
        query = ""
        clearSearch()
        recentSearches = []
        cancelPodcastSearch()
        podcastShelf = nil
        podcastSaving = false
        podcastFeedLoading = false
        podcastLibraryLoading = false
        podcastTab = .shows
        podcastQuery = ""
        podcasts = []
        historyEntries = []
        historyStats = nil
        chartAlbums = []
        chartArtists = []
        chartPlaylists = []
        profiles = []
        queue = []
        queueIndex = 0
        queueSynced = false
        hasPlayed = false
        current = nil
        state = .stopped
        positionMs = 0
        durationMs = 0
        playingEpisode = false
        preloadedID = nil
        tracks = []
        likedIDs = []
        likesUnderWay = 0
        likesOutdated = false
        playlists = []
        homeData = nil
        homeSections = nil
        homeSectionsAskedAt = nil
        resumeOffer = nil
        offlineIDs = []
        cacheSnapshot = nil
        path = []
        lastCacheVersion = -1
        cacheReloadGen += 1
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

    // MARK: speed of podcast episodes (kept by the engine)

    static let episodeSpeeds = [0.5, 0.75, 1, 1.25, 1.5, 1.75, 2]
    static func speedText(_ speed: Double) -> String { speed.formatted() + "×" }

    /// An episode plays here, so its speed can be changed. A device has its own.
    var hasEpisodeSpeed: Bool { playingEpisode && !isConnectedRemote }

    func setEpisodeSpeed(_ speed: Double) {
        Core.setEpisodeSpeed(speed)
        syncEpisodeSpeed()
    }

    private func syncEpisodeSpeed() {
        let speed = Core.episodeSpeed
        guard speed != episodeSpeed else { return }
        episodeSpeed = speed
        nowPlaying.updatePlayback(state: state, positionMs: positionMs, durationMs: durationMs)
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
        if refusedByDevice() { return }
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
        endFlowQueue()
        let q = queue
        let i = queueIndex
        queueSynced = true
        queuePushInFlight = true
        Task.detached {
            // DZQueueSet writes this Mac's queue. It does not replace the peer,
            // so the album this Mac is sending survives a cast.
            Core.queueSet(q)
            Core.queueSetIndex(i)
            let ver = Core.queueVersion
            await MainActor.run {
                if !self.isConnectedRemote { self.seenQueueVersion = ver }
                self.queuePushInFlight = false
            }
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
        guard queueIndex >= 0, queueIndex < queue.count, !refusedByDevice() else { return }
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
    /// Replays the current episode, or the current queue row. Toggle-pause does
    /// not restart an errored stream.
    func retryPlayback() {
        if playingEpisode, let t = current {
            playEpisode(t)
            return
        }
        playCurrent()
    }

    func togglePause() {
        if state == .errored {
            retryPlayback()
            return
        }
        if state == .playing { state = .paused }
        else if state == .paused { state = .playing }
        Task.detached { Core.togglePause() }
    }

    // A connected player of the tailnet plays its own queue: Next and Previous move
    // it there, and it takes no songs from here.
    var deviceHasOwnMusic: Bool { isConnectedRemote && Core.connectedOwnMusic }

    private func refusedByDevice() -> Bool {
        guard deviceHasOwnMusic else { return false }
        showNotice(L("This player chooses its own songs"),
                   L("Over Tailscale you control what a player is playing. Choose the songs on the player itself."))
        return true
    }

    func next() {
        if deviceHasOwnMusic { Task.detached { Core.deviceNext() }; return }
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
        if deviceHasOwnMusic { Task.detached { Core.devicePrev() }; return }
        guard !queue.isEmpty else { return }
        if queueIndex > 0 { queueIndex -= 1 }
        syncQueueIndexToEngine()
        playCurrent()
    }

    // MARK: queue editing (Up-Next editor)

    // Locally, an edit mutates the list playback walks and mirrors it with
    // DZQueueSet. While casting, the sheet's rows are the other device. Those
    // edits run off the main thread and the sheet re-reads that device. The
    // list this Mac sends is left alone.

    private enum CastEdit {
        case remove(Int)
        case move([(Int, Int)])
        case insert(Track)
        case add(String)
        case jump(Int)
        case clear(count: Int, current: Int)
    }

    nonisolated private static func applyCast(_ edit: CastEdit) {
        switch edit {
        case .remove(let i):
            Core.queueRemove(i)
        case .move(let pairs):
            for pair in pairs { Core.queueMove(from: pair.0, to: pair.1) }
        case .insert(let track):
            Core.queueInsertNext(track)
        case .add(let id):
            Core.queueAdd(id)
        case .jump(let i):
            Core.queueJump(i)
        case .clear(let n, let cur):
            if cur < 0 {
                if n > 0 {
                    for i in stride(from: n - 1, through: 0, by: -1) { Core.queueRemove(i) }
                }
            } else if n > cur {
                for i in stride(from: n - 1, to: cur, by: -1) { Core.queueRemove(i) }
            }
        }
    }

    // A refused edit leaves the id sequence unchanged. A jump only moves the
    // cursor, so that one also checks the index. `expect` is the id sequence a
    // drag should land on.
    private func startCastEdit(_ edit: CastEdit, expect: [String]? = nil, indexOnly: Bool = false) {
        guard !castEditInFlight else {
            setDownloadStatus(L("Couldn't update the queue"))
            return
        }
        castEditInFlight = true
        let before = castQueue.map(\.id)
        let beforeIndex = castQueueIndex
        forListener({ () -> Core.QueueSnapshot? in
            Self.applyCast(edit)
            return Core.queueJSON()
        }) { snap in
            self.castEditInFlight = false
            guard let snap else {
                self.setDownloadStatus(L("Couldn't update the queue"))
                return
            }
            let after = snap.tracks.map(\.id)
            self.castQueue = snap.tracks
            self.castQueueIndex = snap.index
            self.seenQueueVersion = snap.version
            let refused: Bool
            if let expect {
                refused = after != expect
            } else if indexOnly {
                refused = after == before && snap.index == beforeIndex
            } else {
                refused = after == before
            }
            if refused { self.setDownloadStatus(L("Couldn't update the queue")) }
        }
    }

    // SwiftUI's destination is an index in the list before the removal. The
    // engine move takes the index the row lands on.
    private func castMoves(from source: IndexSet, to destination: Int, ids: [String]) -> (moves: [(Int, Int)], expect: [String])? {
        var work = ids
        let moving = source.sorted().compactMap { $0 >= 0 && $0 < work.count ? work[$0] : nil }
        guard moving.count == source.count else { return nil }
        for i in source.sorted(by: >) { work.remove(at: i) }
        let dest = destination - source.filter { $0 < destination }.count
        guard dest >= 0, dest <= work.count else { return nil }
        work.insert(contentsOf: moving, at: dest)
        var current = ids
        var moves: [(Int, Int)] = []
        for i in 0..<work.count where current[i] != work[i] {
            guard let j = current[i...].firstIndex(of: work[i]) else { return nil }
            moves.append((j, i))
            let item = current.remove(at: j)
            current.insert(item, at: i)
        }
        return (moves, work)
    }

    // Tap-to-jump: start the queue row at `i`.
    func jumpToQueueIndex(_ i: Int) {
        if radioPage?.loading == true { radioPage = nil }
        if isConnectedRemote {
            guard i >= 0, i < castQueue.count, i != castQueueIndex else { return }
            startCastEdit(.jump(i), indexOnly: true)
            return
        }
        guard i >= 0, i < queue.count else { return }
        queueIndex = i
        syncQueueIndexToEngine()
        playCurrent()
    }

    // Remove the queue row at `i`. The currently-playing row is never removed (the
    // audio would outlive the queue) — the editor hides remove on it, and this
    // guards it too.
    func removeFromQueue(at i: Int) {
        if isConnectedRemote {
            guard i >= 0, i < castQueue.count, i != castQueueIndex else { return }
            startCastEdit(.remove(i))
            return
        }
        guard i >= 0, i < queue.count, i != queueIndex else { return }
        queue.remove(at: i)
        if i < queueIndex { queueIndex -= 1 }
        syncQueueToEngine()
        reconcilePreload()
    }

    // Drag-to-reorder. The cursor follows its row, not its track id: the same
    // song can be queued twice.
    func moveQueue(from source: IndexSet, to destination: Int) {
        if isConnectedRemote {
            guard let plan = castMoves(from: source, to: destination, ids: castQueue.map(\.id)),
                  !plan.moves.isEmpty else { return }
            startCastEdit(.move(plan.moves), expect: plan.expect)
            return
        }
        var order = Array(queue.indices)
        order.move(fromOffsets: source, toOffset: destination)
        queue.move(fromOffsets: source, toOffset: destination)
        queueIndex = order.firstIndex(of: queueIndex) ?? queueIndex
        syncQueueToEngine()
        reconcilePreload()
    }

    // "Play next": splice `track` in right after the playing row. With nothing
    // queued yet, just start it.
    func playNext(_ track: Track) {
        if isConnectedRemote {
            guard !castQueue.isEmpty else { play(track, in: [track]); return }
            startCastEdit(.insert(track))
            return
        }
        guard !queue.isEmpty else { play(track, in: [track]); return }
        queue.insert(track, at: min(queueIndex + 1, queue.count))
        syncQueueToEngine()
        reconcilePreload()
    }

    // "Add to queue": append `track` to the end (or start it if the queue's empty).
    func addToQueue(_ track: Track) {
        if isConnectedRemote {
            guard !castQueue.isEmpty else { play(track, in: [track]); return }
            startCastEdit(.add(track.id))
            return
        }
        guard !queue.isEmpty else { play(track, in: [track]); return }
        queue.append(track)
        syncQueueToEngine()
        reconcilePreload()
    }

    // "Clear": drop everything but the currently-playing track so playback keeps
    // going with an empty up-next. Empties the queue outright when nothing plays.
    func clearQueue() {
        if isConnectedRemote {
            guard castQueue.count > 1 || castQueueIndex < 0 else { return }
            startCastEdit(.clear(count: castQueue.count, current: castQueueIndex))
            return
        }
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

    // Pull one snapshot when the engine's queue version moves. While casting
    // that snapshot is the other device and only the sheet adopts it. Locally
    // it replaces the list and the cursor together, and does not start playback.
    // Returns true when the local list's ids changed, so the now-playing
    // follow does not first-id-match over the snapshot's index.
    private func adoptEngineQueueIfNeeded() -> Bool {
        if isConnectedRemote {
            guard !castEditInFlight else { return false }
            let ver = Core.queueVersion
            guard ver != seenQueueVersion, let snap = Core.queueJSON() else { return false }
            castQueue = snap.tracks
            castQueueIndex = snap.index
            seenQueueVersion = snap.version
            return false
        }
        guard !queuePushInFlight else { return false }
        let ver = Core.queueVersion
        guard ver != seenQueueVersion, let snap = Core.queueJSON() else { return false }
        let sameIDs = snap.tracks.map(\.id) == queue.map(\.id)
        if !sameIDs || snap.index != queueIndex || (snap.tracks.isEmpty && !queue.isEmpty) {
            queue = snap.tracks
            if snap.tracks.isEmpty {
                queueIndex = 0
            } else if snap.index >= 0, snap.index < snap.tracks.count {
                queueIndex = snap.index
            } else {
                queueIndex = 0
            }
            queueSynced = !snap.tracks.isEmpty
            reconcilePreload()
        }
        seenQueueVersion = snap.version
        return !sameIDs
    }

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
        reloadOfflineIDs(force: false)
        let s = Core.state
        positionMs = Core.positionMs
        // Each of these draws the whole window again: only when it has changed.
        let duration = Core.durationMs
        if duration != durationMs { durationMs = duration }
        // Only re-publish to the OS when the playback state actually changes —
        // the system extrapolates elapsed time from the rate between pushes.
        if s != lastState {
            lastState = s
            nowPlaying.updatePlayback(state: s, positionMs: positionMs, durationMs: durationMs)
        }
        if s != state { state = s }
        let format = Core.format
        if format != outputFormat { outputFormat = format }
        let preview = Core.isPreview()
        if preview != isPreview { isPreview = preview }
        syncEpisodeSpeed()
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
        // Next and Previous in the menu follow a device that plays its own music.
        if deviceHasOwnMusic != hadOwnMusic { hadOwnMusic = deviceHasOwnMusic }
        // Casting truth: another client (or a dropped remote) can change the
        // routed device out from under us, so mirror the engine's connected
        // device each tick — this drives the "Playing on <device>" chip and keeps
        // the Connect button's active state honest.
        let dev = Core.connectedDevice
        if dev != connectedDeviceAddr {
            connectedDeviceAddr = dev
            seenQueueVersion = -1
            if dev.isEmpty {
                castQueue = []
                castQueueIndex = -1
            }
        }
        let adoptedContent = adoptEngineQueueIfNeeded()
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
            if !adoptedContent, !isConnectedRemote, queueSynced, !playingEpisode,
               let idx = queue.firstIndex(where: { $0.id == npID }) {
                queueIndex = idx
                reconcilePreload()
            }
        }
        lastEngineTruthID = npID
        refillFlow()
        let f = Core.finishedCount
        if f != lastFinished {
            lastFinished = f
            handleAdvance()
        }
        let miss = Core.autoplayMissCount
        if miss != lastAutoplayMiss {
            lastAutoplayMiss = miss
            if miss > 0 { showNotice(L("Couldn't find similar tracks"), "") }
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
        if playingEpisode {
            refreshPodcasts(feed: showsLatestEpisodes)
            return
        }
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
            let before = queueIndex
            let count = queue.count
            next()
            // Repeat-all of a single row leaves the index put and already replayed.
            if queueIndex == before && queue.count == count && repeatMode != .all {
                considerAutoplay()
            }
        }
    }

    // A natural end whose next() did not move. The Next button does not call this.
    private func considerAutoplay() {
        if autoplayAsk || autoplayBusy || playingEpisode || isConnectedRemote || Core.sleepEndOfTrack() { return }
        guard queueIndex >= 0, queueIndex < queue.count else { return }
        let seed = queue[queueIndex]
        let offer = Core.autoplayOffer
        if !offer.isEmpty || (!Core.autoplay && !Core.autoplayOffered) {
            autoplayEndedID = seed.id
            autoplayAsk = true
            return
        }
        if Core.autoplay { startSimilar(seed) }
    }

    func acceptAutoplay() {
        autoplayClosing = true
        autoplayAsk = false
        let ended = autoplayEndedID
        autoplayEndedID = ""
        // Settings can clear the offer while this question is open. An empty
        // id starts nothing, so Play reads it again.
        let offer = Core.autoplayOffer
        if !offer.isEmpty {
            Core.answerAutoplay(true)
        } else {
            Core.setAutoplay(true)
            if !ended.isEmpty, queueIndex >= 0, queueIndex < queue.count, queue[queueIndex].id == ended {
                startSimilar(queue[queueIndex])
            }
        }
        autoplayClosing = false
    }

    func declineAutoplay() {
        if autoplayClosing || !autoplayAsk { return }
        autoplayAsk = false
        autoplayEndedID = ""
        Core.answerAutoplay(false)
    }

    private func startSimilar(_ seed: Track) {
        if autoplayBusy || seed.id.isEmpty { return }
        autoplayBusy = true
        let seedID = seed.id
        forListener({ Core.trackMix(seedID) ?? [] }) { mix in
            self.autoplayBusy = false
            guard self.queueIndex >= 0, self.queueIndex < self.queue.count,
                  self.queue[self.queueIndex].id == seedID else { return }
            let have = Set(self.queue.map(\.id))
            let fresh = mix.filter { !$0.id.isEmpty && !have.contains($0.id) }
            guard !fresh.isEmpty else {
                self.showNotice(L("Couldn't find similar tracks"), "")
                return
            }
            let at = self.queue.count
            self.queue.append(contentsOf: fresh)
            self.queueIndex = at
            self.syncQueueToEngine()
            self.playCurrent()
        }
    }
}
