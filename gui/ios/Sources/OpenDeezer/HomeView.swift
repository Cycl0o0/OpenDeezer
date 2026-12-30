import SwiftUI

struct HomeView: View {
    @EnvironmentObject private var player: PlayerController
    @EnvironmentObject private var library: LibraryStore
    @EnvironmentObject private var session: SessionStore

    @State private var home: HomeResponse?
    /// What Deezer picks for the listener; nil until it answered.
    @State private var sections: [HomeSection]?
    @State private var sectionsReadAt = Date.distantPast
    @State private var savedPlayback: Engine.SavedPlayback?
    @State private var dismissFailed = false
    @State private var resuming = false
    @State private var isLoading = true
    @State private var errorText: String?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 28) {
                Text(greeting)
                    .font(.largeTitle.bold())
                    .padding(.horizontal, 20)
                    .padding(.top, 4)

                quickPicks

                if let saved = savedPlayback, !player.hasNowPlaying {
                    let track = saved.tracks[saved.index]
                    HStack(spacing: 0) {
                        Button {
                            guard let listener = SessionStore.shared.listenerOnScreen else { return }
                            resuming = true
                            Task {
                                if await player.resumeSavedPlayback(listener) {
                                    savedPlayback = nil
                                }
                                resuming = false
                            }
                        } label: {
                            HStack(spacing: 12) {
                                Image(systemName: "play.fill")
                                    .foregroundStyle(Palette.accent)
                                    .accessibilityHidden(true)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text("Resume playback")
                                        .font(.subheadline.weight(.semibold))
                                        .foregroundStyle(.primary)
                                    Text(track.name)
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1)
                                }
                                Spacer()
                            }
                            .padding(14)
                            .contentShape(Rectangle())
                        }
                        .accessibilityLabel(Text("Resume playback"))
                        .accessibilityValue(track.name)
                        Button {
                            guard let listener = SessionStore.shared.listenerOnScreen else { return }
                            Task {
                                if await Engine.clearSavedPlayback(listener) {
                                    savedPlayback = nil
                                } else {
                                    dismissFailed = true
                                }
                            }
                        } label: {
                            Image(systemName: "xmark")
                                .foregroundStyle(.secondary)
                                .frame(width: 44, height: 44)
                                .contentShape(Rectangle())
                        }
                        .accessibilityLabel("Dismiss")
                        .padding(.trailing, 4)
                    }
                    .buttonStyle(.plain)
                    .disabled(resuming)
                    .background(Palette.card, in: RoundedRectangle(cornerRadius: 12))
                    .padding(.horizontal, 20)
                    .alert("Couldn't delete the saved session", isPresented: $dismissFailed) {
                        Button("Done", role: .cancel) {}
                    }
                }

                if isLoading {
                    ProgressView().frame(maxWidth: .infinity).padding(.top, 40)
                } else if let error = errorText {
                    ContentUnavailableMessage(
                        systemImage: "wifi.slash", title: "Couldn't load Home", message: error,
                        retry: { Task { await load() } }
                    )
                        .padding(.top, 24)
                } else {
                    if let sections {
                        ForEach(Array(sections.enumerated()), id: \.offset) { _, section in
                            SectionHeader(verbatim: section.title)
                            HomeRail(cards: section.cards)
                        }
                    } else {
                        ProgressView().frame(maxWidth: .infinity).padding(.vertical, 24)
                    }
                    // The charts take the place of what Deezer picks when there is nothing.
                    if sections?.isEmpty == true, let tracks = home?.topTracks, !tracks.isEmpty {
                        SectionHeader(title: "Top Tracks")
                        TrackRail(tracks: tracks)
                    }
                    if let playlists = library.playlists.isEmpty ? home?.playlists : library.playlists, !playlists.isEmpty {
                        SectionHeader(title: "Your Playlists")
                        PlaylistRail(playlists: playlists)
                    }
                    if sections?.isEmpty == true, let albums = home?.topAlbums, !albums.isEmpty {
                        SectionHeader(title: "Top Albums")
                        AlbumRail(albums: albums)
                    }
                }
            }
            .padding(.bottom, 24)
        }
        .navigationTitle("")
        .opensPages()
        .navigationBarHidden(true)
        .task { await load() }
        .task { await loadSections() }
        .refreshable {
            sectionsReadAt = .distantPast
            async let picks: Void = loadSections()
            await load()
            await picks
        }
    }

    private var greeting: String {
        let hour = Calendar.current.component(.hour, from: Date())
        switch hour {
        case 5..<12: return String(localized: "Good morning")
        case 12..<18: return String(localized: "Good afternoon")
        default: return String(localized: "Good evening")
        }
    }

    private var quickPicks: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 12) {
                NavigationLink { LikedSongsView() } label: {
                    QuickPickCard(title: "Liked Songs", systemImage: "heart.fill")
                }
                NavigationLink { FlowView() } label: {
                    QuickPickCard(title: "Flow", systemImage: "waveform")
                }
                NavigationLink { ExploreView() } label: {
                    QuickPickCard(title: "Explore", systemImage: "square.grid.2x2.fill")
                }
                NavigationLink { ChartsView() } label: {
                    QuickPickCard(title: "Charts", systemImage: "chart.line.uptrend.xyaxis")
                }
                NavigationLink { PodcastsView() } label: {
                    QuickPickCard(title: "Podcasts", systemImage: "mic.fill")
                }
                NavigationLink { HistoryView() } label: {
                    QuickPickCard(title: "Recently Played", systemImage: "clock.arrow.circlepath")
                }
            }
            .padding(.horizontal, 20)
        }
        .buttonStyle(.plain)
    }

    /// Reads them again only when they are half an hour old: Back from a page finds them as they were.
    private func loadSections() async {
        guard Date().timeIntervalSince(sectionsReadAt) > 30 * 60 else { return }
        if let found = try? await Engine.homeSections() {
            sections = found
            sectionsReadAt = Date()
        } else {
            sections = sections ?? []
        }
    }

    private func load() async {
        isLoading = home == nil
        do {
            home = try await Engine.home()
            errorText = nil
        } catch {
            if home == nil { errorText = error.localizedDescription }
        }
        isLoading = false
        savedPlayback = await Engine.savedPlayback()
        await library.refreshPlaylists()
    }
}

