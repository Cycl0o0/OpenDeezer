import Foundation
import SwiftUI

/// Offline pins use the cache. File downloads open a separate queue.
@MainActor
final class DownloadStore: ObservableObject {
    static let shared = DownloadStore()

    /// Short notices for offline pins and cache errors.
    @Published var status: String?

    /// Track ids cached for offline playback this session (populated as
    /// `downloadForOffline` succeeds), so rows can show a "downloaded" checkmark.
    @Published private(set) var offlineTrackIDs: Set<String> = []

    private var token = 0

    struct Warning: Identifiable {
        let id = UUID()
        let name: String
        let proceed: (() -> Void)?
    }

    @Published var warning: Warning?
    @Published var exportSheet: FileExportSheet?
    /// The downloads or the question about mobile data are over the page.
    var isAsking: Bool { exportSheet != nil || warning != nil }

    func openExports(kind: String? = nil, id: String = "", title: String = "") {
        let session = SessionStore.shared
        let owner = Engine.libraryListener
        guard exportSheet == nil, !owner.isEmpty, owner == session.savedOwner,
              let epoch = session.listenerEpoch, session.account?.premium == true else { return }
        exportSheet = FileExportSheet(listener: owner, epoch: epoch, kind: kind, source: id, title: title)
    }

    private func request(_ name: String, pin: Bool = false,
                         run: @escaping (DownloadApproval) async -> Void) {
        let network = DownloadNetwork.shared
        let permit = network.capture()
        guard !permit.listener.isEmpty, permit.listener == SessionStore.shared.savedOwner else { return }
        // The binding can still pin a complete local body on a blocked path.
        guard network.allowed || pin else {
            warning = Warning(name: name, proceed: nil)
            return
        }
        let begin: () -> Void = {
            Task { @MainActor in
                guard permit.revision == network.revision else {
                    self.setStatus(String(localized: "Download stopped. Check your connection and try again."))
                    return
                }
                await run(permit)
            }
        }
        if network.allowed && network.route.metered {
            warning = Warning(name: name, proceed: begin)
        } else {
            begin()
        }
    }

    private init() {}

    /// Whether `id` has been cached for offline playback.
    func isOffline(_ id: String) -> Bool { offlineTrackIDs.contains(id) }

    /// The listener leaves: closes what was opened for them. The engine ends the downloads.
    func cancelForSessionChange() {
        exportSheet = nil
        warning = nil
        offlineTrackIDs = []
        dismiss()
    }

    /// Seed/sync offline track ids from the engine media cache so badges
    /// survive restarts and reflect Settings removals immediately.
    ///
    /// Returns false when a commit landed or the listener changed during the read. The set
    /// is left unchanged: publishing it would put an evicted track's badge back.
    @discardableResult
    func refreshOfflineIDs() async -> Bool {
        let version = Engine.cacheVersion(), epoch = SessionStore.shared.listenerEpoch
        let songs = await Engine.cachedSongs()
        if Engine.cacheVersion() != version || epoch != SessionStore.shared.listenerEpoch { return false }
        offlineTrackIDs = Set(songs.map(\.id))
        return true
    }

    /// Cache `track`'s stream for offline playback (premium-only, and needs the
    /// stream cache enabled — the engine surfaces both gates as an error). On
    /// success the track id is remembered so its row shows a downloaded check.
    func downloadForOffline(_ track: Track, isPremium: Bool) {
        guard isPremium else {
            setStatus(String(localized: "Requires a paid Deezer plan"))
            return
        }
        // The badge set can still name a track the cache has evicted. Asking
        // the engine is the check; it answers already_cached when the body is there.
        let name = track.name
        let id = track.id, epoch = SessionStore.shared.listenerEpoch
        request(name, pin: true) { permit in
            self.setStatus(String(localized: "Saving “\(name)” for offline…"), autoDismiss: false)
            let result = await Engine.downloadForOffline(id: id, permit: permit)
            guard epoch == SessionStore.shared.listenerEpoch else { return }
            if result.code == "network_policy" {
                let policy = DownloadNetwork.shared
                self.setStatus(policy.allowed ? String(localized: "Download stopped. Check your connection and try again.") : policy.reason)
                return
            }
            if let error = result.error, !error.isEmpty {
                self.setStatus(error)
                return
            }
            await self.refreshOfflineIDs()
            guard epoch == SessionStore.shared.listenerEpoch else { return }
            // Inserting this id does not put an evicted track back. A read that
            // was discarded left the previous set in place; the playback poll
            // replaces it on the next tick.
            self.offlineTrackIDs.insert(id)
            if let cached = result.cachedTrackID { self.offlineTrackIDs.insert(cached) }
            if result.status == "already_cached" {
                self.setStatus(String(localized: "“\(name)” is already available offline"))
            } else {
                self.setStatus(String(localized: "“\(name)” is available offline"))
            }
        }
    }

    func download(_ track: Track, isPremium: Bool) {
        if isPremium { openExports(kind: "track", id: track.id, title: track.name) }
    }

    func downloadAlbum(id: String, name: String, isPremium: Bool) {
        if isPremium { openExports(kind: "album", id: id, title: name) }
    }

    func downloadPlaylist(id: String, name: String, isPremium: Bool) {
        if isPremium { openExports(kind: "playlist", id: id, title: name) }
    }

    /// Show a status note. `autoDismiss` (default) clears it after a few seconds;
    /// the in-flight "Downloading…" note passes `false` so it stays until the
    /// result replaces it. A token guards against a stale timer clearing a newer
    /// message.
    func setStatus(_ message: String?, autoDismiss: Bool = true) {
        status = message
        token += 1
        guard autoDismiss, message != nil else { return }
        let current = token
        Task {
            try? await Task.sleep(nanoseconds: 4_000_000_000)
            if token == current { status = nil }
        }
    }

    func dismiss() { setStatus(nil) }
}

extension View {
    @MainActor func downloadWarning(_ store: DownloadStore, active: Bool = true) -> some View {
        sheet(item: Binding(get: { active ? store.exportSheet : nil },
                            set: { if active { store.exportSheet = $0 } })) { draft in
            FileExportView(draft: draft).id(draft.id).modifier(QueueEndedAlert())
        }
        .alert(item: Binding(get: { active ? store.warning : nil }, set: { if active { store.warning = $0 } })) { request in
            guard let proceed = request.proceed else {
                return Alert(title: Text("Download unavailable"), message: Text(DownloadNetwork.shared.reason))
            }
            return Alert(title: Text("Download on a metered connection?"),
                         message: Text(verbatim: request.name) + Text(verbatim: "\n") + Text("This download uses your data allowance. Charges may apply."),
                         primaryButton: .default(Text("Download"), action: proceed),
                         secondaryButton: .cancel())
        }
    }
}
