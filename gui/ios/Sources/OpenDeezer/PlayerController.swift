import AVFoundation
import Foundation
import MediaPlayer
import UIKit

/// Repeat modes mirrored from the engine's `SetRepeat` (0 off, 1 all, 2 one).
enum RepeatMode: Int, CaseIterable {
    case off = 0, all = 1, one = 2

    var systemImage: String {
        switch self {
        case .off: return "repeat"
        case .all: return "repeat"
        case .one: return "repeat.1"
        }
    }

    var accessibilityValue: String {
        switch self {
        case .off: return String(localized: "Off")
        case .all: return String(localized: "Repeat All")
        case .one: return String(localized: "Repeat One")
        }
    }

    /// The lock-screen / Control-Center repeat type this mode maps to.
    var mpRepeatType: MPRepeatType {
        switch self {
        case .off: return .off
        case .all: return .all
        case .one: return .one
        }
    }

    /// Maps the engine's string mode ("off"|"all"|"one") back to a case.
    init(engine s: String) {
        switch s {
        case "all": self = .all
        case "one": self = .one
        default: self = .off
        }
    }

    /// Maps a lock-screen repeat command's type to a case.
    init(mp type: MPRepeatType) {
        switch type {
        case .all: self = .all
        case .one: self = .one
        default: self = .off
        }
    }
}

/// Owns the play queue and mirrors the Go engine's transport state for the UI.
/// Polls `OdmobileFinishedCount()` every 0.4s to notice track completion (the
/// engine has no completion callback across the gomobile boundary) and drives
/// auto-advance client-side, honoring shuffle/repeat — the same pattern the
/// desktop/Android GUIs use.
@MainActor
final class PlayerController: ObservableObject {
    static let shared = PlayerController()

    @Published private(set) var queue: [Track] = [] { didSet { savedQueueRevision &+= 1 } }
    /// One id per queue row. Stable across a drag, so Up Next does not key rows
    /// by their position. Kept parallel to `queue`.
    @Published private(set) var queueOccurrences: [UUID] = []
    @Published private(set) var currentIndex: Int? { didSet { savedQueueRevision &+= 1 } }
    @Published private(set) var current: Track?
    enum AutoplayPrompt: Equatable { case offer, missing, ownSongs }
    @Published var autoplayPrompt: AutoplayPrompt?
    private var autoplayBusy = false
    private var autoplayClosing = false
    @Published private(set) var state: PlayerState = .stopped
    @Published private(set) var positionMs: Int64 = 0
    @Published private(set) var durationMs: Int64 = 0
    @Published var isShuffle = false {
        didSet {
            // Reconciling from engine truth (B1): don't echo the value straight
            // back to the engine or re-arm — just reflect it.
            guard !applyingEngineState else { return }
            // Hold off reconciling for a beat so the optimistic value isn't
            // reverted before the engine (or, while casting, the remote host)
            // confirms the change.
            suppressModeReconcileUntil = Date().addingTimeInterval(Self.modeReconcileGrace)
            let on = isShuffle
            Task { await Engine.setShuffle(on) }
            // Shuffle changes what "next" means: re-arm (or discard) the preload.
            armPreload()
        }
    }
    @Published private(set) var repeatMode: RepeatMode = .off
    @Published private(set) var formatLabel: String = ""
    /// Set while `tick()` reconciles isShuffle/repeatMode from the engine so the
    /// isShuffle didSet doesn't loop the reconciled value back to the engine.
    private var applyingEngineState = false
    /// Reconciliation pauses until this instant after a local shuffle/repeat
    /// write, so the optimistic value survives until the engine confirms it.
    private var suppressModeReconcileUntil: Date?
    private static let modeReconcileGrace: TimeInterval = 1.5
    /// True when the engine fell back to Deezer's 30-second preview for the
    /// current track (rare — Free normally streams the full 128 kbps track).
    @Published private(set) var isPreview = false
    @Published private(set) var episodeSpeed = 1.0 // for every episode; the engine keeps it
    @Published private(set) var artwork: UIImage?
    @Published private(set) var connectedDeviceAddr: String = ""
    /// Friendly name of the routed Connect device, captured when we connect so
    /// the Now Playing "Playing on <device>" banner can name it (the engine only
    /// exposes the addr). Cleared when routing goes back to local.
    @Published private(set) var connectedDeviceName: String = ""
    /// The connected device plays its own queue, which it does not tell. Ours waits.
    @Published private(set) var deviceHasOwnMusic = false
    @Published private(set) var volume: Double = Engine.volume()

    var isPlaying: Bool { state == .playing }
    var hasNowPlaying: Bool { current != nil }
    /// An episode has no queue.
    var currentIsSong: Bool { current != nil && (currentIndex != nil || deviceHasOwnMusic) }
    /// A human label for the routed device: its name if we captured one, else
    /// the raw host:port address.
    var connectedDeviceLabel: String {
        connectedDeviceName.isEmpty ? connectedDeviceAddr : connectedDeviceName
    }
    var canGoNext: Bool {
        if deviceHasOwnMusic { return true }
        guard let currentIndex, !queue.isEmpty else { return false }
        return (isShuffle && queue.count > 1) || repeatMode == .all || currentIndex < queue.count - 1
    }

    private var timer: Timer?
    private var lastFinished = 0
    /// CacheVersion at the last badge reload. -1 reloads on the first tick.
    private var lastCacheVersion: Int64 = -1
    /// Last engine queue version adopted. -1 adopts on the first quiet tick.
    private var lastQueueVersion: Int64 = -1
    // A local edit may still be waiting for its engine version.
    private var savedQueueRevision = 0
    func savedPlaybackGuard() -> () -> Bool {
        let revision = savedQueueRevision
        let version = Engine.queueVersion()
        return { [weak self] in
            guard let self else { return false }
            return self.savedQueueRevision == revision && !self.queuePushInFlight &&
                self.connectedDeviceAddr.isEmpty && Engine.queueVersion() == version
        }
    }

    /// Our own SetQueueJSON is in flight. Adoption must not replace it with
    /// the snapshot from before the write.
    private var queuePushInFlight = false
    // Gapless: id of the queue track armed engine-side via Engine.preload, or
    // nil when nothing is armed. When the armed track matches the deterministic
    // next entry at a track boundary, tick() advances the UI pointer without
    // re-issuing a play (the engine already swapped into the preloaded stream).
    private var preloadedId: String?
    private var artworkToken = 0
    private var playbackToken = 0
    private var playbackRequestPending = false
    private var seekToken = 0
    private var seeking = false
    private var volumeTask: Task<Void, Never>?
    private var wasPlayingBeforeInterruption = false
    private var outputSuspended = false
    private var idleSince: Date?
    /// Set from the sign-out until the next `start()`: the engine ends the session, and the
    /// poll must neither mirror that nor go on to the next song.
    private var suspended = false
    /// Nothing starts and the queue stays as it is: signed out, or another profile is taking
    /// over and would get the song that this one asked for.
    private var closed: Bool { suspended || SessionStore.shared.listenerEpoch == nil }

