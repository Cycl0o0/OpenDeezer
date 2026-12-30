import SwiftUI

// What is known about an album or a song besides its place in a list, and the
// ways from a song to its album.

// An album of a discography (DZDiscographyJSON). `releaseDate` is "2001-03-07",
// or empty when unknown.
struct Release: Codable, Identifiable {
    let id: String
    let name: String
    let artists: [Artist]
    let artworkUrl: String
    let type: String
    let releaseDate: String

    var album: Album { Album(id: id, name: name, artists: artists, artworkUrl: artworkUrl) }
}
struct DiscographyResponse: Codable { let releases: [Release] }

// Around an album's tracks (DZAlbumDetailsJSON).
struct AlbumDetails: Codable {
    let artists: [Artist]
    let type: String
    let releaseDate: String
    let label: String
    let genres: [String]
    let trackCount: Int
    let durationMs: Int64

    // "EP · Daft Punk · 2001"
    var headline: String {
        [releaseTypeName(type), artists.first?.name ?? "", String(releaseDate.prefix(4))]
            .filter { !$0.isEmpty }.joined(separator: " · ")
    }

    // "14 songs, 1 hour, 1 minute"
    var length: String {
        var parts = trackCount > 0 ? [Lp("%d songs", trackCount)] : []
        if durationMs >= 60_000 {
            parts.append(Duration.milliseconds(durationMs)
                .formatted(.units(allowed: [.hours, .minutes], width: .wide)))
        }
        return parts.formatted(.list(type: .and, width: .narrow))
    }
}

// The people behind one part of a song.
struct SongCredit: Codable {
    let role: String
    let names: [String]
}

// A song's album, its place in it and its credits (DZTrackDetailsJSON). The
// numbers are 0, and `albumId` is empty, when unknown.
struct TrackDetails: Codable {
    let artists: [Artist]
    let albumName: String
    let artworkUrl: String
    let albumId: String
    let trackNumber: Int
    let discNumber: Int
    let releaseDate: String
    let credits: [SongCredit]

    var album: Album? {
        albumId.isEmpty ? nil : Album(id: albumId, name: albumName, artists: artists, artworkUrl: artworkUrl)
    }
}

func releaseTypeName(_ type: String) -> String {
    switch type {
    case "ep": return L("EP")
    case "single": return L("Single")
    case "compile": return L("Compilation")
    default: return L("Album")
    }
}

// "2001-03-07" as the listener writes dates.
func longDate(_ day: String) -> String {
    guard let date = try? Date(day, strategy: .iso8601.year().month().day()) else { return day }
    return date.formatted(Date.FormatStyle(date: .long, time: .omitted, timeZone: .gmt))
}

extension AppState {
    // The tracks do not wait for these: a page without them is complete.
    func loadDetails(of page: ListPage) {
        Task.detached { [id = page.id] in
            let d = Core.albumDetails(id)
            await MainActor.run { page.details = d }
        }
    }
    func loadReleases(of page: ArtistPage) {
        Task.detached { [id = page.id] in
            let rs = Core.discography(id)
            await MainActor.run { page.releases = rs }
        }
    }

    // A song in a list does not say which album it is from: the page opens with what
    // the song knows, then asks.
    func openAlbum(of track: Track) {
        if let shown = path.last as? ListPage, shown.kind == .album,
           shown.tracks.contains(where: { $0.id == track.id }) { return } // already there
        let page = ListPage(title: track.albumName.isEmpty ? L("Album") : track.albumName,
                            subtitle: L("Album"), artwork: track.artworkUrl, kind: .album)
        path.append(page)
        Task.detached {
            let id = Core.trackDetails(track.id)?.albumId ?? ""
            await MainActor.run {
                guard self.path.contains(page) else { return }
                page.id = id
                if id.isEmpty { page.loading = false; return } // the page says so
                self.fill(page) { Core.albumTracks(id) }
                self.loadDetails(of: page)
            }
        }
    }
}

extension ListPage {
    func isAlbum(_ id: String) -> Bool { kind == .album && self.id == id }
}

// MARK: - Album

// Under an album's songs: the date, the length, the genre and the label.
struct AlbumNotes: View {
    let details: AlbumDetails

