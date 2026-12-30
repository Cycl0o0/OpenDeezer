import SwiftUI

struct PlaylistSong: Identifiable {
    let id = UUID()
    let track: Track
}

// The row IDs belong to one successful read, even when a refresh returns
// exactly the same track IDs. Older context menus cannot approve a new page.
struct PlaylistMove: Identifiable {
    let id = UUID()
    let playlist: String
    let listener: String
    let rows: [PlaylistSong]
    let from: Int

    func preview(_ to: Int) -> [PlaylistSong] {
        var order = rows
        guard order.indices.contains(to) else { return order }
        let song = order.remove(at: from)
        order.insert(song, at: to)
        return order
    }

    func request(_ to: Int) -> PlaylistForm.Request? {
        guard rows.indices.contains(to), to != from else { return nil }
        return .init(action: "move", id: playlist, tracks: rows.map(\.track.id), from: from, to: to)
    }

    func confirmed(_ reply: PlaylistForm.Response?, to: Int, fresh: [Track]?) -> Bool {
        let expected = preview(to).map(\.track.id)
        return reply?.status == "ok" && reply?.id == playlist &&
            reply?.order == expected && fresh?.map(\.id) == expected
    }
}

@MainActor
final class PlaylistSongs: ObservableObject {
    @Published private(set) var rows: [PlaylistSong] = []
    @Published private(set) var loading = true
    @Published private(set) var failure: String?
    @Published private(set) var busy = false
    @Published private(set) var draft: PlaylistMove?
    @Published private(set) var notice: LocalizedStringKey?
    @Published private var reading = false

    private var revision = UUID()
    private var listener = ""
    private var playlistID = ""
    private var current: () -> Bool = { false }
    private var editable: () -> Bool = { false }
    // A best-effort browse may be partial. It is not approval for replacement.
    private var complete = false
    /// A song is in the list twice. Kept, since every row asks.
    private var twice = false
    /// How many songs the list has, from Deezer or from an edit it has confirmed since.
    private var count: Int?
    // Distinguish cancellation before the worker started from a lost reply.
    private var submitted = false

    var canEdit: Bool { !busy && !reading && draft == nil && current() && editable() }

    var supportsOrder: Bool {
        complete && rows.count > 1 && canEdit
    }

    var repeated: Bool { supportsOrder && twice }

    func close() {
        leave()
        current = { false }
        editable = { false }
        count = nil
        rows = []
        failure = nil
        loading = true
    }

    /// The page is off screen: an edit that has not started is dropped, the songs stay for the way back.
    func leave() {
        revision = UUID()
        draft = nil
        complete = false
        reading = false
        busy = false
        submitted = false
        notice = nil
    }

    func load(_ playlist: Playlist, owner: String, session: SessionStore, library: LibraryStore) async {
        guard !Task.isCancelled, !busy || !current() else { return }
        // The songs on screen stay while they are read again, but no edit starts from them.
        let shown = current() ? rows : [], known = current() ? count : nil
        close()
        guard let epoch = session.listenerEpoch, session.phase == .ready, !owner.isEmpty,
              owner == Engine.libraryListener else {
            if session.listenerEpoch != nil {
                failure = String(localized: "Try again later.")
                loading = false
            }
            return
        }
        current = { [weak session] in
            session?.listenerEpoch == epoch && session?.phase == .ready && Engine.libraryListener == owner
        }
        editable = { [weak library] in library?.canContribute(playlist) == true }
        listener = owner
        playlistID = playlist.id
        rows = shown
        count = known
        loading = shown.isEmpty
        reading = true
        let read = revision
        do {
            let tracks = try await Engine.playlistTracks(playlist.id)
            guard accepts(read) else { return }
            install(tracks, count: known ?? playlist.trackCount)
        } catch {
            guard accepts(read) else { return }
            if rows.isEmpty { failure = error.localizedDescription }
        }
        reading = false
        loading = false
    }