    /// Keep the OS audio output alive this long after pause/stop so brief
    /// track transitions don't tear it down, then suspend it (the oto queue
    /// otherwise renders silence forever, which keeps the app from ever being
    /// suspended in the background).
    private static let outputIdleGrace: TimeInterval = 5

    private init() {
        configureRemoteCommandCenter()
        observeAudioSessionNotifications()
    }

    /// Starts the 0.4s poll loop; call once the engine is logged in, or before
    /// playing cached songs from the No-Internet screen.
    func start() {
        guard timer == nil || suspended else { return } // a song may play on from there
        lastFinished = Engine.finishedCount()
        suspended = false
        guard timer == nil else { return }
        let t = Timer(timeInterval: 0.4, repeats: true) { [weak self] _ in
            Task { @MainActor in self?.tick() }
        }
        RunLoop.main.add(t, forMode: .common)
        timer = t
    }

    // MARK: - Local Flow queue

    @Published private(set) var playingMix: FlowPage?
    private(set) var flowEdit = UUID()
    private var installingMix: String?

    func ownsFlow(_ page: FlowPage) -> Bool {
        page.id == playingMix?.id || page.id == installingMix
    }

    func beginFlowInstall(_ page: FlowPage) -> UUID {
        starts += 1
        flowEdit = UUID()
        installingMix = page.id
        return flowEdit
    }

    func finishFlowInstall(_ page: FlowPage) {
        if installingMix == page.id { installingMix = nil }
    }

    private var refillHandle: String?
    private var refillIndex: Int?
    private var cursorWrite: UUID?
    private var flowDrained = false

    // Invalidate pending activation even when two queues have identical IDs.
    private func retireFlow() {
        flowEdit = UUID()
        installingMix = nil
        playingMix?.close()
        playingMix = nil
        refillHandle = nil
        refillIndex = nil
        cursorWrite = nil
        flowDrained = false
    }

    func installFlow(_ page: FlowPage, snapshot: FlowQueueSnapshot, version: Int64,
                     index: Int, trackID: String, edit: UUID) -> Bool {
        guard !closed, edit == flowEdit, installingMix == page.id, page.current, Engine.connectedDevice().isEmpty,
              snapshot.version == version, snapshot.index == index, Engine.flowCursor == index,
              snapshot.tracks.indices.contains(index), snapshot.tracks[index].id == trackID,
              Engine.flowVersion == version else { return false }
        retireFlow()
        var installed = page
        installed.version = version
        playingMix = installed
        replaceQueue(snapshot.tracks)
        lastQueueVersion = version
        currentIndex = index
        // Activation has already installed these rows. A second setter would
        // remove the native session, even with exactly the same track IDs.
        playCurrent()
        return true
    }

    func jumpInFlow(_ page: FlowPage, index: Int) -> Bool {
        guard let active = playingMix, active.id == page.id, active.current,
              queue.indices.contains(index), connectedDeviceAddr.isEmpty,
              Engine.connectedDevice().isEmpty, active.version == Engine.flowVersion else { return false }
        jumpToQueueIndex(index)
        return true
    }

    private func refillFlow() {
        guard installingMix == nil, let active = playingMix, let version = active.version, refillHandle == nil else { return }
        guard active.current, connectedDeviceAddr.isEmpty else { retireFlow(); return }
        if Engine.flowVersion != version {
            adoptChangedQueue(active)
            return
        }
        guard !flowDrained, !playbackRequestPending, state == .playing, !isShuffle, repeatMode == .off,
              let index = currentIndex, queue.indices.contains(index), queue.count - index <= 3,
              cursorWrite == nil else {
            refillIndex = nil
            return
        }
        guard refillIndex != index else { return }
        refillIndex = index
        refillHandle = active.id
        Task {
            let reply = await active.request(.init(action: "next", version: version))
            guard playingMix?.id == active.id, refillHandle == active.id else { return }
            defer { if refillHandle == active.id { refillHandle = nil } }
            guard active.current, connectedDeviceAddr.isEmpty else { retireFlow(); return }
            switch reply?.status {
            case "busy", "paused":
                // Wait for a new cursor or playback-mode transition, not the next poll.
                if currentIndex != index { refillIndex = nil }
                return
            case "ok":
                guard let installed = reply?.version, let snapshot = await Engine.flowSnapshot(),
                      playingMix?.id == active.id, active.current, connectedDeviceAddr.isEmpty,
                      snapshot.version == installed, Engine.flowVersion == installed,
                      snapshot.tracks.count > queue.count, snapshot.tracks.indices.contains(snapshot.index)
                else {
                    if playingMix?.id == active.id { adoptChangedQueue(active) }
                    return
                }
                // A just-issued gapless advance may still be syncing its cursor.
                // Never move it back to the position where the request began.
                let cursor = cursorWrite == nil ? Engine.flowCursor : currentIndex ?? snapshot.index
                guard snapshot.tracks.indices.contains(cursor), Engine.flowVersion == installed else {
                    adoptChangedQueue(active)
                    return
                }
                playingMix?.version = installed
                replaceQueue(snapshot.tracks)
                lastQueueVersion = installed
                currentIndex = cursor
                if current?.id == queue[cursor].id && state == .playing && !playbackRequestPending {
                    armPreload()
                }
            default:
                if Engine.flowVersion != version || reply?.status == "listener" || reply?.status == "changed" {
                    adoptChangedQueue(active)
                } else {
                    // Preserve the playable tail. Never retry a failed or empty read on every tick.
                    flowDrained = true
                }
            }
        }
    }

    private func adoptChangedQueue(_ old: FlowPage) {
        let version = Engine.flowVersion
        retireFlow()
        guard old.current, connectedDeviceAddr.isEmpty, old.version != version else { return }
        let edit = flowEdit
        Task {
            guard let snapshot = await Engine.flowSnapshot(), edit == flowEdit, old.current,
                  Engine.flowVersion == version, snapshot.version == version, connectedDeviceAddr.isEmpty,
                  snapshot.tracks.isEmpty || snapshot.tracks.indices.contains(snapshot.index) else { return }
            replaceQueue(snapshot.tracks)
            lastQueueVersion = snapshot.version
            currentIndex = queue.isEmpty ? nil : snapshot.index
            if !playbackRequestPending && state == .playing { armPreload() }
        }
    }

