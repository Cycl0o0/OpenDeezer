import Foundation
import Combine

struct SavedSource: Codable, Equatable {
    let kind, id, title, cover: String

    var key: String { kind + ":" + id }
    var name: String { kind == "liked" ? String(localized: "Liked Songs") : (title.isEmpty ? id : title) }

    func matches(_ other: SavedSource) -> Bool {
        kind == other.kind && (kind == "liked" || id == other.id)
    }
}

struct SavedRow: Decodable {
    let id, title, artist: String
    let durationMs: Int64
    let bytes: Int64?

    var playable: Track? {
        guard (bytes ?? 0) > 0 else { return nil }
        return Track(id: id, name: title.isEmpty ? id : title, durationMs: durationMs,
                     artists: [], artistLine: artist, albumName: "", artworkUrl: "", explicit: false)
    }
}

struct SavedList: Decodable {
    let listener, kind, id, title: String
    let cover: String?
    let tracks: [SavedRow]

    var key: String { kind + ":" + id }
    var source: SavedSource { SavedSource(kind: kind, id: id, title: title, cover: cover ?? "") }
    // Build the queue in one pass. A repeated ID may have several positions.
    var playback: SavedQueue { SavedQueue(tracks) }
    // Resolve the tapped occurrence in the original, unfiltered order.
    // Download completion or eviction can shift its playable index.
    func refreshedIndex(in fresh: SavedList, position: Int) -> Int? {
        guard position >= 0, listener == fresh.listener, kind == fresh.kind, id == fresh.id,
              tracks.count == fresh.tracks.count else { return nil }
        var old = 0, new = 0
        var selected: Int?
        for (before, after) in zip(tracks, fresh.tracks) {
            guard before.id == after.id else { return nil }
            let available = (after.bytes ?? 0) > 0
            if (before.bytes ?? 0) > 0 {
                if old == position && available { selected = new }
                old += 1
            }
            if available { new += 1 }
        }
        return selected
    }

    var bytes: Int64 {
        var seen = Set<String>()
        return tracks.reduce(0) { $0 + (seen.insert($1.id).inserted ? ($1.bytes ?? 0) : 0) }
    }
}

struct SavedQueue {
    var songs: [Track] = []
    var positions: [Int: Int] = [:]

    init(_ tracks: [SavedRow]) {
        for (row, track) in tracks.enumerated() {
            if let song = track.playable {
                positions[row] = songs.count
                songs.append(song)
            }
        }
    }
}

struct SavedCommand: Encodable {
    let action: String
    var job: String?
    var kind, id, title, cover: String?

    init(_ action: String, job: String? = nil, source: SavedSource? = nil) {
        self.action = action
        self.job = job
        kind = source?.kind
        id = source?.id
        title = source?.title
        cover = source?.cover
    }
}

struct SavedReply: Decodable {
    struct Estimate: Decodable {
        let rows, cached, missing: Int
        let required, available: Int64
        let skipped: [String]
        var tooLarge: Bool { required > available }
    }
    struct Progress: Decodable {
        let total, completed, skipped: Int
        let estimated, downloaded, inFlight: Int64
    }
    let metered: Bool?
    let status: String
    let source: SavedSource?
    let job: String?
    let progress: Progress?
    let estimate: Estimate?
    let collections: [SavedList]?

    var running: Bool { status == "estimate" || status == "download" }
    var actionable: Bool { running || status == "ready" }
}

// One screen owns its polling task. The engine owns the download across navigation.
// Commands always carry the captured listener and approval token.
@MainActor
final class SavedListsModel: ObservableObject {
    typealias Send = @Sendable (String, SavedCommand) async -> SavedReply?
    private let send: Send
    private var listener: String?
    private var generation = 0
    private var selection: Task<Void, Never>?
    @Published private(set) var checking = false
    private var task: Task<Void, Never>?
    @Published private(set) var lists: [SavedList] = []
    @Published private(set) var reply: SavedReply?
    @Published private(set) var error: String?
    @Published private(set) var working = false

    init(send: @escaping Send = { await Engine.savedCommand($0, $1) }) { self.send = send }

    func checkPlayback(_ list: SavedList, position: Int, owner: String,
                       play: @escaping ([Track], Int) -> Bool) {
        guard !working, !checking, list.listener == owner, !owner.isEmpty else { return }
        checking = true
        let stamp = generation
        let send = self.send
        selection = Task { [weak self] in
            let snapshot = await send(owner, SavedCommand("list"))
            guard let self, !Task.isCancelled, self.generation == stamp else { return }
            self.checking = false
            guard snapshot?.status == "ok", let rows = snapshot?.collections,
                  rows.allSatisfy({ $0.listener == owner }) else {
                self.fail(snapshot?.status ?? "failed")
                return
            }
            self.lists = rows
            guard let fresh = rows.first(where: { $0.key == list.key }),
                  let index = list.refreshedIndex(in: fresh, position: position),
                  play(fresh.playback.songs, index) else {
                self.error = "unavailable"
                return
            }
        }
    }

    private func cancelSelection() {
        selection?.cancel()
        selection = nil
        checking = false
    }

    func leave() {
        generation += 1
        cancelSelection()
        task?.cancel()
        task = nil
        listener = nil
        working = false
        lists = []
        reply = nil
        error = nil
    }

    func perform(_ command: SavedCommand, owner: String) {
        guard !working, !owner.isEmpty, listener == nil || listener == owner else { return }
        if let job = command.job {
            guard job == reply?.job, reply?.actionable == true else { return }
            if command.action == "start" {
                guard reply?.status == "ready", reply?.estimate?.tooLarge == false else { return }
            }
        }
        generation += 1
        cancelSelection()
        listener = owner
        let stamp = generation
        task?.cancel()
        working = true
        error = nil
        let send = self.send
        task = Task { [weak self] in
            var request = command
            while !Task.isCancelled {
                let body = request
                let result = await send(owner, body)
                guard !Task.isCancelled, self?.generation == stamp else { return }
                guard let result else {
                    self?.fail("failed")
                    return
                }
                if result.status == "listener" || result.status == "disabled" {
                    self?.fail(result.status)
                    return
                }
                // A conflicting command can reattach to the current job.
                // A poll ending in busy is terminal and must never reattach.
                if result.status == "busy" && (body.action == "prepare" || body.action == "forget") {
                    request = SavedCommand("status")
                    continue
                }
                if result.status == "ready", result.estimate?.tooLarge == true, let job = result.job {
                    // A quote that can never fit still occupies the engine slot.
                    // Keep the figures on screen after releasing just this quote.
                    _ = await send(owner, SavedCommand("cancel", job: job))
                    guard !Task.isCancelled, self?.generation == stamp else { return }
                    self?.error = "full"
                }
                // Read the snapshot AFTER observing terminal state. Loading it
                // first misses a final commit between the two reads.
                if body.job == nil || !result.running {
                    let snapshot = await send(owner, SavedCommand("list"))
                    guard !Task.isCancelled, self?.generation == stamp else { return }
                    guard let lists = snapshot?.collections, snapshot?.status == "ok",
                          lists.allSatisfy({ $0.listener == owner }) else {
                        self?.fail(snapshot?.status ?? "failed")
                        return
                    }
                    self?.lists = lists
                }
                self?.reply = result
                self?.working = false
                guard result.running, let job = result.job, !job.isEmpty else { return }
                request = SavedCommand("status", job: job)
                do { try await Task.sleep(for: .milliseconds(500)) } catch { return }
            }
        }
    }

    private func fail(_ code: String) {
        lists = []
        reply = nil
        working = false
        error = code
    }
}