import SwiftUI

struct LibraryView: View {
    @EnvironmentObject private var library: LibraryStore
    @EnvironmentObject private var session: SessionStore
    @State private var playlistForm: PlaylistForm?
    @State private var showSettings = false
    @State private var playlistPendingDeletion: PlaylistForm?
    @State private var showDeleteConfirm = false
    @State private var showDeleteError = false

    var body: some View {
        List {
            Section {
                SavedListsButton()
                if session.account?.premium == true {
                    Button { DownloadStore.shared.openExports() } label: {
                        Label("Downloads", systemImage: "arrow.down.to.line")
                    }
                }
                NavigationLink { LikedSongsView() } label: {
                    Label("Liked Songs", systemImage: "heart.fill")
                }
                NavigationLink { FlowView() } label: {
                    Label("Flow", systemImage: "waveform")
                }
                NavigationLink { ExploreView() } label: {
                    Label("Explore", systemImage: "square.grid.2x2.fill")
                }
                NavigationLink { ChartsView() } label: {
                    Label("Charts", systemImage: "chart.line.uptrend.xyaxis")
                }
                NavigationLink { PodcastsView() } label: {
                    Label("Podcasts", systemImage: "mic.fill")
                }
                NavigationLink { HistoryView() } label: {
                    Label("Recently Played", systemImage: "clock.arrow.circlepath")
                }
            }

            Section {
                NavigationLink {
                    List {
                        if let albums = library.shelves?.albums {
                            if albums.isEmpty { Text("No saved albums").foregroundStyle(.secondary) }
                            ForEach(albums) { album in LibraryAlbumRow(album: album) }
                        } else { ShelfRetry() }
                    }
                    .navigationTitle("Albums")
                    .opensPages()
                    .refreshable { await library.refreshPlaylists() }
                    .libraryEditAlert()
                } label: { Label("Albums", systemImage: "square.stack") }
                NavigationLink {
                    List {
                        if let artists = library.shelves?.artists {
                            if artists.isEmpty { Text("No followed artists").foregroundStyle(.secondary) }
                            ForEach(artists) { artist in LibraryArtistRow(artist: artist) }
                        } else { ShelfRetry() }
                    }
                    .navigationTitle("Artists")
                    .opensPages()
                    .refreshable { await library.refreshPlaylists() }
                    .libraryEditAlert()
                } label: { Label("Artists", systemImage: "person.2") }
            }

            Section("Playlists") {
                if library.isLoading && library.playlists.isEmpty {
                    ProgressView()
                        .frame(maxWidth: .infinity)
                        .listRowSeparator(.hidden)
                } else if library.playlistsFailed && library.playlists.isEmpty {
                    Button {
                        Task { await library.refreshPlaylists() }
                    } label: {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Couldn't load this list")
                            Text("Retry")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                }
                if !library.isLoading && !library.playlists.isEmpty && library.shelves?.playlists == nil { ShelfRetry() }
                ForEach(library.playlists) { playlist in
                    NavigationLink { PlaylistDetailView(playlist: playlist) } label: {
                        HStack {
                            RemoteArtwork(url: playlist.artworkUrl, cornerRadius: 6)
                                .frame(width: 40, height: 40)
                            VStack(alignment: .leading) {
                                Text(playlist.name)
                                Text("\(playlist.trackCount) songs").font(.caption).foregroundStyle(.secondary)
                            }
                        }
                    }
                    .libraryAction(.playlist, id: playlist.id)
                    .swipeActions(allowsFullSwipe: false) {
                        if library.owns(playlist) {
                            Button(role: .destructive) {
                                playlistPendingDeletion = PlaylistForm(playlistID: playlist.id)
                                showDeleteConfirm = true
                            } label: {
                                Label("Delete Playlist", systemImage: "trash")
                            }
                        }
                    }
                }

                Button {
                    playlistForm = PlaylistForm()
                } label: {
                    Label("New Playlist", systemImage: "plus.circle.fill")
                }
            }
        }
        .navigationTitle("Library")
        .opensPages()
        .libraryEditAlert()
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button { showSettings = true } label: {
                    Image(systemName: "gearshape")
                }
                .accessibilityLabel("Settings")
            }
        }
        .sheet(isPresented: $showSettings) { SettingsView() }
        .sheet(item: $playlistForm) { form in
            PlaylistFormView(form: form)
        }
        .confirmationDialog("Delete this playlist?", isPresented: $showDeleteConfirm, titleVisibility: .visible) {
            Button("Delete Playlist", role: .destructive) {
                guard let form = playlistPendingDeletion, let id = form.playlistID else { return }
                playlistPendingDeletion = nil
                Task {
                    if !(await library.deletePlaylist(id, listener: form.listener)), form.isCurrent { showDeleteError = true }
                }
            }
            Button("Cancel", role: .cancel) { playlistPendingDeletion = nil }
        }
        .alert("Delete Playlist", isPresented: $showDeleteError) {
            Button("Done", role: .cancel) {}
        } message: {
            Text("Try again later.")
        }
        .task { await library.refreshAll() }
        .refreshable { await library.refreshAll() }
    }
}