    private func tick() {
        if closed {
            // Still let the OS audio output go idle, or iOS never suspends the app.
            updateOutputSuspension()
            return
        }
        let version = Engine.cacheVersion()
        if version != lastCacheVersion {
            lastCacheVersion = version
            Task {
                let published = await DownloadStore.shared.refreshOfflineIDs()
                // The read can lose to a commit that landed while it ran.
                // A discarded read did not touch the badges; load them again.
                if !published || Engine.cacheVersion() != version { lastCacheVersion = -1 }
            }
        }
        if !playbackRequestPending {
            state = PlayerState(rawValue: Engine.state()) ?? .stopped
            if !seeking { positionMs = Engine.positionMS() }
            // The engine reports 0 for podcast episodes; fall back to the
            // client-known duration so the scrubber / lock screen stay usable.
            let engineDuration = Engine.durationMS()
            durationMs = engineDuration > 0 ? engineDuration : (current?.durationMs ?? 0)
            formatLabel = Engine.format()
            isPreview = current != nil && Engine.isPreview()
        }
        let addr = Engine.connectedDevice()
        connectedDeviceAddr = addr
        syncEpisodeSpeed()
        followDevice()
        // The Connect device's volume, or ours if a remote changed it.
        if volumeTask == nil, volume != Engine.volume() { volume = Engine.volume() }
        // Routing dropped back to local (e.g. the engine disconnected): forget
        // the captured device name so the casting banner disappears cleanly.
        if addr.isEmpty { connectedDeviceName = "" }
        // B1: reflect the engine's shuffle/repeat truth — its own queue locally,
        // or the routed remote host's snapshot while casting / driven externally.
        reconcileTransportModes()

        // A remote edit or Next lands here before the finish counter, so this
        // phone does not play the next song from a queue the remote replaced.
        // A missed snapshot holds this tick's finish advance. The old rows
        // stay, and the next tick reads the version again.
        if installingMix != nil { return }
        let heldForQueue = refillHandle == nil && cursorWrite == nil && !playbackRequestPending && !queuePushInFlight && connectedDeviceAddr.isEmpty
            && adoptEngineQueueIfChanged()

        let finished = Engine.finishedCount()
        if playbackRequestPending {
            lastFinished = finished
        } else if !heldForQueue && finished != lastFinished {
            lastFinished = finished
            // Gapless: if the deterministic next track was preloaded and the
            // engine kept playing across the boundary, it already swapped into
            // it — advance the UI pointer without re-issuing a play (which
            // would cut the audio for a full network re-resolve). Any other
            // outcome (preload failed/cleared, engine stopped, mode changed)
            // falls back to the plain advance.
            if let n = deterministicNextIndex(), let armed = preloadedId,
               queue.indices.contains(n), queue[n].id == armed,
               PlayerState(rawValue: Engine.state()) == .playing {
                seamlessAdvance(to: n)
            } else {
                advance(auto: true)
            }
        }
        refillFlow()
        updateOutputSuspension()
        updateNowPlayingInfo()
    }

    // MARK: - Queue control

    /// Shows the song of a connected device that plays its own queue, and ours again
    /// once it is let go of.
    private func followDevice() {
        let ownMusic = !connectedDeviceAddr.isEmpty && Engine.connectedOwnMusic()
        guard ownMusic || deviceHasOwnMusic else { return }
        if ownMusic != deviceHasOwnMusic { deviceHasOwnMusic = ownMusic }
        let row = currentIndex.flatMap { queue.indices.contains($0) ? queue[$0] : nil }
        let track = ownMusic ? Engine.deviceTrack() : row
        guard track != current else { return }
        current = track
        loadArtwork(url: track?.artworkUrl ?? "")
    }

    /// The connected player takes no songs from here: say so, and leave the queue as it is.
    private func refusedByDevice() -> Bool {
        guard deviceHasOwnMusic else { return false }
        autoplayPrompt = .ownSongs
        return true
    }

    func play(_ track: Track, in tracks: [Track]? = nil) {
        if closed || refusedByDevice() { return }
        starts += 1
        let list = tracks ?? [track]
        let idx = list.firstIndex(of: track) ?? 0
        replaceQueue(list)
        currentIndex = idx
        playCurrent()
        syncEngineQueue()
    }

    func playQueue(_ tracks: [Track], startAt index: Int = 0) {
        guard !closed, !tracks.isEmpty, !refusedByDevice() else { return }
        starts += 1
        replaceQueue(tracks)
        currentIndex = min(max(index, 0), tracks.count - 1)
        playCurrent()
        syncEngineQueue()
    }

    func playEpisode(_ episode: Episode) {
        if closed || refusedByDevice() { return }
        starts += 1
        replaceQueue([])
        currentIndex = nil
        // Episodes empty the queue, so any armed next-track preload is stale.
        preloadedId = nil
        Task { await Engine.clearPreload() }
        // Mirror the now-empty queue to the engine (podcasts aren't queue items).
        syncEngineQueue()
        current = Track(episode: episode)
        seekToken += 1
        seeking = false
        positionMs = 0
        durationMs = episode.durationMs
        state = .loading
        formatLabel = ""
        isPreview = false
        loadArtwork(url: episode.artworkUrl)
        // Re-baseline so a finish from the previous track landing in the same
        // poll window doesn't trigger a spurious advance.
        lastFinished = Engine.finishedCount()
        beginAudioPlayback()
        playbackToken += 1
        let token = playbackToken
        playbackRequestPending = true
        Task {
            let started = await Engine.playEpisode(id: episode.id, durationMs: episode.durationMs)
            guard token == playbackToken else { return }
            // On a start the engine supplies the baseline: read here, the counter
            // could already include this track's own end, and that step would be lost.
            lastFinished = started ? Engine.playFinishedBase() : Engine.finishedCount()
            playbackRequestPending = false
            state = started ? (PlayerState(rawValue: Engine.state()) ?? .loading) : .errored
        }
    }

