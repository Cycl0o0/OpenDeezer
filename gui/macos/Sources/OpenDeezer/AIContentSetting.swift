import Combine
import Foundation

/// One Settings presentation, including its original Family listener.
/// This is a server preference, so an absent value must never look like Off.
@MainActor
final class AIContentSetting: ObservableObject {
    enum Action: String { case read, enable, disable }
    struct Reply: Decodable {
        let status: String
        let enabled: Bool?
    }

    enum State: Equatable {
        case loading, saving
        case confirmed(Bool), different(Bool)
        case unavailable, rejected, unconfirmed
    }

    @Published private(set) var state: State = .loading

    // A read on reopening Settings must wait for an already submitted write.
    // Cancel work that is still in line when the sheet goes away.
    private static let queue = DispatchQueue(label: "settings.ai-content", qos: .userInitiated)
    private var pending: DispatchWorkItem?
    private let owner: String
    private let current: () -> Bool
    private let dismiss: () -> Void
    private let send: @Sendable (String, Action) -> Reply?
    private var closed = false

    init(owner: String, current: @escaping () -> Bool, dismiss: @escaping () -> Void,
         send: @escaping @Sendable (String, Action) -> Reply? = { Core.aiContentFilter($0, $1) }) {
        self.owner = owner
        self.current = current
        self.dismiss = dismiss
        self.send = send
    }

    func close() {
        closed = true
        pending?.cancel()
        pending = nil
    }

    func refresh() { submit(.read) }

    func change(to requested: Bool) {
        switch state {
        case .confirmed(let value), .different(let value):
            guard requested != value else { return }
            submit(requested ? .enable : .disable)
        default: break
        }
    }

    private var canSubmit: Bool { !closed && !owner.isEmpty && current() }

    private func submit(_ action: Action) {
        guard pending == nil, canSubmit else { return }
        state = action == .read ? .loading : .saving
        let work = DispatchWorkItem { [weak self, owner, send] in
            // A previous sheet can still be waiting for Deezer. Recheck the
            // native login generation before entering Go, even for the same key.
            guard DispatchQueue.main.sync(execute: { self?.canSubmit == true }) else { return }
            let reply = send(owner, action)
            DispatchQueue.main.async { self?.receive(reply, for: action) }
        }
        pending = work
        Self.queue.async(execute: work)
    }

    private func receive(_ reply: Reply?, for action: Action) {
        guard !closed, current() else { return }
        pending = nil
        switch reply?.status {
        case "listener":
            close()
            dismiss()
        case "ok", "different":
            guard let enabled = reply?.enabled else {
                state = action == .read ? .unavailable : .unconfirmed
                return
            }
            state = reply?.status == "different" ? .different(enabled) : .confirmed(enabled)
        case "rejected": state = .rejected
        default: state = action == .read ? .unavailable : .unconfirmed
        }
    }
}
