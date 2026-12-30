import Foundation
import Combine

struct ExportCommand: Encodable {
    let action: String
    var scope: String?
    var job: String?
    var offset: Int?
    var kind, id, directory, pattern: String?
    var quality: Int?
    var metadata, lyrics, replace: Bool?
}

struct ExportReply: Decodable {
    let status: String
    let scope, job: String?
    let jobs: [FileJob]?
    let rows: [FileRow]?
}

struct FileJob: Decodable {
    let job, kind, id, directory, state: String
    let quality, count, completed, failed: Int
    let code: String?
    var active: Bool { state == "queued" || state == "running" }
    var retryable: Bool { state == "failed" || state == "canceled" }
}

struct FileRow: Decodable {
    let index: Int
    let id, title, state: String
    let bytes, total: Int64
    let path, code: String?
}

struct ExportDraft: Identifiable {
    let id = UUID()
    let session: FileDownloads
    let kind, source, title: String
}

// One instance per listening session, including a fresh one after a failed
// profile switch. Scope is acquired once. An old dialog cannot rebind itself.
@MainActor
final class FileDownloads: ObservableObject {
    typealias Transport = (String, ExportCommand) async -> ExportReply?
    private let owner: String
    private let send: Transport
    private var scope: String?
    private var read = 0
    private var names: [String: String] = [:]
    @Published private(set) var jobs: [FileJob] = []
    @Published private(set) var rows: [FileRow] = []
    @Published private(set) var selected: String?
    @Published private(set) var offset = 0
    @Published private(set) var working = false
    @Published private(set) var issue: String?
    @Published private(set) var retired = false
    @Published private var needsList = true
    var ready: Bool { !retired && scope != nil && !working && !needsList }
    var current: FileJob? { jobs.first { $0.job == selected } }

    init(owner: String, send: @escaping Transport = { owner, cmd in
        await Task.detached { Core.fileExports(owner, cmd) }.value
    }) {
        self.owner = owner
        self.send = send
    }

    func retire() {
        retired = true
        working = false
        read += 1
        jobs = []
        rows = []
        names = [:]
        selected = nil
        scope = nil
        issue = "listener"
    }

    func name(_ item: FileJob) -> String? { names[item.job] }

    func select(_ job: String?, page: Int = 0) {
        guard !retired, !working, job != selected || page != offset else { return }
        guard job == nil || jobs.contains(where: { $0.job == job && page >= 0 && page < max(1, $0.count) }) else { return }
        read += 1
        selected = job
        offset = page
        rows = []
    }

    func refresh() async {
        guard !retired, !working else { return }
        read += 1
        let request = read
        let reply = await send(owner, ExportCommand(action: "list", scope: scope))
        guard request == read, !Task.isCancelled else { return }
        guard accept(reply, initial: true) else { needsList = true; return }
        jobs = reply?.jobs ?? []
        needsList = false
        names = names.filter { key, _ in jobs.contains { $0.job == key } }
        if current == nil { select(jobs.first?.job) }
        guard let item = current else { rows = []; return }
        if offset >= item.count { offset = 0; rows = [] }
        let page = offset, revision = read
        let detail = await send(owner, ExportCommand(action: "rows", scope: scope, job: item.job, offset: page))
        guard revision == read, !Task.isCancelled else { return }
        guard accept(detail), let fresh = detail?.jobs?.first, fresh.job == item.job,
              let index = jobs.firstIndex(where: { $0.job == fresh.job }) else {
            rows = []
            return
        }
        jobs[index] = fresh
        rows = detail?.rows ?? []
    }

    private func accept(_ reply: ExportReply?, initial: Bool = false) -> Bool {
        guard let reply else { issue = "unconfirmed"; return false }
        if reply.status == "listener" { retire(); return false }
        guard reply.status == "ok" else { issue = reply.status; return false }
        guard let token = reply.scope, !token.isEmpty, token == scope || (initial && scope == nil) else {
            retire()
            return false
        }
        scope = token
        return true
    }

    // Reserve the action synchronously, before the next button or keyboard event.
    func submit(_ command: ExportCommand, title: String? = nil, done: @escaping () -> Void = {}) {
        guard ready, let scope else { return }
        if command.action != "enqueue" {
            guard let item = current, item.job == command.job else { return }
            switch command.action {
            case "cancel": guard item.active else { return }
            case "retry": guard item.retryable else { return }
            case "remove": guard !item.active else { return }
            default: return
            }
        }
        var request = command
        request.scope = scope
        read += 1
        working = true
        needsList = true
        issue = nil
        Task {
            guard !retired else { return }
            let reply = await send(owner, request)
            guard !retired else { return }
            let accepted = accept(reply)
            if command.action == "enqueue", !accepted, issue != "unconfirmed" {
                needsList = false
            }
            working = false
            guard !retired else { return }
            if command.action == "enqueue" {
                if accepted, let id = reply?.job, !id.isEmpty {
                    names[id] = title
                    selected = id
                    offset = 0
                    rows = []
                    done()
                } else if issue == "unconfirmed" || accepted {
                    // A lost reply can hide a successful write. Go to history
                    // before offering the listener another download.
                    issue = "unconfirmed"
                    done()
                }
                return
            }
            await refresh()
        }
    }

    func clearIssue() { issue = nil }
}
