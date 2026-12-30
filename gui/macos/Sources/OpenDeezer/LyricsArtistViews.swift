import SwiftUI

// MARK: - Lyrics

// LyricsView — a side panel with the now-playing track's lyrics.
// Synced lyrics highlight the active line and auto-scroll, driven by the same
// periodic UI tick that advances the progress bar (PlaybackClock).
struct LyricsView: View {
    @EnvironmentObject var app: AppState
    @ObservedObject var clock: PlaybackClock

    private var synced: [LyricLine] { app.currentLyrics?.synced ?? [] }
    private var isSynced: Bool { (app.currentLyrics?.isSynced ?? false) && !synced.isEmpty }
    private var plain: String { app.currentLyrics?.plain ?? "" }

    // The active line is the last one whose timestamp has been reached.
    private var activeIndex: Int? {
        guard isSynced else { return nil }
        let pos = clock.positionMs
        var idx: Int?
        for (i, line) in synced.enumerated() {
            if line.timeMs <= pos { idx = i } else { break }
        }
        return idx
    }

    var body: some View {
        VStack(spacing: 0) {
            header
            Divider().overlay(DZ.hairline)
            content
        }
        .onAppear { app.loadLyricsIfNeeded() }
        // Refetch when the track changes while the panel is open.
        .onChange(of: app.current?.id) { _, _ in app.loadLyricsIfNeeded() }
    }

    private var header: some View {
        HStack(spacing: 12) {
            Artwork(url: app.current?.artworkUrl ?? "", size: 44, radius: 6)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 5) {
                    if app.current?.explicit == true { ExplicitBadge() }
                    Text(app.current?.name ?? L("Lyrics"))
                        .font(.system(size: 16, weight: .bold)).foregroundStyle(DZ.textPri)
                        .lineLimit(1)
                }
                Text(app.current?.artistLine ?? "")
                    .font(.system(size: 12)).foregroundStyle(DZ.textSec).lineLimit(1)
            }
            Spacer()
        }
        .padding(16)
    }

    @ViewBuilder private var content: some View {
        if app.lyricsLoading {
            centered { ProgressView().controlSize(.large).tint(DZ.fill) }
        } else if isSynced {
            syncedBody
        } else if !plain.isEmpty {
            ScrollView {
                Text(plain)
                    .font(.system(size: 15)).foregroundStyle(DZ.textPri)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .textSelection(.enabled)
                    .padding(24)
            }
            .scrollContentBackground(.hidden)
        } else {
            centered {
                VStack(spacing: 8) {
                    Image(systemName: "quote.bubble")
                        .font(.system(size: 32)).foregroundStyle(DZ.textSec)
                    Text(L("No lyrics available"))
                        .font(.system(size: 14)).foregroundStyle(DZ.textSec)
                }
            }
        }
    }

    private var syncedBody: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 14) {
                    ForEach(Array(synced.enumerated()), id: \.offset) { i, line in
                        Text(line.text.isEmpty ? "♪" : line.text)
                            .font(.system(size: i == activeIndex ? 19 : 16,
                                          weight: i == activeIndex ? .bold : .regular))
                            .foregroundStyle(i == activeIndex ? DZ.textPri : DZ.textSec)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .contentShape(Rectangle())
                            .rowButton(isCurrent: i == activeIndex) { app.seek(toMs: line.timeMs) }
                            .id(i)
                    }
                }
                .padding(.horizontal, 24).padding(.vertical, 28)
            }
            .scrollContentBackground(.hidden)
            .animation(.easeOut(duration: 0.2), value: activeIndex)
            .onChange(of: activeIndex) { _, idx in
                guard let idx else { return }
                withAnimation(.easeOut(duration: 0.35)) {
                    proxy.scrollTo(idx, anchor: .center)
                }
            }
        }
    }

    @ViewBuilder private func centered<C: View>(@ViewBuilder _ c: () -> C) -> some View {
        VStack { Spacer(); c(); Spacer() }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

// MARK: - Artist

// ArtistView — an artist's page (DZArtistProfileJSON): top tracks (playable),
// albums (open the album), related artists (open them).
struct ArtistView: View {
    @EnvironmentObject var app: AppState
    @ObservedObject var page: ArtistPage

    var body: some View {
        Group {
            if let p = page.profile {
                profileBody(p)
            } else if page.loading {
                ProgressView().controlSize(.large).tint(DZ.fill)
            } else {
                Text(L("Couldn't load this artist."))
                    .font(.system(size: 14)).foregroundStyle(DZ.textSec)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func profileBody(_ p: ArtistProfile) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 26) {
                artistHeader(p.artist)

                if !p.top.isEmpty {
                    sectionHeader(L("Top Tracks"))
                    LazyVStack(spacing: 0) {
                        ForEach(Array(p.top.enumerated()), id: \.element.id) { i, t in
                            TrackRowView(index: i, track: t,
                                         isCurrent: app.current?.id == t.id) {
                                app.play(t, in: p.top)
                            }
                            Divider().overlay(DZ.hairline).padding(.leading, 24)
                        }
                    }
                }

                // The profile's albums show until the whole discography is here.
                if page.releases.isEmpty {
                    albumRail(L("Albums"), p.albums.map { ($0, $0.artistLine) })
                } else {
                    albumRail(L("Albums"), releases("album"))
                    albumRail(L("EPs"), releases("ep"))
                    albumRail(L("Singles"), releases("single"))
                    albumRail(L("Compilations"), releases("compile"))
                }

                if !p.related.isEmpty {
                    sectionHeader(L("Related Artists"))
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(alignment: .top, spacing: 18) {
                            ForEach(p.related) { ar in
                                ArtistAvatar(artist: ar) { app.openArtist(ar.id) }
                            }
                        }
                        .padding(.horizontal, 24)
                    }
                }
            }
            .padding(.bottom, 28)
        }
        .scrollContentBackground(.hidden)
    }

    private func artistHeader(_ a: ArtistInfo) -> some View {
        HStack(alignment: .center, spacing: 20) {
            Artwork(url: a.artworkUrl, size: 132, radius: 66)   // circular
                .shadow(radius: 14, y: 6)
            VStack(alignment: .leading, spacing: 8) {
                Text(L("Artist")).font(.system(size: 11, weight: .bold)).textCase(.uppercase)
                    .foregroundStyle(DZ.textSec)
                Text(a.name).font(.system(size: 34, weight: .bold))
                    .foregroundStyle(DZ.textPri).lineLimit(2)
                if a.nbFans > 0 {
                    Text(Lp("%d fans", a.nbFans))
                        .font(.title3).foregroundStyle(DZ.textPri.opacity(0.9))
                }
                // Start an "artist radio" mix seeded from this artist — loads +
                // plays it on a page of its own.
                Button { app.startArtistRadio(id: a.id, name: a.name) } label: {
                    Label(L("Start radio"), systemImage: "dot.radiowaves.left.and.right")
                }
                .buttonStyle(.glassProminent).tint(DZ.fill).controlSize(.large)
                .padding(.top, 4)
                HStack(spacing: 8) {
                    DeezerLinkButtons(kind: "artist", id: a.id)
                }
            }
            Spacer()
        }
        .padding(.horizontal, 24).padding(.top, 24)
    }

    // The newest first, as they come. The year tells them apart, not the artist.
    private func releases(_ type: String) -> [(album: Album, caption: String)] {
        page.releases.filter { $0.type == type }.map { ($0.album, String($0.releaseDate.prefix(4))) }
    }

    @ViewBuilder private func albumRail(_ title: String, _ items: [(album: Album, caption: String)]) -> some View {
        if !items.isEmpty {
            sectionHeader(title)
            ScrollView(.horizontal, showsIndicators: false) {
                LazyHStack(alignment: .top, spacing: 18) {
                    ForEach(items, id: \.album.id) { item in
                        AlbumCard(album: item.album, caption: item.caption) { app.openAlbum(item.album) }
                    }
                }
                .padding(.horizontal, 24)
            }
        }
    }

    private func sectionHeader(_ t: String) -> some View {
        Text(t).font(.system(size: 20, weight: .bold)).foregroundStyle(DZ.textPri)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 24)
    }
}

