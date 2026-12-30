import SwiftUI

// Exactly one active picker per listener.
@MainActor
final class PlaylistPicker: ObservableObject, Identifiable {
    enum Source {
        case track(String), album(String), queue([String])

        var isQueue: Bool {
            if case .queue = self { return true }
            return false
        }

        func request(id: String?, settings: PlaylistForm.Settings?) -> PlaylistForm.Request {
            var request = PlaylistForm.Request(action: id == nil ? "createWithTracks" : "append",
                                               id: id, settings: settings)
            switch self {
            case .track(let id): request.tracks = [id]
            case .queue(let ids): request.tracks = ids
            case .album(let id): request.album = id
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
    let listener: String
    let title: String
    let artwork: String
    @Published private(set) var phase: Phase
    @Published private(set) var choices: [Playlist]?
    @Published private(set) var loading = false
    @Published var draft = PlaylistForm.Settings()
    private(set) var destination = ""
    private var destinationID: String?
    private let send: @Sendable (String, PlaylistForm.Request) -> PlaylistForm.Response?
    private let refresh: (PlaylistPicker, String?) -> Void

    init(source: Source, title: String, artwork: String, listener: String,
         send: @escaping @Sendable (String, PlaylistForm.Request) -> PlaylistForm.Response? = { Core.playlistForm($0, $1) },
         refresh: @escaping (PlaylistPicker, String?) -> Void) {
        self.source = source
        self.title = title
        self.artwork = artwork
        self.listener = listener
        self.send = send
        self.refresh = refresh
        phase = source.isQueue ? .creating : .choosing
    }

    func load() async {
        guard !loading, phase == .choosing else { return }
        loading = true
        let key = listener
        let rows = await Task.detached { Core.playlistRows(key) }.value
        guard phase != .closed else { return }
        choices = rows?.filter { $0.canEdit == true && !$0.id.isEmpty }
        loading = false
    }

    func newPlaylist() {
        guard phase == .choosing else { return }
        phase = .creating
    }

    func back() {
        guard phase == .creating, !source.isQueue else { return }
        phase = .choosing
    }

    func append(to playlist: Playlist) {
        guard phase == .choosing, playlist.canEdit == true,
              choices?.contains(where: { $0.id == playlist.id }) == true else { return }
        destination = playlist.name
        destinationID = playlist.id
        submit(source.request(id: playlist.id, settings: nil))
    }

    func create() {
        guard phase == .creating else { return }
        let name = draft.title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else { return }
        var settings = draft
        settings.title = name
        destination = name
        submit(source.request(id: nil, settings: settings))
    }

    func confirm() {
        guard case .review(_, let token) = phase else { return }
        submit(.init(action: "confirm", token: token))
    }

    private func cancelToken(_ token: String) {
        let key = listener, write = send
        Task.detached { _ = write(key, .init(action: "cancel", token: token)) }
    }

    func close() {
        if case .review(_, let token) = phase { cancelToken(token) }
        phase = .closed
    }

    private func submit(_ request: PlaylistForm.Request) {
        // Lock before scheduling. A second click cannot issue another mutation,
        // and dismissing a confirmation cannot reconstruct its selection.
        phase = .saving
        let key = listener, write = send
        Task {
            let response = await Task.detached { write(key, request) }.value
            guard phase == .saving else {
                if response?.status == "duplicates", let token = response?.token { cancelToken(token) }
                return
            }
            if response?.status == "duplicates", request.action != "confirm",
               let count = response?.repeats, count > 0, let token = response?.token, !token.isEmpty {
                phase = .review(count, token)
                return
            }
            let message: String
            switch response?.status {
            case "ok" where response?.id?.isEmpty == false && (destinationID == nil || response?.id == destinationID):
                message = destinationID == nil ? L("Playlist created") : L("Added to playlist")
            case "created":
                message = L("Playlist created. Check its tracks before adding them again.")
            case "changed":
                message = L("The selection or playlist changed. Open the picker again.")
            case "readonly":
                message = L("You can’t add tracks to this playlist.")
            case "unavailable", "invalid":
                message = L("Couldn’t read the complete selection.")
            case "listener":
                phase = .closed
                return
            default:
                // A failed acknowledgement may still have changed the library.
                message = L("Check Playlists before trying again. Deezer didn’t confirm the change.")
            }
            phase = .result(message)
            refresh(self, destinationID)
        }
    }
}

struct AddToPlaylistSheet: View {
    @EnvironmentObject private var app: AppState
    @ObservedObject var picker: PlaylistPicker

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 12) {
                if picker.source.isQueue {
                    Image(systemName: "music.note.list").font(.title2).frame(width: 40)
                } else {
                    Artwork(url: picker.artwork, size: 40, radius: 5)
                }
                VStack(alignment: .leading, spacing: 2) {
                    Text(picker.source.isQueue ? L("Save queue as playlist") : L("Add to Playlist"))
                        .font(.title2.bold())
                    Text(picker.title).foregroundStyle(DZ.textSec).lineLimit(2)
                }
            }
            Divider().overlay(DZ.hairline)
            switch picker.phase {
            case .choosing: destinations
            case .creating:
                PlaylistFields(settings: $picker.draft)
                HStack {
                    if !picker.source.isQueue { Button(L("Back")) { picker.back() } }
                    Spacer()
                    cancel
                    Button(L("Create")) { picker.create() }
                        .keyboardShortcut(.defaultAction)
                        .disabled(picker.draft.title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            case .saving:
                ProgressView(L("Saving…")).frame(maxWidth: .infinity)
            case .review(let count, _):
                Text(picker.destination).font(.headline).lineLimit(2)
                Text(Lf("Repeated tracks: %d", count))
                Text(L("Some tracks are already in the playlist or appear more than once in your selection. Add every occurrence in order?"))
                    .fixedSize(horizontal: false, vertical: true)
                HStack {
                    Spacer()
                    cancel
                    Button(L("Keep repeats")) { picker.confirm() }
                }
            case .result(let message):
                Text(picker.destination).font(.headline).lineLimit(2)
                Text(message).fixedSize(horizontal: false, vertical: true)
                HStack {
                    Spacer()
                    Button(L("Done")) { app.closePlaylistPicker(picker) }.keyboardShortcut(.defaultAction)
                }
            case .closed:
                EmptyView()
            }
        }
        .padding(22)
        .frame(width: 460)
        .background(DZ.windowBG)
        .interactiveDismissDisabled(picker.phase == .saving)
        .task { await picker.load() }
        .onChange(of: picker.phase) { _, phase in
            if phase == .closed { app.closePlaylistPicker(picker) }
        }
        .onDisappear { app.closePlaylistPicker(picker) }
    }

    private var cancel: some View {
        Button(L("Cancel"), role: .cancel) { app.closePlaylistPicker(picker) }
            .keyboardShortcut(.cancelAction)
    }

    private var destinations: some View {
        VStack(alignment: .leading, spacing: 12) {
            Button { picker.newPlaylist() } label: {
                Label(L("New playlist…"), systemImage: "plus.circle.fill")
            }
            .buttonStyle(.plain).foregroundStyle(DZ.accent)
            Text(L("Editable playlists")).font(.headline)
            if picker.loading {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if let rows = picker.choices, !rows.isEmpty {
                List(rows) { p in
                    Button { picker.append(to: p) } label: {
                        HStack(spacing: 10) {
                            Artwork(url: p.artworkUrl, size: 36, radius: 4)
                            VStack(alignment: .leading, spacing: 1) {
                                Text(p.name).foregroundStyle(DZ.textPri).lineLimit(1)
                                Text(p.owner.isEmpty ? Lp("%d tracks", p.trackCount) : p.owner)
                                    .font(.caption).foregroundStyle(DZ.textSec).lineLimit(1)
                            }
                            Spacer()
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .listRowBackground(Color.clear)
                }
                .listStyle(.inset)
                .scrollContentBackground(.hidden)
            } else {
                Text(picker.choices == nil ? L("Couldn’t load your playlists.") : L("No editable playlists."))
                if picker.choices == nil {
                    Button(L("Retry")) { Task { await picker.load() } }
                }
                Spacer()
            }
            HStack { Spacer(); cancel }
        }
        .frame(height: 378)
    }
}
