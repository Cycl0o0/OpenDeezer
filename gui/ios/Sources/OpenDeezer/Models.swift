import Foundation

// Wire models for the Odmobile (gomobile) engine.
//
// Most browse endpoints (Home/Search/Charts/Playlists/Favorites/Flow/ArtistTop)
// marshal purpose-built DTOs with explicit `json:"..."` tags — lowerCamelCase
// keys (id, name, durationMs, artistLine, artworkUrl, ...).
//
// A few endpoints (ArtistProfile, Lyrics, SearchPodcasts, PodcastEpisodes)
// marshal the engine's internal Go structs directly with NO json tags, so Go's
// default encoding emits the exported field names verbatim (ID, Name,
// DurationMS, ArtworkURL, ...). Track/Album/ArtistInfo below use a
// dual-casing decoder so the same model works for every endpoint regardless
// of which casing the engine used.

// MARK: - Dynamic key decoding helpers

struct AnyCodingKey: CodingKey {
    let stringValue: String
    var intValue: Int? { nil }
    init?(stringValue: String) { self.stringValue = stringValue }
    init?(intValue: Int) { nil }
}

extension KeyedDecodingContainer where Key == AnyCodingKey {
    private func k(_ s: String) -> AnyCodingKey { AnyCodingKey(stringValue: s)! }

    func first(_ keys: [String], default def: String = "") -> String {
        for key in keys { if let v = try? decode(String.self, forKey: k(key)) { return v } }
        return def
    }
    func firstOpt(_ keys: [String]) -> String? {
        for key in keys { if let v = try? decode(String.self, forKey: k(key)) { return v } }
        return nil
    }
    func first(_ keys: [String], default def: Int64 = 0) -> Int64 {
        for key in keys {
            if let v = try? decode(Int64.self, forKey: k(key)) { return v }
            if let v = try? decode(Double.self, forKey: k(key)) { return Int64(v) }
        }
        return def
    }
    func first(_ keys: [String], default def: Int = 0) -> Int {
        for key in keys { if let v = try? decode(Int.self, forKey: k(key)) { return v } }
        return def
    }
    func first(_ keys: [String], default def: Bool = false) -> Bool {
        for key in keys { if let v = try? decode(Bool.self, forKey: k(key)) { return v } }
        return def
    }
    func first<T: Decodable>(_ keys: [String], as type: [T].Type) -> [T] {
        for key in keys { if let v = try? decode([T].self, forKey: k(key)) { return v } }
        return []
    }
}

// MARK: - Core models

struct Artist: Decodable, Hashable {
    let id: String
    let name: String

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: AnyCodingKey.self)
        id = c.first(["id", "ID"])
        name = c.first(["name", "Name"])
    }
}

struct Track: Decodable, Hashable, Identifiable {
    let id: String
    let name: String
    let durationMs: Int64
    let artists: [Artist]
    let artistLine: String
    let artistId: String?
    let albumName: String
    let artworkUrl: String
    let explicit: Bool
    let kind: String

    var isEpisode: Bool { kind == "episode" }

    /// Manual constructor (e.g. adapting a podcast `Episode` to a `Track` for
    /// the player queue) — the engine only ever adapts episodes client-side.
    init(id: String, name: String, durationMs: Int64, artists: [Artist] = [],
         artistLine: String? = nil, artistId: String? = nil, albumName: String = "",
         artworkUrl: String = "", explicit: Bool = false, kind: String = "") {
        self.id = id
        self.name = name
        self.durationMs = durationMs
        self.artists = artists
        self.artistLine = artistLine ?? artists.map(\.name).joined(separator: ", ")
        self.artistId = artistId ?? artists.first?.id
        self.albumName = albumName
        self.artworkUrl = artworkUrl
        self.explicit = explicit
        self.kind = kind
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: AnyCodingKey.self)
        id = c.first(["id", "ID"])
        name = c.first(["name", "Name", "title", "Title"])
        durationMs = c.first(["durationMs", "DurationMS"])
        let artists: [Artist] = c.first(["artists", "Artists"], as: [Artist].self)
        self.artists = artists
        artistLine = c.firstOpt(["artistLine"]) ?? artists.map(\.name).joined(separator: ", ")
        artistId = c.firstOpt(["artistId"]) ?? artists.first?.id
        albumName = c.first(["albumName", "AlbumName"])
        artworkUrl = c.first(["artworkUrl", "ArtworkURL"])
        explicit = c.first(["explicit", "Explicit"])
        kind = c.firstOpt(["kind", "Kind"]) ?? ""
    }

    var durationText: String { Self.timeText(durationMs) }

    static func timeText(_ ms: Int64) -> String {
        let s = max(0, ms) / 1000
        return String(format: "%d:%02d", s / 60, s % 60)
    }
}

