import Foundation

// Wire models — match the JSON emitted by corelib (jTrack/jAlbum/jPlaylist).

struct Artist: Codable, Hashable {
    let id: String
    let name: String
}

struct Track: Codable, Hashable, Identifiable {
    let id: String
    let name: String
    let durationMs: Int64
    let artists: [Artist]
    let artistLine: String
    let albumName: String
    let artworkUrl: String
    let explicit: Bool   // explicit lyrics/content — shows an "E" badge

    var durationText: String { Self.timeText(durationMs) }

    static func timeText(_ ms: Int64) -> String {
        let s = max(0, ms) / 1000
        return String(format: "%d:%02d", s / 60, s % 60)
    }
}

struct Album: Codable, Hashable, Identifiable {
    let id: String
    let name: String
    let artists: [Artist]
    let artworkUrl: String
    var artistLine: String { artists.first?.name ?? "" }
}

struct Playlist: Codable, Hashable, Identifiable {
    let id: String
    let name: String
    let owner: String
    let trackCount: Int
    let artworkUrl: String
    var ownerId: String?
    var canEdit: Bool?
}

struct LibrarySnapshot: Decodable {
    let listener: String
    let albums: [Album]?
    let artists: [ArtistInfo]?
    let playlists: [Playlist]?
}

// Family profile (DZProfilesJSON). pictureUrl may be empty.
struct FamilyProfile: Codable, Hashable, Identifiable {
    let userId: String
    let name: String
    let pictureUrl: String
    let isKid: Bool
    let isAdmin: Bool
    let current: Bool
    var id: String { userId }
}

// Saved session (DZSessionJSON). {} means there is nothing to resume.
struct SavedSession: Codable {
    let tracks: [Track]
    let index: Int
    let positionMs: Int64

    var current: Track? {
        guard index >= 0, index < tracks.count else { return nil }
        return tracks[index]
    }
}

// Media cache inspection (DZCacheJSON).
struct CachedTrackInfo: Codable, Hashable, Identifiable {
    let id: String
    let format: String
    let bytes: Int64
    let title: String
    let artist: String
    let durationMs: Int64?   // 0 when unknown

    // The cached song as a queue entry, for playing it without a login. Only
    // what was recorded with the audio is known; the name falls back to the id
    // like the Settings cache list does.
    var asTrack: Track {
        Track(id: id, name: title.isEmpty ? id : title, durationMs: durationMs ?? 0,
              artists: [], artistLine: artist, albumName: "", artworkUrl: "",
              explicit: false)
    }
}

struct CacheSnapshot: Codable {
    let enabled: Bool
    let bytes: Int64
    let tracks: [CachedTrackInfo]
}

struct TracksResponse: Codable { let tracks: [Track] }
struct PlaylistsResponse: Codable { let playlists: [Playlist] }
struct SearchResponse: Codable {
    let tracks: [Track]
    let albums: [Album]
    let playlists: [Playlist]
    // Artist entities (jArtistInfo). Optional/tolerant: the current engine's
    // DZSearchJSON omits them, so the UI hides the Artists section when empty.
    let artists: [ArtistInfo]?
    let podcasts: [Podcast]?
    let next: [String: Int]? // the types with more results, and where those begin
}
struct RecentSearchesResponse: Codable { let searches: [String] }
struct ErrorResponse: Codable { let error: String }

// One resolved Deezer link ({"kind","id"}).
struct ResolvedLink: Codable {
    let kind: String
    let id: String
}

// Result of DZCreatePlaylist ({"id":"..."}).
struct CreatedPlaylist: Codable { let id: String }

// Podcast show (DZSearchPodcastsJSON).
struct Podcast: Codable, Hashable, Identifiable {
    let id: String
    let name: String
    let description: String
    let artworkUrl: String
    let episodeCount: Int
}
struct PodcastsResponse: Codable { let podcasts: [Podcast] }

// Podcast episode (DZPodcastEpisodesJSON). Played via the plain-stream path.
struct Episode: Codable, Hashable, Identifiable {
    let id: String
    let title: String
    let description: String
    let artworkUrl: String
    let durationMs: Int64
    let releaseDate: String
    var podcastName: String? = nil

    var durationText: String { Track.timeText(durationMs) }
}
// Every decoded shelf identifies one read, even after switching back to
// the same listener. A retained button must still refer to that read.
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

struct EpisodesResponse: Codable { let episodes: [Episode] }

// Audio output device (DZAudioDevicesJSON). id "" == system default.
struct AudioDevice: Codable, Hashable, Identifiable {
    let id: String
    let name: String
    let isDefault: Bool
}
struct AudioDevicesResponse: Codable { let devices: [AudioDevice] }