// MARK: - Reusable pieces

struct SectionHeader: View {
    private let title: Text
    init(title: LocalizedStringKey) { self.title = Text(title) }
    /// For a title that comes from Deezer, in the listener's language already.
    init(verbatim title: String) { self.title = Text(verbatim: title) }

    var body: some View {
        title
            .font(.title2.bold())
            .padding(.horizontal, 20)
    }
}

struct QuickPickCard: View {
    let title: LocalizedStringKey
    let systemImage: String

    var body: some View {
        Label {
            Text(title).foregroundStyle(.primary).lineLimit(1)
        } icon: {
            Image(systemName: systemImage).foregroundStyle(Palette.accent)
        }
        .font(.subheadline.weight(.semibold))
        .padding(.horizontal, 16)
        .frame(minHeight: 44)
        .background(Palette.card, in: RoundedRectangle(cornerRadius: 12))
    }
}

struct TrackRail: View {
    let tracks: [Track]
    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(alignment: .top, spacing: 16) {
                ForEach(tracks) { track in
                    TrackTile(track: track, tracks: tracks)
                }
            }
            .padding(.horizontal, 20)
        }
    }
}

/// The cards of a Home section, in Deezer's order whatever their kinds are.
struct HomeRail: View {
    let cards: [HomeCard]