struct LikedSongsView: View {
    @EnvironmentObject private var session: SessionStore
    @EnvironmentObject private var library: LibraryStore
    @EnvironmentObject private var player: PlayerController
    @State private var isLoading = true

    var body: some View {
        Group {
            if isLoading && library.favorites.isEmpty {
                ProgressView()
            } else if library.favoritesFailed && library.favorites.isEmpty {
                ContentUnavailableMessage(
                    systemImage: "wifi.exclamationmark",
                    title: "Couldn't load this list",
                    message: "",
                    retry: {
                        Task {
                            isLoading = true
                            await library.refreshFavorites()
                            isLoading = false
                        }
                    }
                )
            } else if library.favorites.isEmpty {
                ContentUnavailableMessage(
                    systemImage: "heart", title: "No liked songs",
                    message: String(localized: "Tracks you like will show up here.")
                )
            } else {
                List {
                    ForEach(library.favorites) { track in
                        TrackRow(track: track, tracks: library.favorites)
                    }
                }
                .listStyle(.plain)
            }
        }
        .navigationTitle("Liked Songs")
        .opensPages()
        .toolbar {
            if session.account?.premium == true {
                SavedListsButton(source: SavedSource(kind: "liked", id: "", title: "", cover: ""))
            }
        }
        .task {
            await library.refreshFavorites()
            isLoading = false
        }
        .refreshable { await library.refreshFavorites() }
    }
}

/// Standard Apple-Music-style track row used across list-based screens.
struct TrackRow: View {
    let track: Track
    let tracks: [Track]
    var showArtwork: Bool = true
    var indexLabel: Int? = nil
    var isInItsAlbum = false
    var onPlay: () -> Void = {}
    /// Plays the row in place of the list, as Flow does with its own queue.
    var playSelection: (() -> Void)? = nil
    var recommendation: ((Bool) -> Void)? = nil
    var moveSong: (() -> Void)? = nil
    /// Owned-playlist removal. Kept in the same trailing swipe as Like, so a
    /// second swipeActions on the caller cannot replace the heart.
    var onRemove: (() -> Void)? = nil

    @EnvironmentObject private var player: PlayerController
    @EnvironmentObject private var library: LibraryStore
    @EnvironmentObject private var session: SessionStore
    @EnvironmentObject private var downloads: DownloadStore
    @State private var details: Track?
    @State private var playlistPicker: PlaylistAddition?
    @State private var linkCopied = false