// OpenDeezer Connect device (DZDiscoverDevices). `addr` is the control host:port
// used to connect; `id` aliases it so the picker list is Identifiable. The
// engine emits a bare JSON array, so there's no wrapper response type.
struct Device: Codable, Hashable, Identifiable {
    let name: String     // account display name advertised by the device
    let addr: String     // control API host:port
    let client: String   // client/platform id (tui, darwin/macos, windows, …)
    let version: String  // OpenDeezer version
    // Players of the tailnet only.
    var provider: String?
    var reachable: Bool?
    var paired: Bool?

    var id: String { addr }

    // The second line of its row in the picker.
    var detail: String {
        guard provider == "tailnet" else { return "\(typeLabel) · OpenDeezer \(version)" }
        if reachable == false { return L("Not reachable") }
        return paired == true ? L("Paired") : L("Asks for a pairing code")
    }

    // Human device type from the engine's client id.
    var typeLabel: String {
        switch client {
        case "tui": return "Terminal"
        case "darwin", "macos": return "macOS"
        case "windows": return "Windows"
        case "linux", "gnome", "kde": return "Linux"
        default: return client.isEmpty ? L("Device") : client.capitalized
        }
    }

    // SF Symbol matching the device type.
    var symbol: String {
        switch client {
        case "tui": return "terminal"
        case "darwin", "macos": return "laptopcomputer"
        case "windows": return "pc"
        case "linux", "gnome", "kde": return "desktopcomputer"
        default: return "music.note.tv"
        }
    }
}

// Account tier + entitlements (DZAccountJSON).
struct Account: Codable {
    let userId: String
    let name: String
    let offer: String
    let canHq: Bool
    let canHifi: Bool
    let premium: Bool   // a paid plan that can stream on-demand; false = Deezer Free
    let loggedIn: Bool
}

// Artist summary (jArtistInfo) used by charts / artist profile.
struct ArtistInfo: Codable, Hashable, Identifiable {
    let id: String
    let name: String
    let artworkUrl: String
    let nbFans: Int
}

// Home aggregator (DZHomeJSON).
// Best-effort: any section may be empty if the engine has no data for it.
struct HomeResponse: Codable {
    let topTracks: [Track]
    let topAlbums: [Album]
    let playlists: [Playlist]
}

// Global charts (DZChartsJSON).
struct ChartsResponse: Codable {
    let tracks: [Track]
    let albums: [Album]
    let artists: [ArtistInfo]
    let playlists: [Playlist]
}

// Artist profile page (DZArtistProfileJSON).
struct ArtistProfile: Codable {
    let artist: ArtistInfo
    let top: [Track]
    let albums: [Album]
    let related: [ArtistInfo]
}

// One timed lyric line (DZLyricsJSON.synced[]).
struct LyricLine: Codable, Hashable {
    let timeMs: Int64
    let text: String
}

// Track lyrics (DZLyricsJSON).
struct Lyrics: Codable {
    let plain: String
    let synced: [LyricLine]
    let isSynced: Bool
}

// PlayerState mirrors audio.State in the Go core.
enum PlayerState: Int {
    case stopped = 0, loading, playing, paused, errored
}

// Listening-history entry (DZHistoryRecentJSON) — one played track, newest
// first. `album` is omitted server-side for entries without one. `id` combines
// the track id and the play timestamp so ForEach stays stable even when the
// same track appears more than once in the history.
struct HistoryEntry: Codable, Hashable, Identifiable {
    let trackId: String
    let title: String
    let artist: String
    let album: String?
    let startedAt: Int64          // unix seconds
    let durationPlayedSec: Int64  // seconds actually listened
    // "episode" for a podcast episode, otherwise a music track. Optional +
    // tolerant so a history file written before the engine emitted `kind` still
    // decodes (a missing value simply routes as a music track — the old path).
    let kind: String?

    var id: String { "\(trackId)#\(startedAt)" }

    // A podcast episode replays through the plain-stream episode path, not the
    // encrypted music-track resolver.
    var isEpisode: Bool { kind == "episode" }
}

// One aggregated top-track row (DZHistoryStatsJSON.topTracks[]).
struct TrackStat: Codable, Hashable, Identifiable {
    let trackId: String
    let title: String
    let artist: String
    let plays: Int
    let totalSec: Int64

    var id: String { trackId.isEmpty ? "\(artist)\u{0}\(title)" : trackId }
}

// One aggregated top-artist row (DZHistoryStatsJSON.topArtists[]).
struct ArtistStat: Codable, Hashable, Identifiable {
    let artist: String
    let plays: Int
    let totalSec: Int64

    var id: String { artist }
}

// Local listening stats over a window (DZHistoryStatsJSON).
struct HistoryStats: Codable {
    let topTracks: [TrackStat]
    let topArtists: [ArtistStat]
    let totalSeconds: Int64
}

// Update-check result (DZCheckUpdateJSON) — GitHub's latest OpenDeezer release
// vs. the running version. hasUpdate is only true when latest is strictly
// newer; a network failure comes back with hasUpdate == false.
struct UpdateInfo: Codable {
    let current: String
    let latest: String
    let hasUpdate: Bool
    let url: String
    let notes: String
}
