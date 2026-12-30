import SwiftUI

// A genre or a themed radio.
struct Theme: Codable, Hashable, Identifiable {
    let id: String
    let name: String
    let artworkUrl: String
}

// What there is to explore (DZExploreJSON).
struct ExploreResponse: Codable {
    let genres: [Theme]
    let stations: [Theme]
    let albums: [Album]
}

final class GenrePage: Page {
    let genre: Theme
    @Published var charts: ChartsResponse?
    init(genre: Theme) { self.genre = genre; super.init(title: genre.name) }
}

extension AppState {
    func openGenre(_ genre: Theme) {
        let page = GenrePage(genre: genre)
        path.append(page)
        loadCharts(of: page)
    }

    func loadCharts(of page: GenrePage) {
        page.loading = true
        let id = page.genre.id
        Task.detached {
            let charts = Core.genreCharts(id)
            await MainActor.run {
                page.charts = charts
                page.loading = false
            }
        }
    }
}

// ExploreView — genres, radios and albums to browse without typing a search.
struct ExploreView: View {
    @EnvironmentObject var app: AppState
    @State private var found: ExploreResponse?
    @State private var loading = true

    var body: some View {
        ScrollView {
            VStack(spacing: 0) {
                if let found {
                    if !found.albums.isEmpty {
                        RailHeader(title: L("Picked by Deezer"))
                        Rail {
                            ForEach(found.albums) { a in
                                TileCard(url: a.artworkUrl, title: a.name, sub: a.artistLine,
                                         linkKind: "album", linkId: a.id) { app.openAlbum(a) }
                            }
                        }
                    }
                    ThemeGrid(title: L("Genres"), themes: found.genres) { app.openGenre($0) }
                    ThemeGrid(title: L("Radios"), themes: found.stations) { app.startStation($0) }
                }
                Spacer().frame(height: 24)
            }
            .frame(maxWidth: .infinity) // also while there is nothing in it
        }
        .scrollContentBackground(.hidden)
        .background(DZ.windowBG)
        .overlay {
            if loading {
                ProgressView().controlSize(.large).tint(DZ.fill)
            } else if found == nil {
                NothingToExplore { Task { await load() } }
            }
        }
        .task { if found == nil { await load() } } // Back from a page finds it as it was
    }

    private func load() async {
        loading = true
        found = await Task.detached { Core.explore() }.value
        loading = false
    }
}

private struct NothingToExplore: View {
    let onRetry: () -> Void

    var body: some View {
        VStack(spacing: 12) {
            Text(L("Nothing to explore right now.")).foregroundStyle(DZ.textSec)
            Button(L("Retry"), action: onRetry)
        }
    }
}

private struct ThemeGrid: View {
    let title: String
    let themes: [Theme]
    let open: (Theme) -> Void

    var body: some View {
        if !themes.isEmpty {
            RailHeader(title: title)
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 130, maximum: 170), spacing: 18, alignment: .topLeading)],
                      alignment: .leading, spacing: 18) {
                ForEach(themes) { t in ThemeTile(theme: t) { open(t) } }
            }
            .padding(.horizontal, 24)
        }
    }
}

private struct ThemeTile: View {
    let theme: Theme
    let onTap: () -> Void
    @State private var hover = false

    var body: some View {
        Button(action: onTap) {
            VStack(alignment: .leading, spacing: 8) {
                Artwork(url: theme.artworkUrl, size: 130, radius: 8).shadow(radius: 5, y: 3)
                Text(theme.name).font(.system(size: 13, weight: .medium))
                    .foregroundStyle(DZ.textPri).lineLimit(1)
            }
            .frame(width: 130, alignment: .leading)
        }
        .buttonStyle(.plain)
        .help(theme.name) // the name may be cut short
        .scaleEffect(hover ? 1.03 : 1)
        .onHover { h in withAnimation(.easeOut(duration: 0.15)) { hover = h } }
    }
}

// GenreView — the charts of a genre, like ChartsView.
struct GenreView: View {
    @EnvironmentObject var app: AppState
    @ObservedObject var page: GenrePage

    var body: some View {
        let tracks = page.charts?.tracks ?? []
        ScrollView {
            VStack(spacing: 0) {
                HeroHeader(title: page.title, subtitle: L("Charts"), artwork: page.genre.artworkUrl,
                           symbol: "square.grid.2x2.fill", tracks: tracks)
                if !tracks.isEmpty { TrackTable(tracks: tracks) }
                if let c = page.charts {
                    ChartRails(albums: c.albums, artists: c.artists, playlists: c.playlists)
                } else if !page.loading {
                    NothingToExplore { app.loadCharts(of: page) }.padding(.top, 40)
                }
                Spacer().frame(height: 24)
            }
        }
        .scrollContentBackground(.hidden)
        .overlay { if page.loading { ProgressView().controlSize(.large).tint(DZ.fill) } }
    }
}
