import SwiftUI

struct AlbumDetailView: View {
    /// Without an id until it is loaded, when only a `song` of it is known.
    @State private var album: Album
    private let song: Track?
    @EnvironmentObject private var player: PlayerController
    @EnvironmentObject private var session: SessionStore
    @EnvironmentObject private var downloads: DownloadStore

    @State private var tracks: [Track] = []
    @State private var isLoading = true
    @State private var errorText: String?
    @State private var details: AlbumDetails?
    /// A song the listener uploaded.
    @State private var hasNoAlbum = false
    @State private var playlistPicker: PlaylistAddition?
    @State private var linkCopied = false

    init(album: Album) {
        _album = State(initialValue: album)
        song = nil
    }

    init(of song: Track) {
        _album = State(initialValue: Album(id: "", name: song.albumName, artists: song.artists, artworkUrl: song.artworkUrl))
        self.song = song
    }

    private var isPremium: Bool { session.account?.premium ?? false }

    @State private var showSaved = false
    @State private var savedOwner = ""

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
                    systemImage: "wifi.slash", title: "Couldn't load album", message: error,
                    retry: { Task { await load() } }
                )
            } else if hasNoAlbum {
                ContentUnavailableMessage(
                    systemImage: "square.stack", title: "Couldn't load album",
                    message: String(localized: "This song is not part of an album.")
                )
            } else if tracks.isEmpty {
                ContentUnavailableMessage(
                    systemImage: "square.stack", title: "Albums",
                    message: String(localized: "This album is empty.")
                )
            } else {
                ForEach(Array(tracks.enumerated()), id: \.offset) { index, track in
                    TrackRow(track: track, tracks: tracks, showArtwork: false, indexLabel: index + 1, isInItsAlbum: true)
                }
                AlbumNotes(tracks: tracks, details: details)
                    .listRowSeparator(.hidden, edges: .bottom)
            }
        }
        .listStyle(.plain)
        .navigationBarTitleDisplayMode(.inline)
        .savedSheet(showing: $showSaved, owner: savedOwner,
                    source: SavedSource(kind: "album", id: album.id, title: album.name, cover: album.artworkUrl))
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Menu {
                    DeezerLinks.menuItems(kind: "album", id: album.id, copied: $linkCopied)
                    Button {
                        playlistPicker = PlaylistAddition(source: .album(album.id), title: album.name)
                    } label: {
                        Label("Add Album to Playlist", systemImage: "text.badge.plus")
                    }
                    if isPremium {
                        Button {
                            savedOwner = session.savedOwner
                            showSaved = true
                        } label: {
                            Label("Save offline…", systemImage: "arrow.down.circle")
                        }
                        .disabled(session.savedOwner.isEmpty)
                        Button {
                            downloads.downloadAlbum(id: album.id, name: album.name, isPremium: true)
                        } label: {
                            Label("Download Album", systemImage: "square.and.arrow.down")
                        }
                    }
                } label: {
                    Image(systemName: "ellipsis.circle")
                }
                .accessibilityLabel("More")
                .disabled(album.id.isEmpty)
            }
        }
        .sheet(item: $playlistPicker) { AddToPlaylistSheet(picker: $0) }
        .linkCopiedAlert($linkCopied)
        .task { await load() }
        // The tracks do not wait for these: a page without them is complete.
        .task(id: album.id) {
            if !album.id.isEmpty { details = (try? await Engine.albumDetails(album.id)) ?? details }
        }
        .opensPages(isAbout: isAbout)
        .refreshable { await load() }
    }

    private var header: some View {
        VStack(spacing: 10) {
            RemoteArtwork(url: album.artworkUrl, cornerRadius: 12)
                .frame(width: 180, height: 180)
                .shadow(radius: 10, y: 6)
            Text(album.name).font(.title2.bold()).multilineTextAlignment(.center)
            VStack(spacing: 0) {
                ForEach((details?.artists ?? album.artists).withPage.prefix(3), id: \.id) { artist in
                    Button { Navigation.shared.open(.artist(id: artist.id, name: artist.name)) } label: {
                        Text(artist.name).font(.subheadline.weight(.semibold)).lineLimit(1).tapTarget()
                    }
                    .buttonStyle(.borderless)
                    .foregroundStyle(Palette.accent)
                }
                Text(details?.headline ?? " ") // keeps its place while loading
                    .font(.footnote).foregroundStyle(.secondary)
                    .accessibilityHidden(details == nil)
            }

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

    private func isAbout(_ page: Navigation.Page) -> Bool {
        switch page {
        case .album(let other): other.id == album.id
        case .albumOf(let track): tracks.contains { $0.id == track.id }
        case .artist, .playlist, .podcast: false
        }
    }

    private func load() async {
        isLoading = tracks.isEmpty
        do {
            if let song, album.id.isEmpty {
                if let found = try await Engine.trackDetails(song.id).album {
                    album = found
                } else {
                    hasNoAlbum = true
                    isLoading = false
                    return
                }
            }
            tracks = try await Engine.albumTracks(album.id)
            if album.name.isEmpty, let first = tracks.first { // opened by its link
                album = Album(id: album.id, name: first.albumName, artists: first.artists, artworkUrl: first.artworkUrl)
            }
            errorText = nil
        } catch {
            if tracks.isEmpty { errorText = error.localizedDescription }
        }
        isLoading = false
    }
}
