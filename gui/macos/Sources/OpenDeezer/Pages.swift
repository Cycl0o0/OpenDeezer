import SwiftUI

// Pages opened on top of a sidebar section: an album, a playlist, a radio, an
// artist, a podcast. AppState.path stacks them, the toolbar's Back button goes
// down one. Each page holds its own content, so the one below is found as it was
// left, and a reply that arrives late can only change the page it was asked for.
@MainActor class Page: ObservableObject {
    let title: String
    @Published var loading = true
    @Published var failed = false
    var retry: () -> Void = {}
    init(title: String) { self.title = title }
}

extension Page: Hashable {
    nonisolated static func == (a: Page, b: Page) -> Bool { a === b }
    nonisolated func hash(into h: inout Hasher) { h.combine(ObjectIdentifier(self)) }
}

final class ListPage: Page {
    let subtitle: String   // empty: the number of songs
    let artwork: String    // empty: `symbol` on the accent color
    let symbol: String
    let kind: ListKind?    // what can be downloaded as a whole; nil for a radio
    @Published var id: String // empty for an album: not known yet, or not found
    @Published var owned: Bool // a playlist of this listener: songs can be removed and moved
    var count: Int?        // the songs a playlist says it has; Deezer can send fewer
    @Published var tracks: [Track] = [] {
        didSet {
            edition += 1
            if order != nil { order = nil }
        }
    }
    private(set) var edition = 0 // an answer asked for in an earlier one is out of date
    @Published var order: PlaylistOrder? // of `tracks`, while songs can be moved in it
    @Published var details: AlbumDetails? // of an album, after its tracks

    init(title: String, subtitle: String = "", artwork: String = "", symbol: String = "music.note",
         kind: ListKind? = nil, id: String = "", owned: Bool = false, count: Int? = nil) {
        self.subtitle = subtitle; self.artwork = artwork; self.symbol = symbol
        self.kind = kind; self.id = id; self.owned = owned; self.count = count
        super.init(title: title)
    }
}

final class ArtistPage: Page {
    let id: String
    @Published var profile: ArtistProfile?
    @Published var releases: [Release] = []
    init(id: String) { self.id = id; super.init(title: L("Artist")) }
}

final class PodcastPage: Page {
    let show: Podcast
    @Published var episodes: [Episode] = []
    init(show: Podcast) { self.show = show; super.init(title: show.name) }
}

struct PageView: View {
    let page: Page

    var body: some View {
        Group {
            if let p = page as? ListPage {
                ListPageView(page: p)
            } else if let p = page as? ArtistPage {
                ArtistView(page: p)
            } else if let p = page as? PodcastPage {
                PodcastEpisodesView(page: p)
            } else if let p = page as? GenrePage {
                GenreView(page: p)
            } else if let p = page as? ResultsPage {
                ResultsView(page: p)
            }
        }
        .navigationTitle(page.title)
        .background(DZ.windowBG)
    }
}

private struct ListPageView: View {
    @EnvironmentObject var app: AppState
    @ObservedObject var page: ListPage

    var body: some View {
        ScrollView {
            VStack(spacing: 0) {
                HeroHeader(title: page.title,
                           subtitle: page.details?.headline
                               ?? (page.subtitle.isEmpty ? Lp("%d songs", page.tracks.count) : page.subtitle),
                           artwork: page.artwork, symbol: page.symbol, tracks: page.tracks, page: page)
                if page.kind == .album, page.id.isEmpty, !page.loading {
                    Text(L("Couldn't open the album")).foregroundStyle(DZ.textSec).padding(.top, 40)
                } else if page.failed {
                    ListFailedNote(retry: page.retry)
                } else {
                    if page.order?.repeated == true {
                        Text(L("You can’t move songs in a playlist with repeated tracks."))
                            .font(.callout).foregroundStyle(DZ.textSec)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.horizontal, 24).padding(.bottom, 8)
                    }
                    TrackTable(tracks: page.tracks, isAlbum: page.kind == .album,
                               onMove: moves, onRemove: page.owned ? { app.remove($0, from: page) } : nil)
                }
                if let details = page.details, !page.tracks.isEmpty { AlbumNotes(details: details) }
                Spacer().frame(height: 24)
            }
        }
        .scrollContentBackground(.hidden)
        .overlay { if page.loading { ProgressView().controlSize(.large).tint(DZ.fill) } }
    }

    // A menu can still be open when the list has changed under it: the order it was
    // made for is then no longer the page's, and nothing moves.
    private var moves: ((Int) -> Void)? {
        guard let order = page.order, !order.repeated else { return nil }
        return { app.beginMove(order, in: page, from: $0) }
    }
}