struct Album: Decodable, Hashable, Identifiable {
    let id: String
    let name: String
    let artists: [Artist]
    let artworkUrl: String
    var artistLine: String { artists.map(\.name).joined(separator: ", ") }

    /// A link only names the id. The title stays whatever name was passed in.
    init(id: String, name: String, artists: [Artist] = [], artworkUrl: String = "") {
        self.id = id
        self.name = name
        self.artists = artists
        self.artworkUrl = artworkUrl
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: AnyCodingKey.self)
        id = c.first(["id", "ID"])
        name = c.first(["name", "Name"])
        artists = c.first(["artists", "Artists"], as: [Artist].self)
        artworkUrl = c.first(["artworkUrl", "ArtworkURL"])
    }
}

struct ArtistInfo: Decodable, Hashable, Identifiable {
    let id: String
    let name: String
    let artworkUrl: String
    let nbFans: Int

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: AnyCodingKey.self)
        id = c.first(["id", "ID"])
        name = c.first(["name", "Name"])
        artworkUrl = c.first(["artworkUrl", "ArtworkURL"])
        nbFans = c.first(["nbFans", "NbFans"])
    }
}

struct Playlist: Decodable, Hashable, Identifiable {
    let id: String
    let name: String
    let owner: String
    let ownerId: String?
    let canEdit: Bool?
    let trackCount: Int
    let artworkUrl: String
}

// MARK: - Response wrappers

struct TracksResponse: Decodable { let tracks: [Track] }
struct LibrarySnapshot: Decodable {
    let listener: String
    // A missing shelf failed to load. An empty array is a confirmed empty shelf.
    let albums: [Album]?
    let artists: [ArtistInfo]?
    let playlists: [Playlist]?
}
struct ErrorResponse: Decodable { let error: String }

struct SearchResponse: Decodable {
    var tracks: [Track]
    var albums: [Album]
    var playlists: [Playlist]
    var artists: [ArtistInfo]?
    var podcasts: [Podcast]?
    /// The types with more results, and the index where those begin.
    var next: [String: Int]?

    /// Adds a page of further results of one type. Pages repeat some results.
    mutating func add(_ page: SearchResponse, of type: String) {
        func joined<T: Identifiable>(_ old: [T], _ new: [T]) -> [T] {
            var seen = Set<T.ID>()
            return (old + new).filter { seen.insert($0.id).inserted }
        }
        tracks = joined(tracks, page.tracks)
        albums = joined(albums, page.albums)
        playlists = joined(playlists, page.playlists)
        artists = joined(artists ?? [], page.artists ?? [])
        podcasts = joined(podcasts ?? [], page.podcasts ?? [])
        next?[type] = page.next?[type]
    }
}

struct ResolvedLink: Decodable {
    let kind: String
    let id: String
}

struct HomeResponse: Decodable {
    let topTracks: [Track]
    let topAlbums: [Album]
    let playlists: [Playlist]
}

/// Something to open or play on Home: the field of its kind is set.
struct HomeCard: Decodable {
    let track: Track?
    /// The song stands for the mix that starts with it.
    let mix: Bool?
    let album: Album?
    let artist: ArtistInfo?
    let playlist: Playlist?
    let podcast: Podcast?
}

