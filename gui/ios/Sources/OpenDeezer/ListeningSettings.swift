import Combine
import Foundation

/// One appearance of Settings owns the form, the browser grant and any
/// outstanding edit. The engine is the only persistent source of consent.
@MainActor
final class ListeningSettings: ObservableObject {
    enum Step: Equatable {
        case idle, credentials, requesting, link, opening, waiting, checking, retrySave
        case confirmRemoval, removing

        var busy: Bool { self == .requesting || self == .opening || self == .checking || self == .removing }
    }

    @Published private(set) var step: Step = .idle
    @Published private(set) var options = [-1, -1, -1]
    @Published private(set) var account = ""
    @Published private(set) var message: String?
    @Published private(set) var key = ""
    @Published private(set) var secret = ""
    @Published private(set) var token = ""

    private(set) var revision = UUID()
    private var valid: () -> Bool = { false }
    private var owner = ""
    private var handle = ""
    private var approval: URL?

    func open(_ session: SessionStore) {
        close()
        guard session.phase == .ready, let epoch = session.listenerEpoch else { return }
        let listener = Engine.libraryListener
        guard !listener.isEmpty else { return }
        let generation = session.profileGeneration
        owner = listener
        valid = { [weak session] in
            session?.listenerEpoch == epoch && session?.phase == .ready &&
                session?.profileGeneration == generation && Engine.libraryListener == listener
        }
        read()
    }

    func clearInputs() {
        key = ""
        secret = ""
        token = ""
    }

    private func read() {
        guard valid() else { return }
        options = (0...2).map { Engine.listening($0) }
        account = Engine.lastFMName(owner)
    }

    func close() {
        valid = { false }
        reset()
        owner = ""
        account = ""
        options = [-1, -1, -1]
    }

    private func reset() {
        let old = handle
        handle = ""
        revision = UUID()
        approval = nil
        clearInputs()
        message = nil
        step = .idle
        if !old.isEmpty { Engine.cancelLastFM(old) }
    }

    func cancel(_ displayed: UUID) {
        guard displayed == revision else { return }
        reset()
        // The worker can commit just before a swipe dismisses the form.
        read()
    }

    private func current(_ displayed: UUID) -> Bool {
        displayed == revision && valid()
    }

    // A SecureField can send a final write as its old editor resigns
    // focus. Never let it refill a submitted form or a new listener’s fields.
    enum Field { case key, secret, token }

    func edit(_ field: Field, _ value: String, from displayed: UUID) {
        guard current(displayed), options[0] == 0 else { return }
        switch field {
        case .key where step == .credentials: key = value
        case .secret where step == .credentials: secret = value
        case .token where step == .idle: token = value
        default: break
        }
    }

    private func owns(_ id: String) -> Bool {
        guard !id.isEmpty && id == handle else { return false }
        guard valid() else { close(); return false }
        return true
    }

    func toggle(_ index: Int, _ enabled: Bool, from displayed: UUID) {
        guard current(displayed), options.indices.contains(index), options[index] >= 0,
              index == 0 || (step == .idle && options[0] == 0) else { return }
        reset()
        let saved = Engine.setListening(index, enabled)
        read()
        if !saved { message = Self.settingsError }
    }

    func connectListenBrainz(from displayed: UUID) {
        guard current(displayed), step == .idle, options[0] == 0, options[2] < 0, !token.isEmpty else { return }
        let saved = Engine.connectListenBrainz(token)
        reset()
        read()
        if !saved { message = Self.settingsError }
    }

    func start(from displayed: UUID) {
        guard current(displayed), step == .idle else { return }
        let displayedAccount = account
        reset()
        read()
        guard displayedAccount == account else { return }
        if !account.isEmpty {
            step = .confirmRemoval
        } else if options[0] == 0 && options[1] < 0 {
            step = .credentials
        }
    }

    func request(from displayed: UUID) {
        guard current(displayed), step == .credentials, options[0] == 0,
              !key.isEmpty, !secret.isEmpty else { return }
        let id = Engine.reserveLastFM(owner, disconnect: false)
        let apiKey = key, sharedSecret = secret
        clearInputs()
        guard !id.isEmpty else { finish(Self.failed); return }
        handle = id
        message = nil
        step = .requesting
        Task { [weak self] in
            guard self?.owns(id) == true else { return }
            let raw = await Engine.lastFMURL(id, key: apiKey, secret: sharedSecret)
            guard let self, self.owns(id), self.step == .requesting else { return }
            guard let url = Self.grantURL(raw) else { self.finish(Self.failed); return }
            self.approval = url
            self.step = .link
        }
    }

    static func grantURL(_ raw: String) -> URL? {
        guard let page = URLComponents(string: raw), page.scheme == "https",
              page.percentEncodedHost == "www.last.fm", page.port == nil,
              page.user == nil, page.password == nil, page.fragment == nil,
              page.percentEncodedPath == "/api/auth/",
              let items = page.queryItems, items.count == 2,
              Set(items.map(\.name)) == ["api_key", "token"],
              items.allSatisfy({ $0.value?.isEmpty == false }) else { return nil }
        return page.url
    }

    func visit(from displayed: UUID, browser: (URL, @escaping (Bool) -> Void) -> Void) {
        guard current(displayed), step == .link || step == .waiting,
              let url = approval, owns(handle) else { return }
        let id = handle
        revision = UUID()
        step = .opening
        message = nil
        browser(url) { [weak self] opened in
            guard let self, self.owns(id), self.step == .opening else { return }
            self.step = opened ? .waiting : .link
            if !opened { self.message = String(localized: "Couldn’t open Last.fm. Check your browser and try again.") }
        }
    }

    func confirm(from displayed: UUID) {
        guard current(displayed), step == .waiting || step == .retrySave, owns(handle) else { return }
        let id = handle
        revision = UUID()
        step = .checking
        message = nil
        Task { [weak self] in
            guard self?.owns(id) == true else { return }
            let result = await Engine.finishLastFM(id)
            guard let self, self.owns(id), self.step == .checking else { return }
            switch result {
            case 1: self.finish(nil)
            case 0:
                self.step = .waiting
                self.message = String(localized: "Last.fm is still waiting for approval. Allow access in the browser, then check again.")
            case -4:
                self.approval = nil
                self.step = .retrySave
                self.message = String(localized: "Last.fm approved access. Retry saving on this device without signing in again.")
            case -3:
                self.finish(String(localized: "Another profile or Last.fm account is linked on this device. The existing connection was kept."))
            default: self.finish(Self.failed)
            }
        }
    }

    func disconnect(_ displayedName: String, from displayed: UUID) {
        guard current(displayed), step == .confirmRemoval, !displayedName.isEmpty,
              displayedName == account else { return }
        guard Engine.lastFMName(owner) == displayedName else { finish(Self.settingsError); return }
        let id = Engine.reserveLastFM(owner, disconnect: true)
        guard !id.isEmpty else { finish(Self.settingsError); return }
        handle = id
        revision = UUID()
        step = .removing
        Task { [weak self] in
            guard self?.owns(id) == true else { return }
            let removed = await Engine.disconnectLastFM(id, name: displayedName)
            guard let self, self.owns(id), self.step == .removing else { return }
            self.finish(removed ? nil : Self.settingsError)
        }
    }

    private func finish(_ notice: String?) {
        reset()
        read()
        message = notice
    }

    private static let failed = String(localized: "Setup failed or expired. Check your API credentials and start again.")
    private static let settingsError = String(localized: "Couldn't save the listening settings.")
}