    private func playCurrent() {
        guard let idx = currentIndex, queue.indices.contains(idx) else { return }
        let track = queue[idx]
        current = track
        seekToken += 1
        seeking = false
        loadArtwork(url: track.artworkUrl)
        positionMs = 0
        durationMs = track.durationMs
        state = .loading
        formatLabel = ""
        isPreview = false
        // A full play discards any armed preload engine-side; forget ours too
        // so armPreload() re-arms (or clears) from scratch once the start lands.
        preloadedId = nil
        // Re-baseline so a finish from the previous track landing in the same
        // poll window doesn't trigger a spurious advance past this one.
        lastFinished = Engine.finishedCount()
        beginAudioPlayback()
        playbackToken += 1
        let token = playbackToken
        playbackRequestPending = true
        Task {
            let started = await Engine.play(id: track.id, durationMs: track.durationMs)
            guard token == playbackToken else { return }
            // On a start the engine supplies the baseline: read here, the counter
            // could already include this track's own end, and that step would be lost.
            lastFinished = started ? Engine.playFinishedBase() : Engine.finishedCount()
            playbackRequestPending = false
            state = started ? (PlayerState(rawValue: Engine.state()) ?? .loading) : .errored
            // Gapless: arm the deterministic next track once this one is live.
            if started { armPreload() }
        }
    }

    // MARK: - Gapless preload

    /// True when the engine performs a seamless boundary swap (gapless or
    /// crossfade) — the only modes where preloading the next track pays off.
    private var seamless: Bool { Engine.gapless() || Engine.crossfadeMS() > 0 }

    /// The queue position tick() will advance to when the current track ends
    /// naturally, or nil when it isn't knowable up front (shuffle, repeat-one,
    /// end of queue without repeat-all).
    private func deterministicNextIndex() -> Int? {
        guard let idx = currentIndex, !queue.isEmpty, !isShuffle, repeatMode != .one else { return nil }
        if idx + 1 < queue.count { return idx + 1 }
        if repeatMode == .all { return 0 }
        return nil
    }

    /// The track worth preloading, or nil. Never preload while routed to a
    /// Connect remote: the remote streams its own audio, so a local preload
    /// would download a duplicate stream for nothing.
    private func nextTrackForPreload() -> Track? {
        guard seamless, connectedDeviceAddr.isEmpty, let n = deterministicNextIndex() else { return nil }
        return queue[n]
    }

    /// Arms the deterministic next track engine-side (or discards a stale
    /// preload when the upcoming track is no longer knowable). A failed
    /// preload just leaves `preloadedId` nil, so tick() falls back to the
    /// plain full-resolve advance at the boundary.
    private func armPreload() {
        guard !closed else { return }
        let next = nextTrackForPreload()
        if let next {
            guard next.id != preloadedId else { return }
            preloadedId = next.id
            Task {
                let ok = await Engine.preload(id: next.id)
                if !ok, preloadedId == next.id { preloadedId = nil }
            }
        } else if preloadedId != nil {
            preloadedId = nil
            Task { await Engine.clearPreload() }
        }
    }

    /// Advances the UI to `queue[n]` after the engine performed a seamless
    /// swap — the preloaded track is already audible, so no `Engine.play`
    /// re-resolve, no `.loading` flash, then the new next is armed.
    private func seamlessAdvance(to n: Int) {
        currentIndex = n
        let track = queue[n]
        current = track
        seekToken += 1
        seeking = false
        positionMs = 0
        let engineDuration = Engine.durationMS()
        durationMs = engineDuration > 0 ? engineDuration : track.durationMs
        state = .playing
        formatLabel = Engine.format()
        isPreview = Engine.isPreview()
        loadArtwork(url: track.artworkUrl)
        preloadedId = nil
        armPreload()
        // Keep the engine cursor aligned after a gapless promote.
        syncEngineQueueIndex()
        updateNowPlayingInfo()
    }

    /// Replays the current queue row, or the episode that is not in the queue.
    /// Toggle-pause does not restart an errored stream.
    func retryPlayback() {
        if closed || refusedByDevice() { return }
        if let idx = currentIndex, queue.indices.contains(idx) {
            playCurrent()
            return
        }
        guard let track = current else { return }
        playEpisode(Episode(
            id: track.id,
            title: track.name,
            description: "",
            artworkUrl: track.artworkUrl,
            durationMs: track.durationMs,
            releaseDate: "",
            podcastName: track.artistLine
        ))
    }

    func togglePlayPause() {
        guard hasNowPlaying else { return }
        if state == .errored {
            retryPlayback()
            return
        }
        if !isPlaying { beginAudioPlayback() }
        Task { await Engine.togglePause() }
    }
    func pause() {
        guard !suspended else { return }
        Task { await Engine.pause() }
    }
    func resume() {
        guard !suspended else { return }
        beginAudioPlayback()
        Task { await Engine.resume() }
    }

    static let episodeSpeeds = [0.5, 0.75, 1, 1.25, 1.5, 1.75, 2]
    static func speedText(_ speed: Double) -> String { speed.formatted() + "×" }

    /// An episode plays here, so its speed can be changed. A device has its own.
    var hasEpisodeSpeed: Bool { connectedDeviceAddr.isEmpty && current?.isEpisode == true }

    func setEpisodeSpeed(_ speed: Double) {
        Engine.setEpisodeSpeed(speed)
        syncEpisodeSpeed()
    }

    private func syncEpisodeSpeed() {
        let speed = Engine.episodeSpeed()
        guard speed != episodeSpeed else { return }
        episodeSpeed = speed
        updateNowPlayingInfo()
    }

    var canSkipEpisode: Bool {
        connectedDeviceAddr.isEmpty && current?.isEpisode == true && (state == .playing || state == .paused)
    }

    func skipEpisode(_ seconds: Int64) {
        guard canSkipEpisode else { return }
        let target = max(0, positionMs + seconds * 1000)
        seek(to: durationMs > 0 ? min(durationMs, target) : target)
    }

    func seek(to ms: Int64) {
        guard !suspended else { return }
        seekToken += 1
        let token = seekToken
        seeking = true
        positionMs = ms
        Task {
            await Engine.seek(ms: ms)
            if token == seekToken { seeking = false }
        }
    }

    func seek(byMs delta: Int64) {
        guard hasNowPlaying else { return }
        seek(to: min(max(positionMs + delta, 0), max(durationMs, 0)))
    }

    func next() {
        guard !closed else { return }
        if deviceHasOwnMusic {
            Task { await Engine.deviceNext() }
            return
        }
        advance(auto: false)
    }

    func previous() {
        guard !closed else { return }
        if deviceHasOwnMusic {
            Task { await Engine.devicePrev() }
            return
        }
        if positionMs > 3000 || currentIndex == nil {
            seek(to: 0)
            return
        }
        guard let idx = currentIndex, !queue.isEmpty else { return }
        var newIndex = idx - 1
        if newIndex < 0 {
            newIndex = repeatMode == .all ? queue.count - 1 : 0
        }
        currentIndex = newIndex
        playCurrent()
        syncEngineQueueIndex()
    }