// AlbumCard — a tappable artwork tile used in the artist sheet's Albums rail.
private struct AlbumCard: View {
    let album: Album
    let caption: String
    let onOpen: () -> Void
    @State private var hover = false

    var body: some View {
        Button(action: onOpen) {
            VStack(alignment: .leading, spacing: 8) {
                ZStack(alignment: .bottomTrailing) {
                    Artwork(url: album.artworkUrl, size: 150, radius: 8)
                        .shadow(radius: 6, y: 4)
                    if hover {
                        Circle().fill(DZ.fill).frame(width: 36, height: 36)
                            .overlay(Image(systemName: "play.fill").foregroundStyle(.white))
                            .shadow(radius: 4).padding(8)
                            .transition(.scale.combined(with: .opacity))
                    }
                }
                Text(album.name).font(.system(size: 13, weight: .medium))
                    .foregroundStyle(DZ.textPri).lineLimit(1)
                Text(caption).font(.caption).foregroundStyle(DZ.textSec).lineLimit(1)
            }
            .frame(width: 150, alignment: .leading)
        }
        .buttonStyle(.plain)
        .scaleEffect(hover ? 1.03 : 1)
        .onHover { h in withAnimation(.easeOut(duration: 0.15)) { hover = h } }
        .contextMenu {
            LinkedPageItems(kind: "album", id: album.id, title: album.name, artwork: album.artworkUrl)
        }
    }
}

// ArtistAvatar — a circular, tappable related-artist tile.
private struct ArtistAvatar: View {
    @EnvironmentObject private var app: AppState
    let artist: ArtistInfo
    let onOpen: () -> Void
    @State private var hover = false

    var body: some View {
        Button(action: onOpen) {
            VStack(spacing: 8) {
                Artwork(url: artist.artworkUrl, size: 110, radius: 55)
                    .shadow(radius: 5, y: 3)
                Text(artist.name).font(.system(size: 12, weight: .medium))
                    .foregroundStyle(DZ.textPri).lineLimit(1)
                    .frame(width: 110)
            }
        }
        .buttonStyle(.plain)
        .scaleEffect(hover ? 1.04 : 1)
        .onHover { h in withAnimation(.easeOut(duration: 0.15)) { hover = h } }
        .contextMenu {
            deezerLinkMenuItems(kind: "artist", id: artist.id, app: app)
        }
    }
}
