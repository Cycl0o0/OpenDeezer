import Combine
import Foundation

/// A Settings appearance owns one read and any changes approved from that read.
/// Keep the account result out of device preferences and the playback worker.
@MainActor
final class AIContentSetting: ObservableObject {
    enum Action: String { case read, enable, disable }
    struct Reply: Decodable {
        let status: String
        let enabled: Bool?
    }

    enum State: Equatable {
        case inactive, loading, saving, confirmed(Bool), different(Bool)
        case unavailable, rejected, unconfirmed
    }

    @Published private(set) var state: State = .inactive

    // A read from a reopened sheet must run after an already dispatched write.
    private static let worker = DispatchQueue(label: "settings.ai-content", qos: .userInitiated)
    private let send: @Sendable (String, Action) -> Reply?
    private var pending: DispatchWorkItem?
    private(set) var revision = UUID()
    private var current: () -> Bool = { false }
    private var owner = ""

    init(send: @escaping @Sendable (String, Action) -> Reply? = { Engine.aiContentFilter($0, $1) }) {
        self.send = send
    }

    func open(session: SessionStore) {
        close()
        guard session.phase == .ready, let epoch = session.listenerEpoch else { return }
        let listener = Engine.libraryListener
        guard !listener.isEmpty else { return }
        let generation = session.profileGeneration
        owner = listener
        current = { [weak session] in
            session?.phase == .ready && session?.listenerEpoch == epoch &&
                session?.profileGeneration == generation && Engine.libraryListener == listener
        }
        request(.read)
    }

    func close() {
        revision = UUID()
        pending?.cancel()
        pending = nil
        current = { false }
        owner = ""
        state = .inactive
    }

    func refresh(from displayed: UUID) {
        guard revision == displayed else { return }
        request(.read)
    }

    func change(to value: Bool, from displayed: UUID) {
        guard revision == displayed else { return }
        switch state {
        case .confirmed(let old), .different(let old):
            if old != value { request(value ? .enable : .disable) }
        default: break
        }
    }

    private func request(_ action: Action) {
        guard pending == nil, current() else { return }
        // A retained SwiftUI binding can outlive a dismissed sheet or a new read.
        revision = UUID()
        state = action == .read ? .loading : .saving
        let work = DispatchWorkItem { [weak self, revision, owner, send] in
            // A profile switch can start while another sheet's write is in flight.
            guard DispatchQueue.main.sync(execute: {
                self?.revision == revision && self?.current() == true
            }) else { return }
            let reply = send(owner, action)
            DispatchQueue.main.async {
                guard let self, self.revision == revision, self.current() else { return }
                self.pending = nil
                switch reply?.status {
                case "listener": self.close()
                case "ok", "different":
                    guard let enabled = reply?.enabled else {
                        self.state = action == .read ? .unavailable : .unconfirmed
                        return
                    }
                    self.state = reply?.status == "different" ? .different(enabled) : .confirmed(enabled)
                case "rejected": self.state = .rejected
                default: self.state = action == .read ? .unavailable : .unconfirmed
                }
            }
        }
        pending = work
        Self.worker.async(execute: work)
    }
}