    // A listener can disappear while a read or a write is queued and then
    // return under the same key. Retire only that request's page.
    private func accepts(_ read: UUID) -> Bool {
        guard revision == read else { return false }
        guard current() else {
            close()
            loading = false
            failure = String(localized: "Try again later.")
            return false
        }
        return true
    }

    private func install(_ tracks: [Track], count: Int) {
        rows = tracks.map { PlaylistSong(track: $0) }
        twice = Set(tracks.map(\.id)).count != tracks.count
        complete = tracks.count == count && tracks.allSatisfy { song in
            guard !song.isEpisode, let number = UInt64(song.id) else { return false }
            return number > 0 && String(number) == song.id
        }
        if complete { self.count = count }
    }

    func begin(_ item: PlaylistSong) {
        guard supportsOrder, !repeated, let from = rows.firstIndex(where: { $0.id == item.id }) else { return }
        draft = PlaylistMove(playlist: playlistID, listener: listener, rows: rows, from: from)
    }

    func cancel(_ move: PlaylistMove?) {
        guard !busy, let move, draft?.id == move.id else { return }
        draft = nil
    }

    func remove(_ item: PlaylistSong) {
        guard canEdit, rows.contains(where: { $0.id == item.id }) else { return }
        busy = true
        let read = revision
        let count = rows.count
        let known = complete
        let owner = listener, id = playlistID
        Task {
            guard accepts(read) else { return }
            let ok = await Engine.editPlaylist(owner, action: "remove", id: id, value: item.track.id) { [weak self] in
                guard let self, self.revision == read else { return false }
                return self.current() && self.editable()
            }
            guard accepts(read) else { return }
            // Removing one occurrence may affect several rows with the same ID.
            let fresh = try? await Engine.playlistTracks(id)
            guard accepts(read) else { return }
            if let fresh {
                install(fresh, count: known && ok ? count - 1 : -1)
            } else {
                rows = []
                failure = String(localized: "Try again later.")
            }
            busy = false
            if !ok { notice = "Try again later." }
        }
    }

    func save(_ move: PlaylistMove, to destination: Int) {
        guard draft?.id == move.id, !busy, current(), editable(),
              let request = move.request(destination) else { return }
        busy = true
        let read = revision
        Task {
            guard accepts(read), draft?.id == move.id else { return }
            let reply = await Engine.playlistForm(move.listener, request, approving: { [weak self] in
                guard let self, self.revision == read, self.draft?.id == move.id,
                      self.current(), self.editable(), self.busy, !self.submitted else { return false }
                self.submitted = true
                return true
            })
            guard accepts(read), draft?.id == move.id else { return }
            guard submitted, reply?.status != "listener" else {
                draft = nil
                busy = false
                submitted = false
                editable = { false }
                complete = false
                notice = "You can’t edit this playlist."
                return
            }
            // Reload for titles and artwork. A matching browse alone cannot
            // turn an unacknowledged write into a successful save.
            let fresh = try? await Engine.playlistTracks(move.playlist)
            guard accepts(read), draft?.id == move.id else { return }
            draft = nil
            busy = false
            submitted = false
            let confirmed = move.confirmed(reply, to: destination, fresh: fresh)
            if let fresh {
                install(fresh, count: confirmed ? move.rows.count : -1)
            } else {
                rows = []
                failure = String(localized: "Try again later.")
            }
            guard !confirmed else { return }
            switch reply?.status {
            case "readonly":
                editable = { false }
                notice = "You can’t edit this playlist."
            case "repeated":
                notice = "You can’t move songs in a playlist with repeated tracks."
            case "differs" where fresh != nil, "ok" where fresh != nil:
                notice = "The order on Deezer may differ from the one you chose. This is the order there now."
            case "changed", "limit":
                notice = "The playlist changed. Review the order before moving a song."
            default:
                notice = "Check Playlists before trying again. Deezer didn’t confirm the change."
            }
        }
    }
}

