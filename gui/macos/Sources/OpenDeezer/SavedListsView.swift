import SwiftUI

extension ListPage {
    /// nil for a radio, and while the album of a song is not known.
    var offlineSource: SavedSource? {
        guard let kind, !id.isEmpty else { return nil }
        return SavedSource(kind: kind == .album ? "album" : "playlist", id: id,
                           title: title, cover: artwork)
    }
}

private func storage(_ bytes: Int64) -> String {
    ByteCountFormatter.string(fromByteCount: bytes, countStyle: .file)
}

struct SavedListsView: View {
    @EnvironmentObject var app: AppState
    @StateObject private var model = SavedListsModel()
    @State private var removal: SavedList?
    @State private var expanded: String?
    let owner: String

    private var active: Bool {
        !app.busy && !owner.isEmpty && app.savedOwner == owner &&
            (app.loggedIn ? app.section == .savedLists : app.noInternet)
    }

    private func send(_ request: SavedCommand) {
        guard active else { return }
        model.perform(request, owner: owner)
    }

    private func attach() {
        guard active else { return }
        let source = app.saveRequest
        app.saveRequest = nil
        if let source, app.loggedIn, app.isPremium {
            send(SavedCommand("prepare", source: source))
        } else {
            send(SavedCommand("status"))
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 15) {
            HStack {
                Text(L("Offline collections")).font(.largeTitle.bold()).accessibilityAddTraits(.isHeader)
                Spacer()
                Button { send(SavedCommand("status")) } label: {
                    Label(L("Refresh"), systemImage: "arrow.clockwise").labelStyle(.iconOnly)
                }
                .help(L("Refresh")).disabled(model.working)
            }
            if active {
                if let error = model.error {
                    Text(message(error)).foregroundStyle(DZ.textSec)
                    if error == "disabled" && app.loggedIn {
                        SettingsLink { Text(L("Settings…")) }
                    }
                }
                if let result = model.reply {
                    if result.source != nil || (result.status != "idle" && result.status != "ok") {
                        transfer(result)
                        Divider()
                    }
                } else if model.working {
                    ProgressView().controlSize(.small)
                }
                if model.lists.isEmpty && model.reply != nil && model.reply?.actionable == false {
                    ContentUnavailableView {
                        Label(L("No saved collections"), systemImage: "arrow.down.circle")
                    } description: {
                        if app.loggedIn {
                            Text(L("Choose Save offline on an album, playlist or Liked Songs."))
                        }
                    }
                } else {
                    ScrollView {
                        LazyVStack(alignment: .leading, spacing: 0) {
                            ForEach(model.lists, id: \.key) { list in
                                collection(list)
                                Divider()
                            }
                        }
                    }
                }
            } else if owner.isEmpty {
                Text(L("Sign in to access saved lists"))
            }
            Spacer(minLength: 0)
        }
        .padding(24)
        .background(DZ.windowBG)
        .onAppear { attach() }
        .onDisappear { removal = nil; model.leave() }
        .onChange(of: app.busy) { _, busy in
            if busy { model.leave(); removal = nil } else { attach() }
        }
        .onChange(of: app.cacheChanges) { model.leave(); attach() }
        .onChange(of: model.reply?.status) { _, status in
            if ["complete", "cancelled", "ok"].contains(status ?? "") { app.refreshOfflineIDs() }
        }
        .alert(L("Remove saved list?"), isPresented: Binding(
            get: { removal != nil }, set: { if !$0 { removal = nil } }
        ), presenting: removal) { list in
            Button(L("Remove"), role: .destructive) {
                guard list.listener == owner else { return }
                send(SavedCommand("forget", source: list.source))
            }
            Button(L("Cancel"), role: .cancel) {}
        } message: { list in
            Text(list.title + "\n" + L("Shared tracks stay available."))
        }
    }