/// A row of Home that Deezer puts together for the listener.
struct HomeSection: Decodable {
    let title: String
    let cards: [HomeCard]
}
struct HomeSectionsResponse: Decodable { let sections: [HomeSection] }

struct ChartsResponse: Decodable {
    let tracks: [Track]
    let albums: [Album]
    let artists: [ArtistInfo]
    let playlists: [Playlist]
}

// ArtistProfile (raw ArtistPage — capitalized keys, no json tags in the engine).
struct ArtistProfilePage: Decodable {
    let artist: ArtistInfo
    let top: [Track]
    let albums: [Album]
    let related: [ArtistInfo]

    enum CodingKeys: String, CodingKey {
        case artist = "Artist", top = "Top", albums = "Albums", related = "Related"
    }
}

// Lyrics (raw Lyrics struct — capitalized keys).
struct LyricLine: Decodable, Hashable {
    let timeMs: Int64
    let text: String
    enum CodingKeys: String, CodingKey { case timeMs = "TimeMS", text = "Text" }
}

struct Lyrics: Decodable {
    let plain: String
    let synced: [LyricLine]
    var isSynced: Bool { !synced.isEmpty }
    enum CodingKeys: String, CodingKey { case plain = "Plain", synced = "Synced" }
}

// Podcasts (documented lowercase wire contract, same keys as odmobile/corelib).
struct Podcast: Decodable, Hashable, Identifiable {
    let id: String
    let name: String
    let description: String
    let artworkUrl: String
    let episodeCount: Int
}
struct PodcastsResponse: Decodable { let podcasts: [Podcast] }

struct Episode: Decodable, Hashable, Identifiable {
    let id: String
    let title: String
    let description: String
    let artworkUrl: String
    let durationMs: Int64
    let releaseDate: String
    let podcastName: String
    var durationText: String { Track.timeText(durationMs) }
}
// Identity ties an action in an open menu to the exact snapshot it came from.
final class PodcastShelf: Decodable, Sendable {
    struct Show: Codable {
        let id: String
        let name: String
        let artworkUrl: String?

        var podcast: Podcast {
            Podcast(id: id, name: name, description: "", artworkUrl: artworkUrl ?? "", episodeCount: 0)
        }
    }

    struct Progress: Decodable {
        let positionMs: Int64?
        let played: Bool?

        func resume(_ duration: Int64) -> Int64 {
            guard played != true, let ms = positionMs, ms > 0, duration <= 0 || ms < duration else { return 0 }
            return ms
        }
    }

    struct Request: Encodable {
        let action: String
        var show: Show?
        var id: String?
    }

    let listener: String
    let shows: [Show]
    let episodes: [String: Progress]
    let latest: [Episode]?
    let missing: Int

    func follows(_ id: String) -> Bool { shows.contains { $0.id == id } }
}

struct EpisodesResponse: Decodable { let episodes: [Episode] }

// Account (DZAccountJSON — tagged lowerCamelCase).
struct Account: Decodable {
    let userId: String
    let name: String
    let offer: String
    let canHq: Bool
    let canHifi: Bool
    let premium: Bool
    let loggedIn: Bool
}

// Connect device (bare JSON array from OdmobileDiscoverDevices).
struct Device: Decodable, Hashable, Identifiable {
    let name: String
    let addr: String
    let client: String
    let version: String
    /// The engine sends these for a saved player of the user's tailnet only.
    var provider: String?
    var reachable: Bool?
    var paired: Bool?
    var id: String { addr }

    var isTailnet: Bool { provider == "tailnet" }
    var typeLabel: String {
        if isTailnet {
            if reachable != true { return String(localized: "Not reachable") }
            return paired == true ? String(localized: "Paired") : String(localized: "Asks for a pairing code")
        }
        switch client {
        case "tui": return String(localized: "Terminal")
        case "darwin", "macos": return String(localized: "Mac")
        case "windows": return String(localized: "Windows")
        case "linux", "gnome", "kde": return String(localized: "Linux")
        case "android": return String(localized: "Android")
        case "ios": return String(localized: "iPhone/iPad")
        default: return client.isEmpty ? String(localized: "Device") : client.capitalized
        }
    }
    var symbol: String {
        switch client {
        case "tui": return "terminal"
        case "darwin", "macos": return "laptopcomputer"
        case "windows": return "pc"
        case "linux", "gnome", "kde": return "desktopcomputer"
        case "android": return "candybarphone"
        case "ios": return "iphone"
        default: return "hifispeaker.fill"
        }
    }
}