    var body: some View {
        Button {
            playRow()
        } label: {
            HStack(spacing: 12) {
                if let indexLabel {
                    Text("\(indexLabel)")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                        .frame(width: 20, alignment: .trailing)
                }
                if showArtwork {
                    RemoteArtwork(url: track.artworkUrl, cornerRadius: 6)
                        .frame(width: 46, height: 46)
                }
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(track.name)
                            .font(.body)
                            .lineLimit(1)
                            .foregroundStyle(isCurrent ? Palette.accent : .primary)
                        if track.explicit { ExplicitBadge() }
                    }
                    Text(track.artistLine)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
                Spacer()
                if downloads.isOffline(track.id) {
                    Image(systemName: "arrow.down.circle.fill")
                        .foregroundStyle(Palette.accent)
                        .font(.caption)
                        .accessibilityLabel("Downloaded")
                }
                if isCurrent && player.isPlaying {
                    Image(systemName: "speaker.wave.2.fill")
                        .foregroundStyle(Palette.accent)
                        .font(.caption)
                        .accessibilityLabel("Playing")
                } else {
                    Text(track.durationText)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .swipeActions(edge: .trailing, allowsFullSwipe: onRemove == nil) {
            if let onRemove {
                Button(role: .destructive, action: onRemove) {
                    Label("Remove", systemImage: "minus.circle")
                }
            }
            Button {
                library.toggleFavorite(track)
            } label: {
                Label(
                    library.isFavorite(track.id) ? "Unlike" : "Like",
                    systemImage: library.isFavorite(track.id) ? "heart.slash" : "heart"
                )
            }
            .tint(Palette.fill)
        }
        .swipeActions(edge: .leading) {
            Button {
                playlistPicker = PlaylistAddition(source: .track(track.id), title: track.name)
            } label: {
                Label("Add", systemImage: "plus")
            }
            .tint(.blue)
        }
        .sheet(item: $playlistPicker) { AddToPlaylistSheet(picker: $0) }
        .sheet(item: $details) { SongDetailsSheet(track: $0) }
        .accessibilityActions {
            if let moveSong { Button("Move song", action: moveSong) }
        }
        .contextMenu {
            Button {
                playRow()
            } label: {
                Label("Play", systemImage: "play.fill")
            }
            if let moveSong {
                Button(action: moveSong) {
                    Label("Move song…", systemImage: "arrow.up.arrow.down")
                }
            }
            if let recommendation {
                Button { recommendation(true) } label: {
                    Label("Block from recommendations…", systemImage: "hand.thumbsdown")
                }
                Button { recommendation(false) } label: {
                    Label("Allow in recommendations…", systemImage: "arrow.uturn.backward")
                }
            }
            Button {
                player.playNext(track)
            } label: {
                Label("Play Next", systemImage: "text.line.first.and.arrowtriangle.forward")
            }
            Button {
                player.addToQueue(track)
            } label: {
                Label("Add to Queue", systemImage: "text.append")
            }
            Button {
                player.startRadio(seededBy: track)
            } label: {
                Label("Start Radio", systemImage: "dot.radiowaves.left.and.right")
            }
            Button {
                library.toggleFavorite(track)
            } label: {
                Label(library.isFavorite(track.id) ? "Unlike" : "Like", systemImage: library.isFavorite(track.id) ? "heart.slash" : "heart")
            }
            Button {
                playlistPicker = PlaylistAddition(source: .track(track.id), title: track.name)
            } label: {
                Label("Add to Playlist", systemImage: "text.badge.plus")
            }
            DeezerLinks.menuItems(kind: track.isEpisode ? "episode" : "track", id: track.id, copied: $linkCopied)
            // Downloads save the full track to disk — premium-only, so they're
            // shown only for paid accounts (Free streams but can't download).
            if session.account?.premium == true {
                if downloads.isOffline(track.id) {
                    Label("Available Offline", systemImage: "checkmark.circle.fill")
                } else {
                    Button {
                        downloads.downloadForOffline(track, isPremium: true)
                    } label: {
                        Label("Download for Offline", systemImage: "arrow.down.circle")
                    }
                }
                Button {
                    downloads.download(track, isPremium: true)
                } label: {
                    Label("Download", systemImage: "square.and.arrow.down")
                }
            }
            SongPlaceItems(track: track, isInItsAlbum: isInItsAlbum, details: $details)
        }
        .linkCopiedAlert($linkCopied)
    }

    private func playRow() {
        onPlay()
        if let playSelection { playSelection() }
        else { player.play(track, in: tracks) }
    }

    private var isCurrent: Bool { player.current?.id == track.id }
}

private struct ShelfRetry: View {
    @EnvironmentObject private var library: LibraryStore

    var body: some View {
        if library.isLoading {
            ProgressView()
        } else {
            Button("Retry") { Task { await library.refreshPlaylists() } }
        }
    }
}

struct LibraryArtistRow: View {
    let artist: ArtistInfo
    var body: some View {
        NavigationLink { ArtistView(artistID: artist.id, artistName: artist.name) } label: {
            HStack {
                RemoteArtwork(url: artist.artworkUrl, cornerRadius: 22)
                    .frame(width: 44, height: 44)
                    .clipShape(Circle())
                Text(artist.name)
            }
        }
        .libraryAction(.artist, id: artist.id)
    }
}

struct LibraryAlbumRow: View {
    let album: Album
    var body: some View {
        NavigationLink { AlbumDetailView(album: album) } label: {
            HStack {
                RemoteArtwork(url: album.artworkUrl, cornerRadius: 6)
                    .frame(width: 44, height: 44)
                VStack(alignment: .leading) {
                    Text(album.name)
                    Text(album.artistLine).font(.caption).foregroundStyle(.secondary)
                }
            }
        }
        .libraryAction(.album, id: album.id)
    }
}

enum ShelfKind: String { case album, artist, playlist }

private struct LibraryAction: ViewModifier {
    @EnvironmentObject private var library: LibraryStore
    let kind: ShelfKind
    let id: String

    private var saved: Bool? {
        guard let shelves = library.shelves else { return nil }
        switch kind {
        case .album: return shelves.albums?.contains { $0.id == id }
        case .artist: return shelves.artists?.contains { $0.id == id }
        case .playlist:
            guard let lists = shelves.playlists else { return nil }
            let match = lists.first { $0.id == id }
            guard match.map({ library.owns($0) }) != true else { return nil }
            return match != nil
        }
    }

    func body(content: Content) -> some View {
        HStack {
            content
            if let saved {
                Button {
                    library.setSaved(kind.rawValue, id: id, on: !saved)
                } label: {
                    Image(systemName: saved ? "heart.fill" : "heart")
                        .foregroundStyle(Palette.accent)
                        .frame(width: 44, height: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
                .accessibilityLabel(saved ? Text("Remove") : Text("Save"))
                .disabled(library.updatingShelf)
            }
        }
    }
}

extension View {
    func libraryAction(_ kind: ShelfKind, id: String) -> some View {
        modifier(LibraryAction(kind: kind, id: id))
    }

    func libraryEditAlert() -> some View {
        modifier(LibraryEditAlert())
    }
}

private struct LibraryEditAlert: ViewModifier {
    @EnvironmentObject private var library: LibraryStore

    func body(content: Content) -> some View {
        content.alert("Couldn’t update library", isPresented: $library.editFailed) {
            Button("Done", role: .cancel) {}
        } message: { Text("Try again later.") }
    }
}
