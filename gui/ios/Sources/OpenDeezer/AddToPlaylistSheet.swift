import SwiftUI

/// The initiating listener and the selection belong to the presentation, even
/// when playback advances or the underlying list refreshes.
@MainActor
final class PlaylistAddition: ObservableObject, Identifiable {
    enum Source {
        case track(String), album(String), queue([String])

        func request(destination: String?, settings: PlaylistForm.Settings?) -> PlaylistForm.Request {
            var request = PlaylistForm.Request(action: destination == nil ? "createWithTracks" : "append",
                                               id: destination, settings: settings)
            switch self {
            case .track(let id): request.tracks = [id]
            case .album(let id): request.album = id
            case .queue(let ids): request.tracks = ids
            }
            return request
        }
    }

    enum Phase: Equatable {
        case choosing, creating, saving
        case review(Int, String)
        case result(String)
        case closed
    }

    let id = UUID()
    let source: Source
    let title: String
    let listener: String
    @Published private(set) var phase: Phase
    @Published private(set) var choices: [Playlist]?
    @Published private(set) var loading = false
    @Published private(set) var added: Set<String> = []
    @Published var draft = PlaylistForm.Settings()
    private(set) var destination = ""
    private var destinationID: String?
    private let send: (String, PlaylistForm.Request) async -> PlaylistForm.Response?
    private let current: () -> String
    private let read: () async throws -> [Playlist]
    private let refresh: () async -> Void

    init(source: Source, title: String, listener: String = Engine.libraryListener,
         current: @escaping () -> String = { Engine.libraryListener },
         read: @escaping () async throws -> [Playlist] = Engine.playlistChoices,
         refresh: @escaping () async -> Void = { await LibraryStore.shared.refreshPlaylists() },
         send: @escaping (String, PlaylistForm.Request) async -> PlaylistForm.Response? = Engine.playlistForm) {
        self.source = source
        self.title = title
        self.listener = listener
        self.current = current
        self.read = read
        self.refresh = refresh
        self.send = send
        if case .queue = source { phase = .creating } else { phase = .choosing }
    }

    var savingQueue: Bool {
        if case .queue = source { return true }
        return false
    }

    private var active: Bool { !listener.isEmpty && listener == current() }

    func load() async {
        guard phase == .choosing, !loading else { return }
        guard active else { close(); return }
        loading = true
        defer { loading = false }
        let rows = try? await read()
        guard active else { close(); return }
        guard phase != .closed else { return }
        choices = rows?.filter { $0.canEdit == true && !$0.id.isEmpty }
    }

    func newPlaylist() {
        guard phase == .choosing else { return }
        phase = .creating
    }

    func back() {
        guard phase == .creating, !savingQueue else { return }
        phase = .choosing
    }

    func append(_ playlist: Playlist) {
        guard phase == .choosing, !added.contains(playlist.id),
              let row = choices?.first(where: { $0.id == playlist.id }), row.canEdit == true else { return }
        destinationID = row.id
        destination = row.name
        submit(source.request(destination: row.id, settings: nil))
    }