    private func advance(auto: Bool) {
        guard !queue.isEmpty, let idx = currentIndex else {
            if auto { stopPlayback() }
            return
        }
        if auto && repeatMode == .one {
            // The engine is Stopped once a track finishes (its decode loop has
            // exited), so seek+resume are no-ops — restart the track instead.
            playCurrent()
            return
        }
        var newIndex: Int
        if isShuffle && queue.count > 1 {
            repeat { newIndex = Int.random(in: 0..<queue.count) } while newIndex == idx
        } else {
            newIndex = idx + 1
        }
        if newIndex >= queue.count {
            guard repeatMode == .all else {
                if auto { considerAutoplay() }
                return
            }
            newIndex = 0
        }
        currentIndex = newIndex
        playCurrent()
        syncEngineQueueIndex()
    }

    // The queue itself has nowhere to go. Similar tracks continue only when
    // the listener asked for that. The rows stay either way.
    private func considerAutoplay() {
        guard connectedDeviceAddr.isEmpty, !Engine.sleepEndOfTrack() else { return }
        guard let idx = currentIndex, queue.indices.contains(idx) else { return }
        let seed = queue[idx]
        if seed.isEpisode { return }
        if Engine.autoplay() {
            refillSimilar(seed)
            return
        }
        if !Engine.autoplayOffered() { autoplayPrompt = .offer }
    }

    func acceptAutoplay() {
        autoplayClosing = true
        autoplayPrompt = nil
        Engine.setAutoplay(true)
        if let idx = currentIndex, queue.indices.contains(idx), !queue[idx].isEpisode {
            refillSimilar(queue[idx])
        }
        autoplayClosing = false
    }

    func declineAutoplay() {
        if autoplayClosing { return }
        guard autoplayPrompt == .offer else {
            autoplayPrompt = nil
            return
        }
        autoplayPrompt = nil
        Engine.markAutoplayOffered()
    }

    private func refillSimilar(_ seed: Track) {
        if autoplayBusy || seed.id.isEmpty || seed.isEpisode { return }
        autoplayBusy = true
        let seedID = seed.id, mine = starts
        Task {
            let mix = (try? await Engine.trackMix(seedID)) ?? []
            autoplayBusy = false
            guard mine == starts, !closed,
                  let idx = currentIndex, queue.indices.contains(idx), queue[idx].id == seedID else { return }
            let have = Set(queue.map(\.id))
            let fresh = mix.filter { !$0.id.isEmpty && !have.contains($0.id) && !$0.isEpisode }
            guard !fresh.isEmpty else {
                autoplayPrompt = .missing
                return
            }
            queue.append(contentsOf: fresh)
            queueOccurrences.append(contentsOf: fresh.map { _ in UUID() })
            currentIndex = queue.count - fresh.count
            playCurrent()
            syncEngineQueue()
        }
    }

    func resumeSavedPlayback(_ listener: String) async -> Bool {
        guard !closed else { return false }
        starts += 1
        let mine = starts
        guard let saved = await Engine.resumePlayback(listener) else { return false }
        guard mine == starts, !closed else { return true } // something else was asked for
        let track = saved.tracks[saved.index]
        playbackToken += 1
        playbackRequestPending = false
        seekToken += 1
        seeking = false
        preloadedId = nil
        retireFlow()
        replaceQueue(saved.tracks)
        currentIndex = saved.index
        lastQueueVersion = Engine.queueVersion()
        current = track
        loadArtwork(url: track.artworkUrl)
        positionMs = Engine.positionMS()
        durationMs = track.durationMs
        lastFinished = Engine.finishedCount()
        beginAudioPlayback()
        state = PlayerState(rawValue: Engine.state()) ?? .playing
        armPreload()
        return true
    }

    func stopPlayback() {
        Task {
            await Engine.stop()
            await Engine.clearPreload()
        }
        clearPlayback()
        // Clear the engine-mirrored queue too so remotes don't show a stale one.
        syncEngineQueue()
    }

    /// Another profile took over. The engine has saved the previous listener's session,
    /// stopped and emptied its queue: this forgets what the app shows, and drops the
    /// songs that are still loading.
    func resetForListenerChange() {
        starts += 1
        autoplayPrompt = nil
        clearPlayback()
        lastFinished = Engine.finishedCount()
    }

    /// Signing out: the same, before the engine does it.
    func suspendForLogout() {
        suspended = true
        resetForListenerChange()
        connectedDeviceAddr = ""
        connectedDeviceName = ""
        deviceHasOwnMusic = false
    }

    /// Forgets the queue and the song in the app. The engine is untouched.
    private func clearPlayback() {
        retireFlow()
        playbackToken += 1
        playbackRequestPending = false
        seekToken += 1
        seeking = false
        volumeTask?.cancel()
        volumeTask = nil
        artworkToken += 1
        artwork = nil
        preloadedId = nil
        current = nil
        currentIndex = nil
        replaceQueue([])
        state = .stopped
        isPreview = false
        MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
    }

    // MARK: - Up-Next queue editing

    /// Whether the row at `index` is the one currently playing (never removable).
    func isCurrentQueueRow(_ index: Int) -> Bool { index == currentIndex }

    /// Start the queued row at `index` (Up-Next tap-to-jump). Mirrors the
    /// advance/previous path: repoint the cursor, (re)start it, align the engine.
    func jumpToQueueIndex(_ index: Int) {
        guard !closed, queue.indices.contains(index), !refusedByDevice() else { return }
        starts += 1
        currentIndex = index
        playCurrent()
        syncEngineQueueIndex()
    }

    /// Remove the Up-Next rows at `offsets` (the currently playing row can't be
    /// removed — the engine guards this too, so playback never cuts out). Removes
    /// high-to-low so the surviving indices stay valid for both queues.
    func removeFromQueue(atOffsets offsets: IndexSet) {
        guard !closed else { return }
        let indices = offsets.sorted(by: >).filter { queue.indices.contains($0) && $0 != currentIndex }
        guard !indices.isEmpty else { return }
        for i in indices {
            queue.remove(at: i)
            if queueOccurrences.indices.contains(i) { queueOccurrences.remove(at: i) }
            if let ci = currentIndex, i < ci { currentIndex = ci - 1 }
        }
        preloadedId = nil
        armPreload()
        // While casting, this list is the one this phone will send. The engine
        // call would forward the index to the other device's queue.
        guard connectedDeviceAddr.isEmpty else { return }
        if replaceFlowAfterEdit() { return }
        Task {
            for i in indices { await Engine.queueRemove(i) }
            adoptEngineQueueNow()
        }
    }

