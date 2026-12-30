import SwiftUI

// Something to open or play on Home: the field of its kind is set.
struct HomeCard: Codable {
    let track: Track?
    let mix: Bool? // the card starts the mix of track, not the songs of its section
    let album: Album?
    let artist: ArtistInfo?
    let playlist: Playlist?
    let podcast: Podcast?
}

// A row of Home that Deezer puts together for the listener (DZHomeSectionsJSON).
struct HomeSection: Codable {
    let title: String
    let cards: [HomeCard]
}
struct HomeSectionsResponse: Codable { let sections: [HomeSection] }

extension AppState {
    // Asks Deezer, unless its last answer is less than half an hour old: whoever
    // comes back to Home finds the rows as they were.
    func loadHomeSections() {
        if let last = homeSectionsAskedAt, Date().timeIntervalSince(last) < 30 * 60 { return }
        let asked = Date()
        homeSectionsAskedAt = asked
        forListener({ Core.homeSections() }) { answer in
            guard self.homeSectionsAskedAt == asked else { return } // asked again since
            if let answer {
                self.homeSections = answer
            } else {
                self.homeSectionsAskedAt = nil // the next visit asks again
                if self.homeSections == nil { self.homeSections = [] }
            }
        }
    }
}

// HomeRow — one section, its cards in Deezer's order whatever their kinds are.
struct HomeRow: View {
    @EnvironmentObject var app: AppState
    let section: HomeSection

    var body: some View {
        let songs = section.cards.filter { $0.mix != true }.compactMap(\.track) // a song plays among those of its section
        RailHeader(title: section.title)
        ScrollView(.horizontal, showsIndicators: false) {
            LazyHStack(alignment: .top, spacing: 18) {
                ForEach(Array(section.cards.enumerated()), id: \.offset) { _, card in
                    if let t = card.track, card.mix == true {
                        HomeTrackCard(track: t, isCurrent: app.current?.id == t.id, size: 150) { app.startTrackRadio(t) }
                    } else if let t = card.track {
                        HomeTrackCard(track: t, isCurrent: app.current?.id == t.id, size: 150) { app.play(t, in: songs) }
                    } else if let a = card.album {
                        TileCard(url: a.artworkUrl, title: a.name, sub: a.artistLine,
                                 linkKind: "album", linkId: a.id) { app.openAlbum(a) }
                    } else if let a = card.artist {
                        ArtistTileCard(artist: a) { app.openArtist(a.id) }
                    } else if let p = card.playlist {
                        TileCard(url: p.artworkUrl, title: p.name, sub: p.owner,
                                 linkKind: "playlist", linkId: p.id) { app.openPlaylist(p) }
                    } else if let p = card.podcast {
                        TileCard(url: p.artworkUrl, title: p.name, sub: "",
                                 linkKind: "show", linkId: p.id) { app.openPodcast(p) }
                    }
                }
            }
            .padding(.horizontal, 24)
        }
    }
}