    var body: some View {
        Text([details.releaseDate.isEmpty ? "" : longDate(details.releaseDate), details.length,
              details.genres.formatted(.list(type: .and, width: .narrow)), details.label]
            .filter { !$0.isEmpty }.joined(separator: "\n"))
        .lineSpacing(3)
        .font(.system(size: 12)).foregroundStyle(DZ.textSec)
        .textSelection(.enabled)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 24).padding(.top, 16)
    }
}

// MARK: - Song

// The entries every song menu ends with.
struct SongPlaceItems: View {
    @EnvironmentObject var app: AppState
    let track: Track
    var isInItsAlbum = false

    var body: some View {
        // A song the listener uploaded has an artist without a page.
        if let artist = track.artists.first?.id, !artist.isEmpty, artist != "0" {
            Button { app.openArtist(artist) } label: {
                Label(L("Go to Artist"), systemImage: "music.mic")
            }
        }
        if !isInItsAlbum {
            Button { app.openAlbum(of: track) } label: {
                Label(L("Go to Album"), systemImage: "square.stack")
            }
        }
        Button { app.songSheet = track } label: {
            Label(L("Song Details"), systemImage: "info.circle")
        }
    }
}

// SongDetailsSheet — where a song comes from and who made it.
struct SongDetailsSheet: View {
    @EnvironmentObject var app: AppState
    @Environment(\.dismiss) private var dismiss
    let track: Track
    @State private var details: TrackDetails?
    @State private var loading = true

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 12) {
                Artwork(url: track.artworkUrl, size: 40, radius: 5)
                VStack(alignment: .leading, spacing: 2) {
                    Text(track.name)
                        .font(.system(size: 16, weight: .bold)).foregroundStyle(DZ.textPri).lineLimit(2)
                    Text(track.artistLine)
                        .font(.system(size: 12)).foregroundStyle(DZ.textSec).lineLimit(1)
                }
                Spacer()
                Button(L("Done")) { dismiss() }
                    .buttonStyle(.glass)
                    .keyboardShortcut(.cancelAction)
            }
            .padding(16)
            Divider().overlay(DZ.hairline)
            if let details {
                facts(details)
            } else {
                Group {
                    if loading {
                        ProgressView().controlSize(.large).tint(DZ.fill)
                    } else {
                        Text(L("Couldn't load the details."))
                            .font(.system(size: 14)).foregroundStyle(DZ.textSec)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .frame(width: 420, height: 440)
        .background(DZ.windowBG)
        .task {
            details = await Task.detached { [id = track.id] in Core.trackDetails(id) }.value
            loading = false
        }
    }

    private func facts(_ d: TrackDetails) -> some View {
        Form {
            SwiftUI.Section {
                if let album = d.album {
                    LabeledContent(L("Album")) {
                        link(album.name) { app.openAlbum(album) }
                    }
                }
                ForEach(d.artists.filter { !$0.id.isEmpty && $0.id != "0" }, id: \.id) { a in
                    LabeledContent(L("Artist")) {
                        link(a.name) { app.openArtist(a.id) }
                    }
                }
                if !d.releaseDate.isEmpty {
                    LabeledContent(L("Release date"), value: longDate(d.releaseDate))
                }
                if d.trackNumber > 0 {
                    LabeledContent(L("Track number"),
                                   value: d.discNumber > 1 ? "\(d.discNumber)-\(d.trackNumber)" : "\(d.trackNumber)")
                }
            }
            if !d.credits.isEmpty {
                SwiftUI.Section(L("Credits")) {
                    ForEach(d.credits, id: \.role) { c in
                        LabeledContent(creditName(c.role), value: c.names.joined(separator: ", "))
                    }
                }
            }
        }
        .formStyle(.grouped)
        .scrollContentBackground(.hidden)
        .textSelection(.enabled)
    }

    // Closes the sheet: the page opens under it.
    private func link(_ title: String, open: @escaping () -> Void) -> some View {
        Button(title) { dismiss(); open() }
            .buttonStyle(.plain).foregroundStyle(DZ.accent)
            .multilineTextAlignment(.trailing)
    }

    private func creditName(_ role: String) -> String {
        switch role {
        case "composer": return L("Composer")
        case "author": return L("Lyricist")
        case "producer": return L("Producer")
        case "vocals": return L("Lead vocals")
        case "mixing": return L("Mixing")
        case "mastering": return L("Mastering")
        default: return role.capitalized
        }
    }
}