    /// Reorder the queue (drag-to-reorder in the Up-Next list). Translates
    /// SwiftUI's insert-before `destination` to the engine's final-index `to`,
    /// then remaps the cursor with the exact arithmetic the engine's Move uses so
    /// the local index and the engine cursor stay identical.
    func moveInQueue(fromOffsets source: IndexSet, toOffset destination: Int) {
        guard !closed, let from = source.first else { return }
        let to = destination > from ? destination - 1 : destination
        guard from != to, queue.indices.contains(from), queue.indices.contains(to) else { return }
        let track = queue.remove(at: from)
        queue.insert(track, at: to)
        if queueOccurrences.indices.contains(from) {
            let occ = queueOccurrences.remove(at: from)
            let at = min(to, queueOccurrences.count)
            queueOccurrences.insert(occ, at: at)
        }
        // Same remap as internal/queue Move: remove-at-from then insert-at-to.
        func remap(_ x: Int) -> Int {
            var x = x
            if x == from { return to }
            if x > from { x -= 1 }
            if x >= to { x += 1 }
            return x
        }
        if let ci = currentIndex { currentIndex = remap(ci) }
        preloadedId = nil
        armPreload()
        guard connectedDeviceAddr.isEmpty else { return }
        if replaceFlowAfterEdit() { return }
        Task {
            await Engine.queueMove(from: from, to: to)
            adoptEngineQueueNow()
        }
    }

    /// Insert `track` to play right after the current one ("Play Next"). Starts
    /// it directly when nothing is queued yet.
    func playNext(_ track: Track) {
        if closed || refusedByDevice() { return }
        guard current != nil, let ci = currentIndex, queue.indices.contains(ci) else {
            play(track)
            return
        }
        queue.insert(track, at: ci + 1) // after current; cursor unchanged
        queueOccurrences.insert(UUID(), at: min(ci + 1, queueOccurrences.count))
        preloadedId = nil
        armPreload()
        guard connectedDeviceAddr.isEmpty else { return }
        if replaceFlowAfterEdit() { return }
        Task {
            await Engine.queueInsertNext(track)
            adoptEngineQueueNow()
        }
    }

    /// Append `track` to the end of the queue ("Add to Queue"). Starts it
    /// directly when nothing is queued yet. There's no granular engine "append",
    /// so the whole (small) queue is re-pushed — the existing sync pattern.
    func addToQueue(_ track: Track) {
        if closed || refusedByDevice() { return }
        guard current != nil, !queue.isEmpty else {
            play(track)
            return
        }
        queue.append(track)
        queueOccurrences.append(UUID())
        syncEngineQueue()
        preloadedId = nil
        armPreload()
    }

    /// Clear every queued row except the one playing ("Clear" in Up Next); stops
    /// playback outright when nothing is playing.
    func clearQueue() {
        guard !closed else { return }
        guard let ci = currentIndex, queue.indices.contains(ci) else {
            stopPlayback()
            return
        }
        let kept = queueOccurrences.indices.contains(ci) ? queueOccurrences[ci] : UUID()
        queue = [queue[ci]]
        queueOccurrences = [kept]
        currentIndex = 0
        preloadedId = nil
        syncEngineQueue()
        armPreload()
    }

    // A refill can land in Go just before a swipe edits the visible list.
    // Replacing with the edited rows also discards any unseen tail in that case.
    private func replaceFlowAfterEdit() -> Bool {
        guard playingMix != nil || installingMix != nil else { return false }
        syncEngineQueue()
        return true
    }

    // MARK: - Engine queue sync (app queue -> engine)

    /// Push the whole app queue + current index into the engine so web/Connect
    /// remotes see the real queue and `/next`+`/prev` walk it. Called whenever the
    /// queue CONTENT changes; index-only moves use `syncEngineQueueIndex()`.
    /// Best-effort — the JSON is built on the main actor, the sync runs off it.
    private func syncEngineQueue() {
        retireFlow()
        // While casting, this write stays on the local engine and the snapshot
        // the poll reads is the other device. Pushing now would let a later
        // adopt copy that one track over the album this phone is sending.
        if !connectedDeviceAddr.isEmpty { return }
        let json = Engine.queueJSON(queue)
        let idx = currentIndex ?? -1
        queuePushInFlight = true
        Task {
            await Engine.setQueueJSON(json)
            await Engine.setQueueIndex(idx)
            lastQueueVersion = Engine.queueVersion()
            queuePushInFlight = false
        }
    }

    /// Install `tracks`, reusing an occurrence id when the same song is still
    /// the same row. A brand-new row gets a new id. Drag identity survives.
    private func replaceQueue(_ tracks: [Track]) {
        var taken = Array(repeating: false, count: queue.count)
        var ids = Array<UUID?>(repeating: nil, count: tracks.count)
        if queueOccurrences.count == queue.count {
            for i in tracks.indices where i < queue.count && queue[i].id == tracks[i].id {
                ids[i] = queueOccurrences[i]
                taken[i] = true
            }
            for i in tracks.indices where ids[i] == nil {
                if let j = queue.indices.first(where: { !taken[$0] && queue[$0].id == tracks[i].id }) {
                    ids[i] = queueOccurrences[j]
                    taken[j] = true
                }
            }
        }
        queueOccurrences = ids.map { $0 ?? UUID() }
        queue = tracks
    }

    /// Cursor moves do not bump the version. Content edits do. Neither starts
    /// playback: the engine has already started a remote Next, and a paused
    /// edit must stay paused.
    /// True when this tick adopted a snapshot, or a content change could not
    /// be read. The caller then skips finish-advance. A missed read does not
    /// mark the version seen.
    @discardableResult
    private func adoptEngineQueueIfChanged() -> Bool {
        let version = Engine.queueVersion()
        let cursor = Engine.queueIndex()
        let contentChanged = version != lastQueueVersion
        let cursorChanged = cursor != (currentIndex ?? -1)
        if !contentChanged && !cursorChanged { return false }
        if !contentChanged {
            guard queue.indices.contains(cursor) else { return false }
            currentIndex = cursor
            let row = queue[cursor]
            if current?.id != row.id {
                current = row
                loadArtwork(url: row.artworkUrl)
            }
            lastFinished = Engine.finishedCount()
            armPreload()
            return true
        }
        guard let snap = Engine.queueSnapshot() else { return true }
        applyQueueSnapshot(snap)
        return true
    }

    /// Read the engine once after an edit. A refused remove comes back as the
    /// same row, so the optimistic deletion does not stick.
    private func adoptEngineQueueNow() {
        guard !closed, connectedDeviceAddr.isEmpty, let snap = Engine.queueSnapshot() else { return }
        applyQueueSnapshot(snap)
    }

