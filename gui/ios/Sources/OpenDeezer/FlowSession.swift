import Foundation
import Combine

struct FlowRequest: Encodable {
    let action: String
    var handle: String?
    var version: Int64?
    var index: Int?
    var tuner: String?
    var track: String?
    var confirmed: Bool?
}

struct FlowReply: Decodable {
    let status: String
    let handle: String?
    let version: Int64?
    let tracks: [Track]?
    let tuners: [FlowChoice]?
    let settings: FlowSettings?
}

struct FlowChoice: Decodable, Identifiable {
    let id, title: String
}

struct FlowSettings: Decodable {
    struct Group: Decodable {
        let ID, Title: String
        let Enabled, Edited: Bool
    }
    let Customizable: Bool
    let Considered, Excluded: [Group]?

    var canReset: Bool {
        Customizable && ((Considered ?? []) + (Excluded ?? [])).contains(where: \.Edited)
    }
}

// One handle for the visible selection, another for the queue that owns playback.
// The engine generates a new handle even when the listener picks the same mix.
struct FlowPage: Identifiable {
    let id, listener: String
    var choices: [FlowChoice] = []
    var version: Int64?

    var current: Bool { !listener.isEmpty && Engine.libraryListener == listener }

    func request(_ command: FlowRequest) async -> FlowReply? {
        var request = command
        request.handle = id
        return await Engine.flowRequest(listener, request)
    }

    func close() {
        Task { _ = await request(.init(action: "close")) }
    }
}

struct FlowQueueSnapshot: Decodable {
    let version: Int64
    let index: Int
    let tracks: [Track]
}

// The browser owns only the preview. Navigating away releases an unused handle,
// while an activated handle stays with PlayerController for background playback.
@MainActor
final class FlowBrowser: ObservableObject {
    @Published private(set) var page: FlowPage?
    @Published private(set) var tracks: [Track] = []
    @Published private(set) var opening = false
    @Published private(set) var working = false
    @Published private(set) var title = "Flow"
    @Published private(set) var notice: String?
    @Published private(set) var settings: FlowSettings?
    @Published private(set) var reviewed: FlowChoice?
    @Published private(set) var failed = false

    // Native has one preview slot. A slow launch from an earlier navigation
    // must finish before the next start, including when a tab was replaced.
    private static var pendingStart: Task<Void, Never>?
    private var generation = UUID()
    private var review = UUID()
    private var visible = false

    func owns(_ source: FlowPage) -> Bool {
        visible && page?.id == source.id && source.current
    }

    func dismiss(player: PlayerController) {
        visible = false
        generation = UUID()
        working = false
        opening = false
        if let page, !player.ownsFlow(page) { page.close() }
        page = nil
        tracks = []
        clearReview()
        notice = nil
    }

    func open(player: PlayerController, choice: FlowChoice? = nil) async {
        guard !Task.isCancelled, !working, !opening else { return }
        let listener = Engine.libraryListener
        let previous = page
        if let choice {
            guard let previous, owns(previous), previous.choices.contains(where: { $0.id == choice.id }) else { return }
        }
        let request = UUID()
        generation = request
        visible = true
        opening = true
        failed = false
        notice = nil
        clearReview()
        title = choice?.title ?? "Flow"
        page = nil
        tracks = []
        let command = FlowRequest(action: choice == nil ? "start" : "tune",
                                  handle: choice == nil ? nil : previous?.id, tuner: choice?.id)
        let prior = Self.pendingStart
        let start = Task {
            await prior?.value
            defer {
                if let previous, !player.ownsFlow(previous) { previous.close() }
            }
            guard request == generation, !listener.isEmpty, listener == Engine.libraryListener else {
                if request == generation { opening = false; failed = true }
                return
            }
            let reply = await Engine.flowRequest(listener, command)
            let opened = reply?.handle.flatMap { $0.isEmpty ? nil : FlowPage(id: $0, listener: listener) }
            guard request == generation, listener == Engine.libraryListener else {
                opened?.close()
                if request == generation { opening = false; failed = true }
                return
            }
            opening = false
            guard let opened, reply?.status == "ok", let rows = reply?.tracks, !rows.isEmpty else {
                opened?.close()
                failed = reply?.status != "empty"
                return
            }
            tracks = rows
            page = opened
        }
        Self.pendingStart = start
        await start.value
        guard generation == request, let page, owns(page) else { return }
        let reply = await page.request(.init(action: "tuners"))
        guard generation == request, owns(page), ["ok", "partial"].contains(reply?.status ?? "") else { return }
        self.page?.choices = reply?.tuners ?? []
    }

    func play(_ source: FlowPage, index: Int, player: PlayerController) {
        guard owns(source), !working, !opening else { return }
        guard player.connectedDeviceAddr.isEmpty, Engine.connectedDevice().isEmpty else {
            notice = String(localized: "Play Flow on this device to keep the mix going.")
            return
        }
        if source.version != nil {
            if !player.jumpInFlow(source, index: index) {
                notice = String(localized: "The queue changed. Open Flow again.")
            }
            return
        }
        guard tracks.indices.contains(index) else { return }
        working = true
        let id = tracks[index].id
        let version = Engine.flowVersion
        let stamp = player.beginFlowInstall(source)
        Task {
            let reply = await source.request(.init(action: "activate", version: version, index: index))
            defer {
                player.finishFlowInstall(source)
                if owns(source) { working = false }
                else if !player.ownsFlow(source) { source.close() }
            }
            guard reply?.status == "ok", let installed = reply?.version,
                  let snapshot = await Engine.flowSnapshot(),
                  player.installFlow(source, snapshot: snapshot, version: installed, index: index, trackID: id, edit: stamp)
            else {
                if owns(source) { notice = String(localized: "The queue changed. Open Flow again.") }
                return
            }
            if owns(source) { page?.version = installed }
        }
    }

    func clearReview() {
        review = UUID()
        reviewed = nil
        settings = nil
    }

    func read(_ choice: FlowChoice, in source: FlowPage, reset: Bool = false) {
        guard owns(source), !working, source.choices.contains(where: { $0.id == choice.id }),
              !reset || (reviewed?.id == choice.id && settings?.canReset == true) else { return }
        clearReview()
        let ticket = review
        reviewed = choice
        working = true
        notice = nil
        Task {
            if reset {
                let result = await source.request(.init(action: "reset", tuner: choice.id, confirmed: true))
                guard owns(source) else { return }
                notice = Self.receipt(result)
            }
            let result = await source.request(.init(action: "settings", tuner: choice.id))
            guard owns(source) else { return }
            working = false
            guard ticket == review else { return }
            if result?.status == "ok", let value = result?.settings {
                settings = value
            } else {
                notice = [notice, String(localized: "Could not load Flow settings.")].compactMap { $0 }.joined(separator: " ")
            }
        }
    }

    func submit(_ change: FlowChange) {
        guard owns(change.page), !working, !opening else { return }
        working = true
        notice = nil
        Task {
            let result = await change.page.request(.init(action: change.block ? "ban" : "allow",
                                                         track: change.track.id, confirmed: true))
            guard owns(change.page) else { return }
            working = false
            notice = Self.receipt(result)
        }
    }

    private static func receipt(_ result: FlowReply?) -> String {
        result?.status == "ok" ? String(localized: "Flow preferences saved.") : String(localized: "Could not confirm the Flow change.")
    }
}

struct FlowChange: Identifiable {
    let id = UUID()
    let page: FlowPage
    let track: Track
    let block: Bool
}
