import Foundation
import Combine

@MainActor
final class RecommendationReview: ObservableObject, Identifiable {
    enum Tab: String, Codable, CaseIterable {
        case includedArtists, excludedArtists, excludedTracks
        var title: String {
            switch self {
            case .includedArtists: return L("Included artists")
            case .excludedArtists: return L("Excluded artists")
            case .excludedTracks: return L("Excluded tracks")
            }
        }
    }

    struct Command: Encodable {
        let action: String
        let tab: Tab
        var handle: String?
        var id: String?
        var confirmed: Bool?
    }

    struct Row: Decodable {
        let id, name: String
        let artist, album, favoritedAt, bannedAt, action: String?
        let banned: Bool?

        var detail: String {
            [artist, album, favoritedAt, bannedAt].compactMap { $0 }
                .filter { !$0.isEmpty }.joined(separator: " · ")
        }
    }

    struct Reply: Decodable {
        let status: String
        let handle: String?
        let items: [Row]?
        let estimatedCount: Int?
        let more: Bool?
    }

    struct Page {
        let handle: String
        let rows: [Row]
        let estimate: Int?
        let more: Bool

        func action(at index: Int) -> String? {
            guard rows.indices.contains(index), !rows[index].id.isEmpty,
                  let action = rows[index].action, action == "ban" || action == "allow" else { return nil }
            let row = rows[index]
            // The engine resolves a write by ID. Conflicting occurrences
            // cannot be confirmed even if this particular row looks safe.
            guard !row.name.isEmpty, let banned = row.banned, banned == (action == "allow"),
                  rows.allSatisfy({ $0.id != row.id || ($0.action == action && $0.banned == banned) }) else { return nil }
            return action
        }
    }

    let id = UUID()
    private let owner: String
    private let current: () -> Bool
    private let send: @Sendable (String, Command) -> Reply?
    @Published private(set) var tab = Tab.includedArtists
    @Published private(set) var page: Page?
    @Published private(set) var selection: Int?
    @Published private(set) var working = false
    @Published private(set) var notice = ""
    @Published private(set) var closed = false

    init(owner: String, current: @escaping () -> Bool,
         send: @escaping @Sendable (String, Command) -> Reply? = { Core.recommendationRequest($0, $1) }) {
        self.owner = owner
        self.current = current
        self.send = send
    }

    // Only one native review page exists. Order opens and closes even when
    // someone dismisses and immediately reopens the sheet during a slow read.
    private static let worker = DispatchQueue(label: "recommendations.review", qos: .userInitiated)

    func open(_ target: Tab) {
        guard !closed, current(), !working, selection == nil else { return }
        releasePage()
        tab = target
        submit(Command(action: "open", tab: target))
    }

    func next(_ handle: String) {
        guard page?.handle == handle, page?.more == true, selection == nil else { return }
        submit(Command(action: "next", tab: tab, handle: handle))
    }

    func review(_ handle: String, at index: Int) {
        guard !closed, current(), !working, selection == nil,
              page?.handle == handle, page?.action(at: index) != nil else { return }
        selection = index
    }

    func cancel() { selection = nil }

    func confirm(_ handle: String, at index: Int) {
        guard let page, page.handle == handle, selection == index,
              let action = page.action(at: index) else { return }
        submit(Command(action: action, tab: tab, handle: handle, id: page.rows[index].id, confirmed: true))
    }

    func close() {
        closed = true
        selection = nil
        releasePage()
    }

    private func releasePage() {
        guard let handle = page?.handle else { return }
        page = nil
        let close = Command(action: "close", tab: tab, handle: handle)
        Self.worker.async { [owner, send] in _ = send(owner, close) }
    }

    private func submit(_ command: Command, saved: Bool = false) {
        guard !closed, current(), !working else { return }
        // Consume the displayed page synchronously, including both approvals
        // and pagination. A repeated click cannot enqueue a second write.
        selection = nil
        page = nil
        notice = ""
        working = true
        Self.worker.async { [weak self, owner, send] in
            let reply = send(owner, command)
            Task { @MainActor in
                guard let self, !self.closed, self.current(), self.tab == command.tab else {
                    if let self, !self.closed { self.close() }
                    if let handle = reply?.handle {
                        Self.worker.async {
                            _ = send(owner, Command(action: "close", tab: command.tab, handle: handle))
                        }
                    }
                    return
                }
                self.working = false
                if reply?.status == "listener" {
                    self.close()
                    return
                }
                if command.confirmed == true {
                    if reply?.status == "ok" {
                        self.submit(Command(action: "open", tab: command.tab), saved: true)
                    } else {
                        self.notice = L("Change unconfirmed. Check the list again.")
                    }
                    return
                }
                guard let reply, reply.status == "ok", let handle = reply.handle, !handle.isEmpty,
                      let rows = reply.items else {
                    let failure = L("Could not load recommendations.")
                    self.notice = saved ? L("Recommendation settings saved.") + " " + failure : failure
                    return
                }
                if saved { self.notice = L("Recommendation settings saved.") }
                self.page = Page(handle: handle, rows: rows, estimate: reply.estimatedCount, more: reply.more == true)
            }
        }
    }
}
