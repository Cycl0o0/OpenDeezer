import SwiftUI

struct SavedListsButton: View {
    @EnvironmentObject private var session: SessionStore
    var source: SavedSource?
    var offline = false
    var onClose: () -> Void = {}
    @State private var showing = false
    @State private var owner = ""

    var body: some View {
        Button {
            owner = session.savedOwner
            showing = true
        } label: {
            if source == nil {
                Label("Offline collections", systemImage: "arrow.down.circle.fill")
            } else {
                Label("Save offline…", systemImage: "arrow.down.circle")
            }
        }
        .disabled(session.savedOwner.isEmpty)
        .savedSheet(showing: $showing, owner: owner, source: source, offline: offline, onClose: onClose)
    }
}

extension View {
    func savedSheet(showing: Binding<Bool>, owner: String, source: SavedSource?, offline: Bool = false,
                    onClose: @escaping () -> Void = {}) -> some View {
        modifier(SavedSheet(showing: showing, owner: owner, source: source, offline: offline, onClose: onClose))
    }
}

private struct SavedSheet: ViewModifier {
    @EnvironmentObject private var session: SessionStore
    let showing: Binding<Bool>
    let owner: String
    let source: SavedSource?
    let offline: Bool

    let onClose: () -> Void

    func body(content: Content) -> some View {
        content
            .sheet(isPresented: showing, onDismiss: onClose) {
                if !owner.isEmpty && session.savedOwner == owner {
                    SavedListsView(owner: owner, initial: source, offline: offline)
                }
            }
            .onChange(of: session.savedOwner) { showing.wrappedValue = false }
    }
}

private struct SavedListsView: View {
    let owner: String
    let initial: SavedSource?
    let offline: Bool
    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject private var session: SessionStore
    @EnvironmentObject private var player: PlayerController
    @ObservedObject private var network = DownloadNetwork.shared
    @StateObject private var model = SavedListsModel()
    @State private var removing: SavedList?

    var body: some View {
        NavigationStack {
            List {
                if model.working { ProgressView() }
                if !network.allowed && !offline && model.reply?.status == "ready" {
                    Label(network.reason, systemImage: "wifi.slash")
                }
                if let reply = model.reply, reply.status != "idle", reply.status != "ok" {
                    Section {
                        if let source = reply.source { Text(verbatim: source.name).font(.headline) }
                        if reply.status != "ready" { Text(message(reply.status)) }
                        if let progress = reply.progress, reply.running {
                            if progress.total > 0 {
                                ProgressView(value: Double(progress.completed), total: Double(progress.total))
                            }
                            Text(formatted("%d of %d tracks · %@", progress.completed, progress.total,
                                           size(progress.downloaded + progress.inFlight)))
                            if progress.skipped > 0 { Text(formatted("Skipped: %d", progress.skipped)) }
                        }
                        if let quote = reply.estimate, reply.status == "ready" {
                            Text(formatted("%d rows · %d cached · %d missing", quote.rows, quote.cached, quote.missing))
                            Text(formatted("%@ needed · %@ available", size(quote.required), size(quote.available)))
                            if reply.metered == true && quote.missing > 0 {
                                Label("This download uses your data allowance. Charges may apply.", systemImage: "antenna.radiowaves.left.and.right")
                            }
                            if !quote.skipped.isEmpty {
                                DisclosureGroup(formatted("Skipped: %d", quote.skipped.count)) {
                                    ForEach(quote.skipped, id: \.self) { Text(verbatim: $0) }
                                }
                            }
                        }
                        if let job = reply.job, reply.actionable, model.error == nil {
                            if let initial, reply.source.map(initial.matches) != true {
                                Text("Another download is running.")
                            } else {
                                if reply.status == "ready", reply.source != nil {
                                    Button("Download") { run(SavedCommand("start", job: job)) }
                                        .disabled(!network.allowed)
                                }
                                Button("Cancel", role: .cancel) { run(SavedCommand("cancel", job: job)) }
                            }
                        }
                    }
                }
                if let error = model.error { Text(message(error)) }
                if model.lists.isEmpty && !model.working && model.error == nil && model.reply?.status == "idle" {
                    ContentUnavailableView("No saved collections", systemImage: "arrow.down.circle",
                        description: Text("Choose Save offline on an album, playlist or Liked Songs."))
                }
                ForEach(model.lists, id: \.key) { list in
                    collection(list)
                }
            }
            .navigationTitle("Offline collections")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { Button("Done") { dismiss() } }
            .refreshable { run(SavedCommand("status")) }
            .confirmationDialog("Remove saved list?", isPresented: Binding(
                get: { removing != nil }, set: { if !$0 { removing = nil } }
            ), titleVisibility: .visible, presenting: removing) { list in
                Button("Remove", role: .destructive) { run(SavedCommand("forget", source: list.source)) }
            } message: { list in
                Text(verbatim: list.source.name) + Text(verbatim: "\n") + Text("Shared tracks stay available.")
            }
        }
        .onAppear { run(initial.map { SavedCommand("prepare", source: $0) } ?? SavedCommand("status")) }
        .onDisappear { model.leave() }
        .onChange(of: network.revision) { _, _ in
            if model.reply?.status == "ready" { run(SavedCommand("status")) }
        }
        .onChange(of: model.reply?.status) { _, status in
            if let status, !["estimate", "download", "ready"].contains(status) {
                Task { _ = await DownloadStore.shared.refreshOfflineIDs() }
            }
        }
    }

