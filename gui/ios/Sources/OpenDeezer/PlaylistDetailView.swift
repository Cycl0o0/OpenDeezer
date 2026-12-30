import SwiftUI

struct PlaylistDetailView: View {
    let playlist: Playlist
    @EnvironmentObject private var player: PlayerController
    @EnvironmentObject private var library: LibraryStore
    @EnvironmentObject private var session: SessionStore
    @EnvironmentObject private var downloads: DownloadStore

    @StateObject private var songs = PlaylistSongs()
    private var trackItems: [PlaylistSong] { songs.rows }
    private var isLoading: Bool { songs.loading }
    private var errorText: String? { songs.failure }
    @State private var playlistForm: PlaylistForm?
    @State private var displayName: String
    @State private var listener: String
    @State private var showDeleteConfirm = false
    @State private var showDeleteError = false
    @State private var linkCopied = false
    @Environment(\.dismiss) private var dismiss

    init(playlist: Playlist) {
        self.playlist = playlist
        _listener = State(initialValue: Engine.libraryListener)
        _displayName = State(initialValue: playlist.name)
    }

    @State private var showSaved = false
    @State private var savedOwner = ""
    /// A page opened from here is over this one, which goes on with an edit.
    @State private var isCovered = false

    var body: some View {
        List {
            Section {
                header
            }
            .listRowInsets(EdgeInsets())
            .listRowBackground(Color.clear)
            .listRowSeparator(.hidden)

            if isLoading {
                ProgressView().frame(maxWidth: .infinity)
            } else if let error = errorText {
                ContentUnavailableMessage(
                    systemImage: "wifi.slash", title: "Couldn't load playlist", message: error,
                    retry: { Task { await load() } }
                )
            } else if trackItems.isEmpty {
                ContentUnavailableMessage(
                    systemImage: "music.note.list", title: "Playlists",
                    message: String(localized: "This playlist is empty.")
                )
            } else {
                if songs.repeated {
                    Text("You can’t move songs in a playlist with repeated tracks.")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
                ForEach(Array(trackItems.enumerated()), id: \.element.id) { index, item in
                    playlistTrackRow(item, at: index)
                }
            }
        }
        .listStyle(.plain)
        .navigationBarTitleDisplayMode(.inline)
        .savedSheet(showing: $showSaved, owner: savedOwner,
                    source: SavedSource(kind: "playlist", id: playlist.id, title: title, cover: playlist.artworkUrl))
        .toolbar {
            // Rename and delete stay with the owner. Download stays on a paid
            // plan. Copy and Share are the page the playlist already names.
            ToolbarItem(placement: .topBarTrailing) {
                Menu {
                    DeezerLinks.menuItems(kind: "playlist", id: playlist.id, copied: $linkCopied)
                    if isPremium {
                        Button {
                            savedOwner = session.savedOwner
                            showSaved = true
                        } label: {
                            Label("Save offline…", systemImage: "arrow.down.circle")
                        }
                        .disabled(session.savedOwner.isEmpty || listener != Engine.libraryListener)
                        Button {
                            downloads.downloadPlaylist(id: playlist.id, name: title, isPremium: true)
                        } label: {
                            Label("Download Playlist", systemImage: "square.and.arrow.down")
                        }
                    }
                    if library.owns(playlist) && !songs.busy {
                        Button { playlistForm = PlaylistForm(listener: listener, playlistID: playlist.id) } label: {
                            Label("Edit Playlist", systemImage: "pencil")
                        }
                        Button(role: .destructive) { showDeleteConfirm = true } label: {
                            Label("Delete Playlist", systemImage: "trash")
                        }
                    }
                } label: {
                    Image(systemName: "ellipsis.circle")
                }
                .accessibilityLabel("More")
            }
        }
        .linkCopiedAlert($linkCopied)
        .sheet(item: $playlistForm) { form in
            PlaylistFormView(form: form) { _, title in displayName = title }
        }
        .sheet(item: Binding(get: { songs.draft }, set: { [draft = songs.draft] item in
            if item == nil { songs.cancel(draft) }
        })) { move in
            PlaylistMoveSheet(move: move, songs: songs)
        }
        .safeAreaInset(edge: .top) {
            // Keep an uncertain reply visible after the sheet has gone away,
            // even if the listener was editing the last row of the list.
            if let notice = songs.notice {
                VStack(alignment: .leading, spacing: 6) {
                    Text(notice).font(.callout)
                    Button("Reload") { Task { await load() } }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding()
                .background(.bar)
            }
        }
        .confirmationDialog("Delete this playlist?", isPresented: $showDeleteConfirm, titleVisibility: .visible) {
            Button("Delete Playlist", role: .destructive) {
                Task {
                    let deleted = await library.deletePlaylist(playlist.id, listener: listener)
                    guard listener == Engine.libraryListener else { return }
                    if deleted {
                        dismiss()
                    } else {
                        showDeleteError = true
                    }
                }
            }
        }
        .alert("Delete Playlist", isPresented: $showDeleteError) {
            Button("Done", role: .cancel) {}
        } message: {
            Text("Try again later.")
        }
        .task(id: session.listenerEpoch) { await load() }
        .onChange(of: session.listenerEpoch) { _, epoch in
            if epoch == nil { songs.close() }
        }
        .onDisappear {
            // On an iPad the player covers the page too.
            if !isCovered, !Navigation.shared.showNowPlaying { songs.leave() }
        }
        .refreshable { await load() }
        .opensPages(isCovered: $isCovered)
    }

    private var header: some View {
        VStack(spacing: 10) {
            RemoteArtwork(url: playlist.artworkUrl, cornerRadius: 12)
                .frame(width: 180, height: 180)
                .shadow(radius: 10, y: 6)
            Text(title).font(.title2.bold()).multilineTextAlignment(.center)
            (Text(playlist.owner.isEmpty ? "" : playlist.owner + " · ") + Text("\(displayTrackCount) songs"))
                .font(.footnote)
                .foregroundStyle(.secondary)

            Button {
                guard !tracks.isEmpty else { return }
                player.playQueue(tracks, startAt: 0)
            } label: {
                // Not a Label: a list tints its icon, purple on purple.
                HStack {
                    Image(systemName: "play.fill").accessibilityHidden(true)
                    Text("Play")
                }
                .frame(maxWidth: .infinity)
            }
            .glassButton(prominent: true)
            .tint(Palette.fill)
            .padding(.horizontal, 40)
            .padding(.top, 4)
            .disabled(tracks.isEmpty)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 20)
    }

    private func load() async {
        await songs.load(playlist, owner: listener, session: session, library: library)
    }

    /// Deezer does not name somebody else's playlist when it is opened by its link.
    private var title: String { displayName.isEmpty ? String(localized: "Playlist") : displayName }

    private var isPremium: Bool { session.account?.premium ?? false }

    private var displayTrackCount: Int {
        isLoading || errorText != nil ? playlist.trackCount : trackItems.count
    }

    private var tracks: [Track] { trackItems.map(\.track) }

    @ViewBuilder
    private func playlistTrackRow(_ item: PlaylistSong, at index: Int) -> some View {
        let movable = songs.supportsOrder && !songs.repeated
        TrackRow(
            track: item.track,
            tracks: tracks,
            showArtwork: false,
            indexLabel: index + 1,
            moveSong: movable ? { songs.begin(item) } : nil,
            onRemove: songs.canEdit ? { songs.remove(item) } : nil
        )
    }
}