    var body: some View {
        let songs = cards.compactMap(\.track)
        ScrollView(.horizontal, showsIndicators: false) {
            LazyHStack(alignment: .top, spacing: 16) {
                ForEach(Array(cards.enumerated()), id: \.offset) { _, card in
                    if let track = card.track {
                        TrackTile(track: track, tracks: songs, startsMix: card.mix == true)
                    } else if let album = card.album {
                        tile(album.artworkUrl, album.name, Text(verbatim: album.artistLine)) { AlbumDetailView(album: album) }
                    } else if let artist = card.artist {
                        tile(artist.artworkUrl, artist.name, artist.nbFans > 0 ? Text("\(artist.nbFans) fans") : Text(verbatim: ""), radius: 65) {
                            ArtistView(artistID: artist.id, artistName: artist.name)
                        }
                    } else if let playlist = card.playlist {
                        tile(playlist.artworkUrl, playlist.name, playlist.trackCount > 0 ? Text("\(playlist.trackCount) songs") : Text(verbatim: playlist.owner)) {
                            PlaylistDetailView(playlist: playlist)
                        }
                    } else if let podcast = card.podcast {
                        tile(podcast.artworkUrl, podcast.name, Text(verbatim: podcast.description)) { PodcastDetailView(podcast: podcast) }
                    }
                }
            }
            .padding(.horizontal, 20)
        }
    }

    private func tile<Page: View>(
        _ artwork: String, _ name: String, _ caption: Text, radius: CGFloat = 10, @ViewBuilder page: @escaping () -> Page
    ) -> some View {
        NavigationLink(destination: page) {
            VStack(alignment: .leading, spacing: 6) {
                RemoteArtwork(url: artwork, cornerRadius: radius)
                    .frame(width: 130, height: 130)
                Text(name).font(.subheadline.weight(.semibold)).lineLimit(1).foregroundStyle(.primary)
                caption.font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
            .frame(width: 130, alignment: .leading)
        }
        .buttonStyle(.plain)
    }
}

struct TrackTile: View {
    let track: Track
    let tracks: [Track]
    var startsMix = false
    @EnvironmentObject private var player: PlayerController
    @State private var linkCopied = false
    @State private var details: Track?

    var body: some View {
        Button {
            if startsMix { player.startRadio(seededBy: track) } else { player.play(track, in: tracks) }
        } label: {
            VStack(alignment: .leading, spacing: 6) {
                RemoteArtwork(url: track.artworkUrl, cornerRadius: 10)
                    .frame(width: 130, height: 130)
                Text(track.name)
                    .font(.subheadline.weight(.semibold))
                    .lineLimit(1)
                    .foregroundStyle(.primary)
                Text(track.artistLine)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            .frame(width: 130)
        }
        .buttonStyle(.plain)
        .contextMenu {
            DeezerLinks.menuItems(kind: track.isEpisode ? "episode" : "track", id: track.id, copied: $linkCopied)
            if !track.isEpisode { SongPlaceItems(track: track, details: $details) }
        }
        .sheet(item: $details) { SongDetailsSheet(track: $0) }
        .linkCopiedAlert($linkCopied)
    }
}

struct AlbumRail: View {
    let albums: [Album]
    /// One for each album, instead of its artists.
    var captions: [String]?
    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            LazyHStack(alignment: .top, spacing: 16) {
                ForEach(Array(albums.enumerated()), id: \.element.id) { index, album in
                    NavigationLink { AlbumDetailView(album: album) } label: {
                        VStack(alignment: .leading, spacing: 6) {
                            RemoteArtwork(url: album.artworkUrl, cornerRadius: 10)
                                .frame(width: 130, height: 130)
                            Text(album.name).font(.subheadline.weight(.semibold)).lineLimit(1).foregroundStyle(.primary)
                            Text(captions?[index] ?? album.artistLine).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                        }
                        .frame(width: 130)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 20)
        }
    }
}

struct PlaylistRail: View {
    let playlists: [Playlist]
    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(alignment: .top, spacing: 16) {
                ForEach(playlists) { playlist in
                    NavigationLink { PlaylistDetailView(playlist: playlist) } label: {
                        VStack(alignment: .leading, spacing: 6) {
                            RemoteArtwork(url: playlist.artworkUrl, cornerRadius: 10)
                                .frame(width: 130, height: 130)
                            Text(playlist.name).font(.subheadline.weight(.semibold)).lineLimit(1).foregroundStyle(.primary)
                            Text("\(playlist.trackCount) songs").font(.caption).foregroundStyle(.secondary)
                        }
                        .frame(width: 130)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 20)
        }
    }
}