// Phone remote / web remote pairing info.
struct WebRemoteInfo: Decodable {
    let enabled: Bool
    let connectCode: String?
    let code: String
    let url: String
    let port: Int
}

// OpenDeezer Connect host info (OdmobileConnectHostInfo) — this device advertised
// as a controllable Connect target on the LAN. addr/name empty when disabled.
struct ConnectHostInfo: Decodable {
    let enabled: Bool
    let addr: String
    let port: Int
    let name: String
}

// Update-check result (OdmobileCheckUpdate) — tagged lowerCamelCase.
// A network failure comes back with hasUpdate == false.
struct UpdateInfo: Decodable {
    let current: String
    let latest: String
    let hasUpdate: Bool
    let url: String
    let notes: String
}

// Equalizer + mono-downmix state (OdmobileEQJSON — tagged lowerCamelCase,
// same wire shape on every client). `gainsDb` has exactly 10 values matching
// the band centers in `bands`; `preset` is one of `presets` or "custom".
struct EQState: Decodable {
    let enabled: Bool
    let mono: Bool
    let preampDb: Double
    let gainsDb: [Double]
    let preset: String
    let bands: [Double]
    let presets: [String]
}

// PlayerState mirrors audio.State in the Go core.
enum PlayerState: Int {
    case stopped = 0, loading, playing, paused, errored
}

// MARK: - Listening history (machine-local)

// One listened-to track from the local history log (OdmobileHistoryRecentJSON —
// tagged lowerCamelCase, same shape the control API's /history/recent serves).
struct HistoryEntry: Decodable, Hashable, Identifiable {
    let trackId: String
    let title: String
    let artist: String
    let album: String?
    let startedAt: Int64        // unix seconds
    let durationPlayedSec: Int64 // seconds actually listened
    // "" / "track" = song, "episode" = podcast. Absent on legacy rows (the field
    // is omitempty engine-side), so it's optional and decodes to nil there.
    let kind: String?

    // Distinct rows even when the same track appears multiple times.
    var id: String { "\(trackId)-\(startedAt)" }

    /// A podcast episode rather than a song — replay routes through the episode
    /// player instead of the music-track resolver (B14).
    var isEpisode: Bool { kind == "episode" }

    /// Adapt a history row to a Track so it can flow through the normal player
    /// queue (duration is unknown here — the engine resolves the real one).
    var asTrack: Track {
        Track(id: trackId, name: title, durationMs: 0, artistLine: artist, albumName: album ?? "")
    }

    /// Adapt an episode history row to an Episode so it replays via the podcast
    /// player. Total duration isn't stored in history (the engine reports 0 for
    /// podcasts and resolves what it can), so it's left 0.
    var asEpisode: Episode {
        Episode(id: trackId, title: title, description: "", artworkUrl: "",
                durationMs: 0, releaseDate: "", podcastName: artist)
    }
}

// Aggregated listening stats (OdmobileHistoryStatsJSON — tagged lowerCamelCase).
struct HistoryTrackStat: Decodable, Hashable, Identifiable {
    let trackId: String
    let title: String
    let artist: String
    let plays: Int
    let totalSec: Int64
    var id: String { trackId }

    var asTrack: Track {
        Track(id: trackId, name: title, durationMs: 0, artistLine: artist)
    }
}

struct HistoryArtistStat: Decodable, Hashable, Identifiable {
    let artist: String
    let plays: Int
    let totalSec: Int64
    var id: String { artist }
}

struct HistoryStats: Decodable {
    let topTracks: [HistoryTrackStat]
    let topArtists: [HistoryArtistStat]
    let totalSeconds: Int64
}