    private func applyQueueSnapshot(_ snap: Engine.QueueSnapshot) {
        retireFlow()
        lastQueueVersion = snap.version
        replaceQueue(snap.tracks)
        if snap.tracks.isEmpty {
            currentIndex = nil
        } else {
            let i = min(max(snap.index, 0), snap.tracks.count - 1)
            currentIndex = i
            let row = snap.tracks[i]
            if current?.id != row.id {
                current = row
                loadArtwork(url: row.artworkUrl)
            }
        }
        lastFinished = Engine.finishedCount()
        armPreload()
    }

    /// Align the engine queue's cursor to the current index after an index-only
    /// change (advance / previous / seamless gapless promote).
    private func syncEngineQueueIndex() {
        let idx = currentIndex ?? -1
        let ticket = UUID()
        cursorWrite = ticket
        Task {
            await Engine.setQueueIndex(idx)
            if cursorWrite == ticket { cursorWrite = nil }
        }
    }

    // MARK: - Radio (song / artist mixes)

    /// Counts what the listener asked to hear. A mix plays only while nothing was asked for after it.
    private var starts = 0

    /// The songs of a mix, or nil when something else was asked for while they loaded.
    private func mix(_ load: () async throws -> [Track]) async -> [Track]? {
        guard !closed else { return nil }
        starts += 1
        let mine = starts
        let songs = (try? await load()) ?? []
        return mine == starts ? songs : nil
    }

    /// Start a "song radio" seeded from `track`. Mirrors the Flow load+play path;
    /// falls back to just the seed track if the mix can't be fetched.
    func startRadio(seededBy track: Track) {
        Task {
            guard let mix = await mix({ try await Engine.trackMix(track.id) }) else { return }
            if mix.isEmpty { play(track) } else { playQueue(mix, startAt: 0) }
        }
    }

    /// Start an "artist radio" seeded from an artist id. No-op if the mix is empty.
    func startArtistRadio(artistID: String) {
        Task {
            guard let mix = await mix({ try await Engine.artistMix(artistID) }) else { return }
            playQueue(mix, startAt: 0)
        }
    }

    /// Plays a new mix of a themed radio. False when there is none.
    func startStation(_ station: Theme) async -> Bool {
        guard let mix = await mix({ try await Engine.stationTracks(station.id) }) else { return true }
        playQueue(mix, startAt: 0)
        return !mix.isEmpty
    }

    func toggleShuffle() { setShuffle(!isShuffle) }

    /// Set shuffle to an explicit state (transport button or lock-screen
    /// command). Writing `isShuffle` triggers its didSet, which forwards to the
    /// engine and re-arms the preload.
    func setShuffle(_ on: Bool) {
        guard !suspended, on != isShuffle else { return }
        isShuffle = on
    }

    func cycleRepeat() {
        setRepeatMode(RepeatMode(rawValue: (repeatMode.rawValue + 1) % 3) ?? .off)
    }

    /// Set the repeat mode to an explicit value (transport button or lock-screen
    /// command). Forwards to the engine and re-arms the preload since "next" may
    /// have changed.
    func setRepeatMode(_ mode: RepeatMode) {
        guard !suspended, mode != repeatMode, !deviceHasOwnMusic else { return } // its repeat is its own
        repeatMode = mode
        suppressModeReconcileUntil = Date().addingTimeInterval(Self.modeReconcileGrace)
        let m = mode.rawValue
        Task { await Engine.setRepeat(m) }
        armPreload()
    }

    /// Drive the published isShuffle/repeatMode from the engine's truth — the
    /// engine queue locally, or the routed remote host's snapshot while casting
    /// (so external/remote changes show here). Suppressed briefly after a local
    /// write so an optimistic value isn't reverted before the engine confirms.
    private func reconcileTransportModes() {
        if let until = suppressModeReconcileUntil {
            if Date() < until { return }
            suppressModeReconcileUntil = nil
        }
        let engineShuffle = Engine.getShuffle()
        if engineShuffle != isShuffle {
            applyingEngineState = true
            isShuffle = engineShuffle
            applyingEngineState = false
            armPreload()
        }
        let engineRepeat = RepeatMode(engine: Engine.getRepeat())
        if engineRepeat != repeatMode {
            repeatMode = engineRepeat
            armPreload()
        }
    }

    func setVolume(_ v: Double) {
        volume = v
        // Coalesce slider updates before they reach the serial engine queue;
        // a Connect-routed volume request can otherwise block for 15 seconds.
        volumeTask?.cancel()
        let delay: UInt64 = connectedDeviceAddr.isEmpty ? 30_000_000 : 200_000_000
        volumeTask = Task {
            do {
                try await Task.sleep(nanoseconds: delay)
            } catch {
                return
            }
            guard !Task.isCancelled else { return }
            await Engine.setVolume(v)
            if !Task.isCancelled { volumeTask = nil }
        }
    }

    // MARK: - Audio session / output lifecycle

    /// Activates the session and wakes the OS output right before local
    /// playback (re)starts. No-op while routed to a Connect device — remote
    /// playback must not interrupt other apps' audio on this phone.
    private func beginAudioPlayback() {
        guard connectedDeviceAddr.isEmpty else { return }
        idleSince = nil
        try? AVAudioSession.sharedInstance().setActive(true, options: [])
        if outputSuspended {
            outputSuspended = false
            Engine.setOutputSuspended(false)
        }
    }

    /// Suspends the OS output + deactivates the session once playback has
    /// been idle (paused/stopped/routed remotely) past the grace period, so
    /// iOS can suspend the app instead of receiving silence forever.
    private func updateOutputSuspension() {
        let locallyPlaying = state == .playing && connectedDeviceAddr.isEmpty
        if locallyPlaying {
            idleSince = nil
            // Self-heal: the grace timer (or an interruption) may have
            // suspended the output while a play request was still resolving
            // its stream URL; without this the AudioQueue stays paused and
            // the app shows "playing" in silence.
            if outputSuspended { beginAudioPlayback() }
            return
        }
        if idleSince == nil { idleSince = Date() }
        if !outputSuspended, let since = idleSince,
           Date().timeIntervalSince(since) >= Self.outputIdleGrace {
            suspendOutput()
        }
    }

    /// Order matters: stop the queue first, then deactivate (deactivating a
    /// session with a running AudioQueue fails).
    private func suspendOutput() {
        outputSuspended = true
        Engine.setOutputSuspended(true)
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
    }

    private func observeAudioSessionNotifications() {
        let center = NotificationCenter.default
        let session = AVAudioSession.sharedInstance()
        center.addObserver(forName: AVAudioSession.interruptionNotification, object: session, queue: nil) { [weak self] note in
            let userInfo = note.userInfo
            Task { @MainActor in self?.handleInterruption(userInfo) }
        }
        center.addObserver(forName: AVAudioSession.routeChangeNotification, object: session, queue: nil) { [weak self] note in
            let userInfo = note.userInfo
            Task { @MainActor in self?.handleRouteChange(userInfo) }
        }
    }

