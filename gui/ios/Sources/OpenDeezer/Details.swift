import SwiftUI

// What is known about an album or a song besides its place in a list, and the
// ways from a song to its album.

/// An album of a discography. `type` is "album", "ep", "single" or "compile";
/// `releaseDate` is "2001-03-07", or empty when unknown.
struct Release: Decodable {
    let album: Album
    let type: String
    let releaseDate: String

    init(from decoder: Decoder) throws {
        album = try Album(from: decoder)
        let c = try decoder.container(keyedBy: AnyCodingKey.self)
        type = c.first(["type"])
        releaseDate = c.first(["releaseDate"])
    }

    /// A type Deezer has not used so far is an album.
    var kind: String { ["ep", "single", "compile"].contains(type) ? type : "album" }
}
struct DiscographyResponse: Decodable { let releases: [Release] }

/// What an album's page says besides its tracks.
struct AlbumDetails: Decodable {
    let artists: [Artist]
    let type: String
    let releaseDate: String
    let label: String
    let genres: [String]

    /// "EP · 2001"
    var headline: String {
        [releaseTypeName(type), String(releaseDate.prefix(4))].filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

/// The people behind one part of a song.
struct SongCredit: Decodable {
    let role: String
    let names: [String]
}

/// A song's album, its place in it and its credits. The numbers are 0, and
/// there is no album (a song the listener uploaded), when unknown.
struct TrackDetails: Decodable {
    let artists: [Artist]
    let albumId: String
    let albumName: String
    let artworkUrl: String
    let trackNumber: Int
    let discNumber: Int
    let releaseDate: String
    let credits: [SongCredit]

    var album: Album? {
        albumId.isEmpty ? nil : Album(id: albumId, name: albumName, artists: artists, artworkUrl: artworkUrl)
    }
    /// A song on disc 2 has the number "2-3".
    var number: String? {
        trackNumber < 1 ? nil : discNumber > 1 ? "\(discNumber)-\(trackNumber)" : "\(trackNumber)"
    }
}

extension [Artist] {
    /// The ones that have a page.
    var withPage: [Artist] { filter { !$0.id.isEmpty && $0.id != "0" } }
}

private func releaseTypeName(_ type: String) -> String {
    switch type {
    case "ep": String(localized: "EP")
    case "single": String(localized: "Single")
    case "compile": String(localized: "Compilation")
    default: String(localized: "Album")
    }
}

/// "2001-03-07" as the listener writes dates.
private func longDate(_ day: String) -> String {
    guard let date = try? Date(day, strategy: .iso8601.year().month().day()) else { return day }
    return date.formatted(Date.FormatStyle(date: .long, time: .omitted, timeZone: .gmt))
}

// MARK: - Album

/// Under an album's songs: the date, the length, the genres and the label.
struct AlbumNotes: View {
    let tracks: [Track]
    let details: AlbumDetails?

    var body: some View {
        Text(notes.filter { !$0.isEmpty }.joined(separator: "\n"))
            .font(.footnote)
            .foregroundStyle(.secondary)
            .lineSpacing(3)
            .textSelection(.enabled)
            .padding(.vertical, 8)
    }

    private var notes: [String] {
        [details.map { longDate($0.releaseDate) } ?? "", length,
         details?.genres.formatted(.list(type: .and, width: .narrow)) ?? "", details?.label ?? ""]
    }

    /// "14 songs, 1 hour, 1 minute"
    private var length: String {
        let ms = tracks.reduce(0) { $0 + $1.durationMs }
        var parts = [String(localized: "\(tracks.count) songs")]
        if ms >= 60_000 {
            parts.append(Duration.milliseconds(ms).formatted(.units(allowed: [.hours, .minutes], width: .wide)))
        }
        return parts.formatted(.list(type: .and, width: .narrow))
    }
}

// MARK: - Song

/// The entries every song menu ends with. `details` opens a `SongDetailsSheet`.
struct SongPlaceItems: View {
    let track: Track
    var isInItsAlbum = false
    @Binding var details: Track?

    var body: some View {
        if let artist = track.artists.withPage.first {
            Button { Navigation.shared.open(.artist(id: artist.id, name: artist.name)) } label: {
                Label("Go to Artist", systemImage: "music.mic")
            }
        }
        if !isInItsAlbum {
            Button { Navigation.shared.open(.albumOf(track)) } label: {
                Label("Go to Album", systemImage: "square.stack")
            }
        }
        Button { details = track } label: {
            Label("Song Details", systemImage: "info.circle")
        }
    }
}

/// Where a song comes from and who made it.
struct SongDetailsSheet: View {
    let track: Track
    @Environment(\.dismiss) private var dismiss
    @State private var details: TrackDetails?
    @State private var errorText: String?

    var body: some View {
        NavigationStack {
            List {
                Section {
                    HStack(spacing: 12) {
                        RemoteArtwork(url: track.artworkUrl, cornerRadius: 6).frame(width: 56, height: 56)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(track.name).font(.headline)
                            Text(track.artistLine).font(.subheadline).foregroundStyle(.secondary)
                        }
                    }
                    .accessibilityElement(children: .combine)
                }
                if let details {
                    facts(details)
                } else if let errorText {
                    ContentUnavailableMessage(
                        systemImage: "wifi.slash", title: "Couldn't load the details.", message: errorText,
                        retry: { Task { await load() } }
                    )
                    .listRowBackground(Color.clear)
                } else {
                    ProgressView().frame(maxWidth: .infinity).listRowBackground(Color.clear)
                }
            }
            .navigationTitle("Song Details")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } }
            }
        }
        // Half of an iPad's sheet is too low to hold them.
        .presentationDetents(UIDevice.current.userInterfaceIdiom == .pad ? [.large] : [.medium, .large])
        .task { await load() }
    }

    @ViewBuilder private func facts(_ d: TrackDetails) -> some View {
        Section {
            if let album = d.album { link("Album", album.name, to: .album(album)) }
            ForEach(d.artists.withPage, id: \.id) { link("Artist", $0.name, to: .artist(id: $0.id, name: $0.name)) }
            if !d.releaseDate.isEmpty { LabeledContent("Release date", value: longDate(d.releaseDate)) }
            if let number = d.number { LabeledContent("Track number", value: number) }
        }
        if !d.credits.isEmpty {
            Section("Credits") {
                ForEach(d.credits, id: \.role) { credit in
                    LabeledContent(creditName(credit.role), value: credit.names.formatted(.list(type: .and, width: .narrow)))
                }
            }
        }
    }

    /// Closes the sheet: the page opens under it.
    private func link(_ title: LocalizedStringKey, _ value: String, to page: Navigation.Page) -> some View {
        LabeledContent(title) {
            Button(value) {
                dismiss()
                Navigation.shared.open(page)
            }
            .multilineTextAlignment(.trailing)
        }
    }

    private func creditName(_ role: String) -> String {
        switch role {
        case "composer": String(localized: "Composer")
        case "author": String(localized: "Lyricist")
        case "producer": String(localized: "Producer")
        case "vocals": String(localized: "Lead vocals")
        case "mixing": String(localized: "Mixing")
        case "mastering": String(localized: "Mastering")
        default: role.capitalized
        }
    }

    private func load() async {
        errorText = nil
        do {
            details = try await Engine.trackDetails(track.id)
        } catch {
            errorText = error.localizedDescription
        }
    }
}