    var canCreate: Bool {
        phase == .creating && !draft.title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    func create() {
        guard canCreate else { return }
        var settings = draft
        settings.title = settings.title.trimmingCharacters(in: .whitespacesAndNewlines)
        destinationID = nil
        destination = settings.title
        submit(source.request(destination: nil, settings: settings))
    }

    func confirm() {
        guard case .review(_, let token) = phase else { return }
        submit(.init(action: "confirm", token: token))
    }

    private func cancel(_ token: String) {
        let key = listener, write = send
        Task { _ = await write(key, .init(action: "cancel", token: token)) }
    }

    func close() {
        if case .review(_, let token) = phase { cancel(token) }
        phase = .closed
    }

    private func submit(_ request: PlaylistForm.Request) {
        guard active else { close(); return }
        // Block repeat taps before yielding. Confirmation carries only the token.
        phase = .saving
        Task {
            guard phase == .saving, active else { close(); return }
            let response = await send(listener, request)
            guard active, response?.status != "listener", phase == .saving else {
                if response?.status == "duplicates", let token = response?.token { cancel(token) }
                close()
                return
            }
            if response?.status == "duplicates", request.action != "confirm",
               let count = response?.repeats, count > 0, let token = response?.token, !token.isEmpty {
                phase = .review(count, token)
                return
            }
            switch response?.status {
            case "ok" where response?.id?.isEmpty == false && (destinationID == nil || response?.id == destinationID):
                if let destinationID {
                    added.insert(destinationID)
                    phase = .choosing
                } else {
                    phase = .result(String(localized: "Playlist created"))
                }
            case "created":
                phase = .result(String(localized: "Playlist created. Check its tracks before adding them again."))
            case "changed":
                phase = .result(String(localized: "The selection or playlist changed. Open the picker again."))
            case "readonly":
                phase = .result(String(localized: "You can’t add tracks to this playlist."))
            case "unavailable", "invalid":
                phase = .result(String(localized: "Couldn’t read the complete selection."))
            default:
                // A missing acknowledgement can follow a committed write. Never replay it.
                phase = .result(String(localized: "Check Playlists before trying again. Deezer didn’t confirm the change."))
            }
            await refresh()
        }
    }
}

struct AddToPlaylistSheet: View {
    @ObservedObject var picker: PlaylistAddition
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Text(verbatim: picker.title).font(.headline)
                }
                switch picker.phase {
                case .choosing:
                    choices
                case .creating:
                    Section { PlaylistSettingsFields(draft: $picker.draft) }
                case .saving:
                    ProgressView("Saving…").frame(maxWidth: .infinity)
                case .review(let count, _):
                    Section {
                        Text(picker.destination).font(.headline)
                        Text("Repeated tracks: \(count)")
                        Text("Some tracks are already in the playlist or appear more than once in your selection. Add every occurrence in order?")
                        Button("Keep repeats") { picker.confirm() }
                    }
                case .result(let message):
                    Section {
                        Text(picker.destination).font(.headline)
                        Text(message)
                    }
                case .closed:
                    EmptyView()
                }
            }
            .navigationTitle(title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    if picker.phase == .creating && !picker.savingQueue {
                        Button("Back") { picker.back() }
                    } else if picker.phase != .saving {
                        Button(closeTitle, role: .cancel) { picker.close(); dismiss() }
                    }
                }
                if picker.phase == .creating {
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Create") { picker.create() }.disabled(!picker.canCreate)
                    }
                }
            }
        }
        .interactiveDismissDisabled(picker.phase == .saving)
        .onChange(of: picker.phase) { _, phase in if phase == .closed { dismiss() } }
        .onDisappear { picker.close() }
        .task { await picker.load() }
    }

    private var title: Text {
        if picker.savingQueue { return Text("Save Queue as Playlist") }
        if picker.phase == .creating { return Text("New Playlist") }
        return Text("Add to Playlist")
    }

    private var closeTitle: LocalizedStringKey {
        switch picker.phase {
        case .result: return "Done"
        case .choosing where !picker.added.isEmpty: return "Done"
        default: return "Cancel"
        }
    }

    @ViewBuilder private var choices: some View {
        Button { picker.newPlaylist() } label: {
            Label("New Playlist", systemImage: "plus.circle.fill")
        }
        Section("Editable playlists") {
            if picker.loading {
                ProgressView().frame(maxWidth: .infinity)
            } else if let rows = picker.choices {
                if rows.isEmpty {
                    Text("No editable playlists.").foregroundStyle(.secondary)
                }
                ForEach(rows) { playlist in
                    let added = picker.added.contains(playlist.id)
                    Button { picker.append(playlist) } label: {
                        HStack {
                            VStack(alignment: .leading) {
                                Text(playlist.name).foregroundStyle(.primary)
                                if !playlist.owner.isEmpty { Text(playlist.owner).font(.caption).foregroundStyle(.secondary) }
                            }
                            Spacer()
                            if added {
                                Image(systemName: "checkmark.circle.fill").foregroundStyle(Palette.accent)
                                    .accessibilityLabel("Added to playlist")
                            }
                        }
                    }
                    .disabled(added)
                }
            } else {
                Text("Couldn’t load your playlists.")
                Button("Retry") { Task { await picker.load() } }
            }
        }
    }
}