    private func collection(_ list: SavedList) -> some View {
        let queue = list.playback
        return Section {
            DisclosureGroup {
                ForEach(list.tracks.indices, id: \.self) { index in
                    let row = list.tracks[index]
                    Button {
                        if let position = queue.positions[index] { play(list, at: position) }
                    } label: {
                        VStack(alignment: .leading) {
                            Text(verbatim: row.title.isEmpty ? row.id : row.title)
                            Text(verbatim: row.artist).font(.subheadline).foregroundStyle(.secondary)
                            if queue.positions[index] == nil { Text("Pending").font(.caption) }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .disabled(queue.positions[index] == nil)
                }
            } label: {
                VStack(alignment: .leading) {
                    Text(verbatim: list.source.name).font(.headline)
                    Text(formatted("%d of %d tracks · %@", queue.songs.count, list.tracks.count, size(list.bytes)))
                        .font(.subheadline).foregroundStyle(.secondary)
                }
            }
            Button("Play") { play(list, at: 0) }.disabled(queue.songs.isEmpty)
            if !offline && model.reply?.actionable != true {
                Button("Save offline…") { run(SavedCommand("prepare", source: list.source)) }
            }
            Button("Remove", role: .destructive) { removing = list }
                .disabled(model.reply?.actionable == true)
        }
    }

    private func run(_ command: SavedCommand) {
        model.perform(command, owner: owner)
    }

    private func play(_ list: SavedList, at position: Int) {
        let unchanged = player.savedPlaybackGuard()
        model.checkPlayback(list, position: position, owner: owner) { songs, index in
            guard session.savedOwner == owner, unchanged() else { return false }
            player.start()
            player.playQueue(songs, startAt: index)
            dismiss()
            return true
        }
    }

    private func size(_ bytes: Int64) -> String {
        ByteCountFormatter.string(fromByteCount: bytes, countStyle: .file)
    }

    private func formatted(_ key: String, _ values: CVarArg...) -> String {
        String(format: NSLocalizedString(key, comment: ""), locale: .current, arguments: values)
    }

    private func message(_ status: String) -> String {
        switch status {
        case "estimate": return String(localized: "Checking download size…")
        case "download": return String(localized: "Downloading…")
        case "complete": return String(localized: "Download finished")
        case "cancelled": return String(localized: "Download cancelled")
        case "full": return String(localized: "Not enough cache space")
        case "size": return String(localized: "Could not verify the download size.")
        case "stale", "changed": return String(localized: "This estimate expired. Check again.")
        case "busy": return String(localized: "Another download is running.")
        case "unavailable": return String(localized: "Unavailable offline")
        case "listener": return String(localized: "Sign in to access saved lists")
        case "disabled": return String(localized: "Turn on the stream cache in Settings.")
        case "offline" where !network.allowed: return network.reason
        case "offline", "network": return String(localized: "No Internet Connection")
        default: return String(localized: "Download failed. Refresh to retry.")
        }
    }
}
