import Foundation

/// Drives the app's top-level navigation: bootstrapping the saved session,
/// logging in, the Free-tier premium gate, and logout.
@MainActor
final class SessionStore: ObservableObject {
    static let shared = SessionStore()

    enum Phase: Equatable {
        case launching
        case loggedOut
        case noInternet
        case ready
    }

    @Published private(set) var phase: Phase = .launching
    @Published private(set) var account: Account?
    @Published var lastError: String?
    /// The Family profile in use when it could not be saved for the next launch: asks to try again.
    @Published private(set) var unsavedProfileID: String?

    private let arlKey = "arl"
    /// A login that found no internet, and is not saved: Retry takes it.
    private var unsavedARL: String?
    /// The engine ending the last session. A new login waits for it: a slow one (it
    /// halts a Connect device first) would end the session that has just started.
    private var teardown: Task<Void, Never>?

    private init() {}

    /// Called once at app launch: try the saved ARL, otherwise show login.
    func bootstrap() async {
        _ = DownloadNetwork.shared
        Engine.setClientInfo(client: "ios", device: "OpenDeezer (iOS)")
        guard let arl = KeychainStore.load(key: arlKey), !arl.isEmpty else {
            phase = .loggedOut
            return
        }
        await login(arl: arl, persist: false)
    }

    @discardableResult
    func login(arl: String, persist: Bool = true) async -> Bool {
        let trimmed = arl.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return false }
        lastError = nil
        unsavedARL = nil
        savedOwner = ""
        await teardown?.value
        let ok = await Engine.initEngine(arl: trimmed)
        guard ok else {
            // Distinguish "no internet" (kind 2) from an expired/invalid ARL: on
            // a network failure keep the saved ARL and show the retry screen
            // instead of dropping the user back to login.
            if Engine.loginErrorKind() == 2 {
                unsavedARL = persist ? trimmed : nil
                savedOwner = await Engine.savedListener()
                phase = .noInternet
            } else {
                phase = .loggedOut
                lastError = String(localized: "Login failed. Check your ARL and try again.")
            }
            return false
        }
        if persist { KeychainStore.save(key: arlKey, value: trimmed) }
        AudioPrefs.applyOnLaunch() // re-apply saved quality/gapless/etc. (engine keeps them in memory only)
        await Engine.setVolume(1) // the system's volume is the one that counts, but the engine saves its own

        // Free and paid accounts both reach the full UI: the engine streams
        // full-length tracks at standard quality (128 kbps) for Deezer Free,
        // gating only downloads/HiFi. Account parsing may fail while Init
        // succeeds — don't strand the user in that case either.
        account = try? await Engine.account()
        // Start this account from an empty library: if its first fetch fails,
        // the lists must stay empty rather than show another account's.
        LibraryStore.shared.clearProfile()
        savedOwner = await Engine.savedListener()
        pagesOf = Engine.libraryListener
        let epoch = UUID()
        listenerEpoch = epoch
        phase = .ready