    @ViewBuilder private func transfer(_ result: SavedReply) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            if let source = result.source {
                Text(source.kind == "liked" ? L("Liked Songs") : (source.title.isEmpty ? source.id : source.title))
                    .font(.headline).lineLimit(2)
            }
            if let quote = result.estimate, result.status == "ready" {
                Text(Lf("%@ needed · %@ available", storage(quote.required), storage(quote.available)))
                    .font(.title3.weight(.medium))
                Text(Lf("%d rows · %d cached · %d missing", quote.rows, quote.cached, quote.missing))
                    .foregroundStyle(DZ.textSec)
            } else {
                Text(message(result.status))
                if result.running {
                    if let p = result.progress, p.total > 0 {
                        ProgressView(value: Double(p.completed), total: Double(p.total))
                        Text(Lf("%d of %d tracks · %@", p.completed, p.total,
                                storage(result.status == "estimate" ? p.estimated : p.downloaded + p.inFlight)))
                            .monospacedDigit()
                    } else {
                        ProgressView().controlSize(.small)
                    }
                }
            }
            if let skipped = result.estimate?.skipped, !skipped.isEmpty {
                DisclosureGroup(Lf("Skipped: %d", skipped.count)) {
                    ScrollView {
                        Text(skippedNames(skipped)).textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }.frame(maxHeight: 76)
                }
            }
            if let job = result.job, result.actionable, model.error == nil {
                HStack {
                    if result.status == "ready", let quote = result.estimate, !quote.tooLarge {
                        Button(L("Save")) { send(SavedCommand("start", job: job)) }
                            .buttonStyle(.glassProminent).tint(DZ.fill)
                            .disabled(!app.loggedIn || !app.isPremium)
                    }
                    Button(L("Cancel")) { send(SavedCommand("cancel", job: job)) }
                }.disabled(model.working)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func skippedNames(_ ids: [String]) -> String {
        var names: [String: String] = [:]
        for list in model.lists {
            for song in list.tracks where !song.title.isEmpty { names[song.id] = song.title }
        }
        for (id, name) in app.saveNames where !name.isEmpty { names[id] = name }
        return ids.map { id in names[id].map { $0 + " (" + id + ")" } ?? id }.joined(separator: ", ")
    }

    private func collection(_ list: SavedList) -> some View {
        let playable = list.songs
        let opened = expanded == list.key
        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 12) {
                Button { expanded = opened ? nil : list.key } label: {
                    HStack(spacing: 12) {
                        Image(systemName: "chevron.forward").rotationEffect(.degrees(opened ? 90 : 0))
                            .font(.caption.weight(.medium)).accessibilityHidden(true)
                        VStack(alignment: .leading, spacing: 4) {
                            Text(list.kind == "liked" ? L("Liked Songs") : (list.title.isEmpty ? list.id : list.title))
                                .font(.headline).lineLimit(2)
                            Text((list.kind == "album" ? L("Album") : list.kind == "playlist" ? L("Playlist") : L("Liked Songs"))
                                 + " · " + Lf("%d of %d tracks · %@", playable.count, list.tracks.count, storage(list.bytes)))
                                .font(.subheadline).foregroundStyle(DZ.textSec)
                        }
                        Spacer(minLength: 0)
                    }.contentShape(Rectangle())
                }.buttonStyle(.plain)
                Button { play(list, at: 0) } label: {
                    Label(L("Play"), systemImage: "play.fill")
                }.disabled(playable.isEmpty)
                Menu {
                    if app.loggedIn {
                        Button(L("Refresh")) { send(SavedCommand("prepare", source: list.source)) }
                            .disabled(!app.isPremium)
                    }
                    Button(L("Remove"), role: .destructive) { removal = list }
                } label: {
                    Label(L("Offline collections"), systemImage: "ellipsis").labelStyle(.iconOnly)
                }.menuStyle(.borderlessButton).fixedSize()
                    .disabled(model.working || (model.reply?.actionable == true && model.error == nil))
            }.padding(.vertical, 8)
            if opened {
                SavedRows(rows: list.tracks) { index in play(list, at: index) }
                    .padding(.leading, 24)
            }
        }
    }

    private func play(_ list: SavedList, at position: Int) {
        guard active else { return }
        let unchanged = app.savedPlaybackGuard()
        model.checkPlayback(list, position: position, owner: owner) { songs, index in
            guard active, unchanged() else { return false }
            app.play(songs[index], in: songs, at: index)
            return true
        }
    }

    private func message(_ status: String) -> String {
        switch status {
        case "estimate": return L("Checking download size…")
        case "download": return L("Downloading…")
        case "complete": return L("Download finished")
        case "cancelled": return L("Download cancelled")
        case "full": return L("Not enough cache space")
        case "size": return L("Could not verify the download size.")
        case "stale", "changed": return L("This estimate expired. Check again.")
        case "busy": return L("Another download is running.")
        case "unavailable": return L("Unavailable offline")
        case "listener": return L("Sign in to access saved lists")
        case "disabled": return L("Turn on the stream cache in Settings.")
        case "offline", "network": return L("No Internet Connection")
        default: return L("Download failed. Refresh to retry.")
        }
    }
}

private struct SavedRows: View {
    let rows: [SavedRow]
    let play: (Int) -> Void

    // A row's position is its identity. Repeated IDs may have different queue
    // positions, and pending entries must never be passed to the player.
    var body: some View {
        let indices = rows.indices.filter { (rows[$0].bytes ?? 0) > 0 }
        LazyVStack(alignment: .leading, spacing: 0) {
            ForEach(rows.indices, id: \.self) { i in
                let row = rows[i]
                Button {
                    if let index = indices.firstIndex(of: i) {
                        play(index)
                    }
                } label: {
                    HStack {
                        Text(row.title.isEmpty ? row.id : row.title).lineLimit(1)
                        Text(row.artist).foregroundStyle(DZ.textSec).lineLimit(1)
                        Spacer()
                        if (row.bytes ?? 0) > 0 {
                            Text(Track.timeText(row.durationMs)).monospacedDigit()
                        } else {
                            Text(L("Pending")).foregroundStyle(DZ.textSec)
                        }
                    }.frame(minHeight: 34).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled((row.bytes ?? 0) <= 0)
            }
        }
    }
}