struct PlaylistMoveSheet: View {
    @Environment(\.dynamicTypeSize) private var textSize
    @Environment(\.verticalSizeClass) private var verticalSize
    let move: PlaylistMove
    @ObservedObject var songs: PlaylistSongs
    @State private var destination: Int
    @State private var typed: String

    init(move: PlaylistMove, songs: PlaylistSongs) {
        self.move = move
        self.songs = songs
        _destination = State(initialValue: move.from)
        _typed = State(initialValue: (move.from + 1).formatted(.number.grouping(.never)))
    }

    // The place somebody typed, in the digits of any keyboard.
    private func place(_ text: String) -> Int? {
        let digits = text.filter { !$0.isWhitespace }.map(\.wholeNumberValue)
        guard (1...9).contains(digits.count), !digits.contains(nil) else { return nil }
        let place = digits.reduce(0) { $0 * 10 + ($1 ?? 0) } - 1
        return move.rows.indices.contains(place) ? place : nil
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                VStack(alignment: .leading, spacing: 4) {
                    if verticalSize != .compact {
                        Text(verbatim: move.rows[move.from].track.name)
                            .font(.headline).lineLimit(textSize.isAccessibilitySize ? 1 : 2)
                        Text(verbatim: move.rows[move.from].track.artistLine)
                            .foregroundStyle(.secondary).lineLimit(1)
                    }
                    HStack {
                        Text("New position")
                        Spacer()
                        TextField("New position", text: $typed)
                            .keyboardType(.numberPad)
                            .multilineTextAlignment(.trailing)
                            .monospacedDigit()
                            .frame(minWidth: 44, maxWidth: 80, minHeight: 44)
                            .onChange(of: typed) { _, text in
                                if let place = place(text) { destination = place }
                            }
                        Stepper("New position", value: $destination, in: 0...(move.rows.count - 1))
                            .labelsHidden()
                            .accessibilityValue((destination + 1).formatted())
                    }
                    .onChange(of: destination) { _, to in
                        if place(typed) != to { typed = (to + 1).formatted(.number.grouping(.never)) }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal)
                .padding(.top, 8)
                Divider()
                ScrollViewReader { reader in
                    List {
                        ForEach(Array(move.preview(destination).enumerated()), id: \.element.id) { i, row in
                            HStack(alignment: .firstTextBaseline, spacing: 12) {
                                Text((i + 1).formatted()).monospacedDigit().foregroundStyle(.secondary)
                                VStack(alignment: .leading) {
                                    Text(verbatim: row.track.name).fontWeight(i == destination ? .semibold : .regular)
                                    Text(verbatim: row.track.artistLine).font(.subheadline).foregroundStyle(.secondary)
                                }
                                Spacer(minLength: 0)
                                if i == destination {
                                    Image(systemName: "arrow.up.arrow.down").foregroundStyle(Palette.accent)
                                        .accessibilityHidden(true)
                                }
                            }
                            .accessibilityElement(children: .combine)
                            .accessibilityAddTraits(i == destination ? .isSelected : [])
                            .id(row.id)
                        }
                    }
                    .accessibilityLabel("New order")
                    .listStyle(.plain)
                    .onAppear { reader.scrollTo(move.rows[move.from].id, anchor: .center) }
                    .onChange(of: destination) { _, _ in
                        reader.scrollTo(move.rows[move.from].id, anchor: .center)
                    }
                }
            }
            .disabled(songs.busy)
            .navigationTitle("Move song")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel", systemImage: "xmark") { songs.cancel(move) }
                        .labelStyle(.iconOnly)
                        .disabled(songs.busy)
                }
                ToolbarItem(placement: .confirmationAction) {
                    if songs.busy {
                        ProgressView().accessibilityLabel("Saving…")
                    } else {
                        Button("Save", systemImage: "checkmark") { songs.save(move, to: destination) }
                            .labelStyle(.iconOnly)
                            .disabled(destination == move.from || place(typed) != destination)
                    }
                }
            }
        }
        .interactiveDismissDisabled(songs.busy)
    }
}