        PlayerController.shared.start()
        RemoteHostStore.shared.applyOnLaunch()
        await LibraryStore.shared.refreshAll()
        guard epoch == listenerEpoch else { return true }
        await DownloadStore.shared.refreshOfflineIDs()
        return true
    }

    /// Retries the login after a network failure, the new one or else the saved
    /// one — driven by the No-Internet screen's Retry button. `login` re-derives
    /// the phase from the result: `.ready` once back online, `.noInternet` if
    /// still offline, `.loggedOut` on a genuine auth failure.
    func retrySavedLogin() async {
        if let arl = unsavedARL {
            await login(arl: arl)
            return
        }
        guard let arl = KeychainStore.load(key: arlKey), !arl.isEmpty else {
            phase = .loggedOut
            return
        }
        await login(arl: arl, persist: false)
    }

    @Published private(set) var savedOwner = ""
    @Published private(set) var profileGeneration = 0
    /// Changes with each login, switch and sign-out: an answer to what was asked for before is
    /// dropped. nil while the engine switches, nothing may start then. A switch that fails
    /// changes it too: the engine has ended the downloads, and settings are read again.
    @Published private(set) var listenerEpoch: UUID? = UUID() {
        didSet {
            guard listenerEpoch != nil else { return }
            let waiting = arrivals
            arrivals = []
            for one in waiting { one.resume() }
        }
    }
    /// The engine's key for the listener whose pages these are, "" when nobody is logged in.
    private var pagesOf = ""
    private var arrivals: [CheckedContinuation<Void, Never>] = []

    /// Returns at once, unless a switch has reached the engine but not the pages: then when it has.
    func arrival(of listener: String) async {
        while listenerEpoch == nil, !pagesOf.isEmpty, listener != pagesOf {
            await withCheckedContinuation { arrivals.append($0) }
        }
    }

    /// Whose pages these are, or nil when nobody may change anything. Take it when they tap: by the
    /// time a task or the engine's queue gets to the work, another listener can be there.
    var listenerOnScreen: String? {
        phase == .ready && listenerEpoch != nil ? Engine.libraryListener : nil
    }

    func selectListener(_ id: String) async -> Engine.ListenerSwitchResult {
        guard phase == .ready, listenerEpoch != nil else { return .failed }
        if let current = account?.userId, !current.isEmpty, current == id { return .switched }
        listenerEpoch = nil
        savedOwner = ""
        PodcastLibrary.shared.clear()
        DownloadStore.shared.cancelForSessionChange()
        let result = await Engine.switchListener(id)
        // Signing out meanwhile set an epoch: nothing of this listener comes back.
        guard listenerEpoch == nil else { return .failed }
        var newAccount = account
        if result != .failed {
            // The engine has saved where the previous listener left off and emptied the queue.
            PlayerController.shared.resetForListenerChange()
            LibraryStore.shared.clearProfile()
            newAccount = try? await Engine.account()
        }
        let owner = await Engine.savedListener()
        guard listenerEpoch == nil else { return .failed }
        account = newAccount
        savedOwner = owner
        pagesOf = Engine.libraryListener
        let epoch = UUID()
        listenerEpoch = epoch
        guard result != .failed else { return .failed }
        DownloadNetwork.shared.apply()
        profileGeneration += 1
        if result == .switchedNotSaved { warnUnsaved(id) }
        await LibraryStore.shared.refreshAll()
        guard epoch == listenerEpoch else { return result }
        await DownloadStore.shared.refreshOfflineIDs()
        return result
    }

    /// Saves the profile in use once more. The alert has forgotten `id` by the time its button acts.
    func retrySaveListener(_ id: String) async {
        let epoch = listenerEpoch
        unsavedProfileID = nil
        guard let listener = listenerOnScreen else { return }
        if !(await Engine.saveProfile(listener)), epoch == listenerEpoch { warnUnsaved(id) }
    }

    /// iOS drops an alert that is asked for while the settings or the last alert still close.
    private func warnUnsaved(_ id: String) {
        let epoch = listenerEpoch
        Task {
            try? await Task.sleep(for: .milliseconds(600))
            if epoch == listenerEpoch { unsavedProfileID = id }
        }
    }

    func dismissUnsavedProfileWarning() { unsavedProfileID = nil }

    func logout() {
        pagesOf = ""
        listenerEpoch = UUID()
        savedOwner = ""
        unsavedARL = nil
        unsavedProfileID = nil
        KeychainStore.delete(key: arlKey)
        DownloadStore.shared.cancelForSessionChange()
        // Only what the app shows. `Engine.logout()` saves where the listener left off and
        // then stops: a stop or an empty queue sent from here would be saved instead.
        PlayerController.shared.suspendForLogout()
        // Stop advertising / serving the account over the network — otherwise
        // a paired web remote or Connect peer can keep driving the logged-out
        // account while the app shows the login screen.
        RemoteHostStore.shared.disableAll()
        // Ends the downloads, lets go of a Connect device and closes the session.
        teardown = Task { await Engine.logout() }
        // Drop the playlists and likes with the account, so the next one to
        // sign in never sees them.
        LibraryStore.shared.clearProfile()
        account = nil
        phase = .loggedOut
    }
}