    private func handleInterruption(_ userInfo: [AnyHashable: Any]?) {
        guard let raw = userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt,
              let type = AVAudioSession.InterruptionType(rawValue: raw) else { return }
        switch type {
        case .began:
            // Suspend immediately (no grace): the system paused the queue
            // anyway, and only an explicit resume restarts it afterwards.
            wasPlayingBeforeInterruption = isPlaying
            if isPlaying { pause() }
            suspendOutput()
        case .ended:
            let optRaw = (userInfo?[AVAudioSessionInterruptionOptionKey] as? UInt) ?? 0
            let options = AVAudioSession.InterruptionOptions(rawValue: optRaw)
            if wasPlayingBeforeInterruption && options.contains(.shouldResume) {
                resume()
            }
            wasPlayingBeforeInterruption = false
        @unknown default:
            break
        }
    }

    private func handleRouteChange(_ userInfo: [AnyHashable: Any]?) {
        guard let raw = userInfo?[AVAudioSessionRouteChangeReasonKey] as? UInt,
              let reason = AVAudioSession.RouteChangeReason(rawValue: raw) else { return }
        // Headphones unplugged / Bluetooth device gone: don't blast the speaker.
        if reason == .oldDeviceUnavailable && isPlaying { pause() }
    }

    // MARK: - Connect

    func connect(to device: Device) async -> Bool {
        let epoch = SessionStore.shared.listenerEpoch
        let ok = await Engine.connectDevice(device.addr)
        // After a sign-out or a switch, the engine alone knows whether it still has the device.
        if ok, epoch == SessionStore.shared.listenerEpoch {
            retireFlow()
            connectedDeviceAddr = device.addr
            connectedDeviceName = device.name
            followDevice()
            // Remote playback streams on the remote: discard the local preload.
            armPreload()
        }
        return ok
    }
    func disconnect() async {
        await Engine.disconnectDevice()
        connectedDeviceAddr = ""
        connectedDeviceName = ""
        followDevice()
        // Back to local playback: re-arm the next queue entry if one is knowable.
        armPreload()
    }

    // MARK: - Artwork

    private func loadArtwork(url: String) {
        artworkToken += 1
        let token = artworkToken
        artwork = nil
        guard !url.isEmpty else { return }
        Task {
            if let cached = await ImageCache.shared.image(for: url) {
                if token == artworkToken { artwork = cached }
                return
            }
            guard let data = await Engine.fetch(url), let img = UIImage(data: data) else { return }
            await ImageCache.shared.set(img, for: url)
            if token == artworkToken { artwork = img }
        }
    }

    // MARK: - Now Playing Info Center + Remote Command Center

    private func updateNowPlayingInfo() {
        // Reflect shuffle/repeat on the lock screen / Control Center, and keep
        // skip availability mode-aware (canGoNext already accounts for
        // shuffle/repeat/queue position).
        let cc = MPRemoteCommandCenter.shared()
        cc.changeShuffleModeCommand.currentShuffleType = isShuffle ? .items : .off
        cc.changeRepeatModeCommand.currentRepeatType = repeatMode.mpRepeatType
        cc.nextTrackCommand.isEnabled = canGoNext
        cc.previousTrackCommand.isEnabled = hasNowPlaying

        guard let track = current else { return }
        var info: [String: Any] = [
            MPMediaItemPropertyTitle: track.name,
            MPMediaItemPropertyArtist: track.artistLine,
            MPMediaItemPropertyAlbumTitle: track.albumName,
            MPMediaItemPropertyPlaybackDuration: Double(durationMs) / 1000,
            MPNowPlayingInfoPropertyElapsedPlaybackTime: Double(positionMs) / 1000,
            MPNowPlayingInfoPropertyPlaybackRate: isPlaying ? (hasEpisodeSpeed ? episodeSpeed : 1) : 0,
        ]
        if let artwork {
            info[MPMediaItemPropertyArtwork] = MPMediaItemArtwork(boundsSize: artwork.size) { _ in artwork }
        }
        MPNowPlayingInfoCenter.default().nowPlayingInfo = info
    }

    private func configureRemoteCommandCenter() {
        let cc = MPRemoteCommandCenter.shared()
        cc.playCommand.addTarget { [weak self] _ in
            Task { @MainActor in self?.resume() }
            return .success
        }
        cc.pauseCommand.addTarget { [weak self] _ in
            Task { @MainActor in self?.pause() }
            return .success
        }
        cc.togglePlayPauseCommand.addTarget { [weak self] _ in
            Task { @MainActor in self?.togglePlayPause() }
            return .success
        }
        cc.nextTrackCommand.addTarget { [weak self] _ in
            Task { @MainActor in self?.next() }
            return .success
        }
        cc.previousTrackCommand.addTarget { [weak self] _ in
            Task { @MainActor in self?.previous() }
            return .success
        }
        cc.changePlaybackPositionCommand.addTarget { [weak self] event in
            guard let event = event as? MPChangePlaybackPositionCommandEvent else { return .commandFailed }
            let position = Int64(event.positionTime * 1000)
            Task { @MainActor in self?.seek(to: position) }
            return .success
        }
        // Shuffle / repeat from Control Center + the lock screen, mapped onto the
        // engine via setShuffle/setRepeat (their current state is published back
        // through updateNowPlayingInfo's currentShuffleType/currentRepeatType).
        cc.changeShuffleModeCommand.addTarget { [weak self] event in
            guard let event = event as? MPChangeShuffleModeCommandEvent else { return .commandFailed }
            let on = event.shuffleType != .off
            Task { @MainActor in self?.setShuffle(on) }
            return .success
        }
        cc.changeRepeatModeCommand.addTarget { [weak self] event in
            guard let event = event as? MPChangeRepeatModeCommandEvent else { return .commandFailed }
            let mode = RepeatMode(mp: event.repeatType)
            Task { @MainActor in self?.setRepeatMode(mode) }
            return .success
        }
    }
}

private extension Track {
    /// Adapts a podcast episode to a Track so the Now Playing UI can render it
    /// like any other queue item (mirrors the engine's `Episode.AsTrack`).
    init(episode: Episode) {
        self.init(
            id: episode.id, name: episode.title, durationMs: episode.durationMs,
            artistLine: episode.podcastName, albumName: episode.podcastName,
            artworkUrl: episode.artworkUrl, kind: "episode"
        )
    }
}
