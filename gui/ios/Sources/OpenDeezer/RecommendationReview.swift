import Foundation
import Combine

@MainActor
final class RecommendationReview: ObservableObject {
    enum Tab: String, Codable, CaseIterable {
        case includedArtists, excludedArtists, excludedTracks
        var title: String {
            switch self {
            case .includedArtists: return String(localized: "Included artists")
            case .excludedArtists: return String(localized: "Excluded artists")
            case .excludedTracks: return String(localized: "Excluded tracks")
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

        func action(at index: Int, in tab: Tab) -> String? {
            guard rows.indices.contains(index) else { return nil }
            let row = rows[index]
            guard !row.id.isEmpty, !row.name.isEmpty, let banned = row.banned,
                  let action = row.action, action == (banned ? "allow" : "ban"),
                  banned || tab == .includedArtists,
                  rows.allSatisfy({ $0.id != row.id || ($0.action == action && $0.banned == banned) })
            else { return nil }
            return action
        }
    }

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
         send: @escaping @Sendable (String, Command) -> Reply? = { Engine.recommendationRequest($0, $1) }) {
        self.owner = owner
        self.current = current
        self.send = send
    }

    // The engine has one review page. A quick dismiss and reopen must keep
    // the old open ahead of the replacement, even on a slow connection.
    private static let worker = DispatchQueue(label: "recommendations.review", qos: .userInitiated)

    func open(_ target: Tab) {
        guard !closed, !working, selection == nil else { return }
        guard !owner.isEmpty, current() else { close(); return }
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
              page?.handle == handle, page?.action(at: index, in: tab) != nil else { return }
        selection = index
    }

    func cancel() { selection = nil }

    func confirm(_ handle: String, at index: Int) {
        guard let page, page.handle == handle, selection == index,
              let action = page.action(at: index, in: tab) else { return }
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
        guard !closed, !working else { return }
        guard current() else { close(); return }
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
                        self.notice = String(localized: "Change unconfirmed. Check the list again.")
                    }
                    return
                }
                guard let reply, reply.status == "ok", let handle = reply.handle, !handle.isEmpty,
                      let rows = reply.items else {
                    let failure = String(localized: "Could not load recommendations.")
                    self.notice = saved ? String(localized: "Recommendation settings saved.") + " " + failure : failure
                    return
                }
                if saved { self.notice = String(localized: "Recommendation settings saved.") }
                self.page = Page(handle: handle, rows: rows, estimate: reply.estimatedCount, more: reply.more == true)
            }
        }
    }
}
