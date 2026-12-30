package fr.cyclooo.opendeezer.engine

import java.util.Locale
import kotlin.math.roundToInt
import org.json.JSONArray
import org.json.JSONObject

// ---- domain models (mirror the engine's JSON wire shapes) ----

data class Artist(val id: String, val name: String)

data class Track(
    val id: String,
    val name: String,
    val durationMs: Long,
    val artists: List<Artist>,
    val artistLine: String,
    val albumName: String,
    val artworkUrl: String,
    val explicit: Boolean,
    // Episodes ride the same queue but resolve through a different engine call.
    val isEpisode: Boolean = false,
)

data class Album(
    val id: String,
    val name: String,
    val artistLine: String,
    val artworkUrl: String,
)

data class Playlist(
    val id: String,
    val name: String,
    val owner: String,
    val trackCount: Int,
    val artworkUrl: String,
    val ownerId: String = "",
    val canEdit: Boolean = false,
)

data class LibrarySnapshot(
    val listener: String,
    val albums: List<Album>?,
    val artists: List<ArtistInfo>?,
    val playlists: List<Playlist>?,
) {
    val incomplete get() = albums == null || artists == null || playlists == null

    // Null means the service has not established membership or ownership.
    fun saved(kind: String, id: String, userId: String): Boolean? {
        if (id.isBlank() || !id.all(Char::isDigit) || id.startsWith('0')) return null
        return when (kind) {
            "album" -> albums?.any { it.id == id }
            "artist" -> artists?.any { it.id == id }
            "playlist" -> {
                if (userId.isBlank()) return null
                val row = playlists?.firstOrNull { it.id == id } ?: return playlists?.let { false }
                if (row.ownerId.isBlank() || row.ownerId == userId) null else true
            }
            else -> null
        }
    }

    fun editable(id: String): Boolean = playlists?.any { it.id == id && it.canEdit } == true
}

data class ArtistInfo(
    val id: String,
    val name: String,
    val artworkUrl: String,
    val nbFans: Int,
)

// Full artist profile page (mirrors the engine's ArtistPage: profile info plus
// top tracks, discography and related artists, fetched in one call).
data class ArtistPage(
    val artist: ArtistInfo,
    val top: List<Track>,
    val albums: List<Album>,
    val related: List<ArtistInfo>,
)

// An album of a discography. type is "album", "ep", "single" or "compile";
// releaseDate is "2001-03-07", or "" when unknown.
data class Release(val album: Album, val type: String, val releaseDate: String)

// What an album's page says besides its tracks.
data class AlbumDetails(
    val name: String,
    val artists: List<Artist>,
    val type: String,
    val releaseDate: String,
    val label: String,
    val genres: List<String>,
)

// The people behind one part of a song: role is "composer", "author",
// "producer", "vocals", "mixing" or "mastering".
data class SongCredit(val role: String, val names: List<String>)

// A song's album, its place in it and its credits. The numbers are 0, and the
// album is null (a song the listener uploaded), when unknown.
data class TrackDetails(
    val artists: List<Artist>,
    val album: Album?,
    val trackNumber: Int,
    val discNumber: Int,
    val releaseDate: String,
    val credits: List<SongCredit>,
)

data class Podcast(
    val id: String,
    val name: String,
    val description: String,
    val artworkUrl: String,
    val episodeCount: Int,
)

data class Episode(
    val id: String,
    val title: String,
    val description: String,
    val releaseDate: String,
    val durationMs: Long,
    val artworkUrl: String,
    val podcastName: String = "",
) {
    fun asTrack(): Track = Track(
        id = id,
        name = title,
        durationMs = durationMs,
        artists = emptyList(),
        artistLine = podcastName.ifBlank { releaseDate },
        albumName = "",
        artworkUrl = artworkUrl,
        explicit = false,
        isEpisode = true,
    )
}

data class Account(
    val userId: String,
    val name: String,
    val offer: String,
    val canHq: Boolean,
    val canHifi: Boolean,
    val premium: Boolean,
    val loggedIn: Boolean,
)

// Family profile from Profiles(): [{userId,name,picture,pictureUrl,isKid,isAdmin,current}].
data class Listener(
    val userId: String,
    val name: String,
    val isKid: Boolean,
    val current: Boolean,
)

data class CachedTrack(
    val id: String,
    val title: String,
    val artist: String,
    val durationMs: Long = 0L,
) {
    // Queue entry for playing straight from the cache. Songs cached before 4.0
    // have no title: fall back to the id, like the Settings cache list.
    fun asTrack(): Track = Track(
        id = id,
        name = title.ifBlank { id },
        durationMs = durationMs,
        artists = emptyList(),
        artistLine = artist,
        albumName = "",
        artworkUrl = "",
        explicit = false,
    )
}

data class CacheInfo(
    val enabled: Boolean,
    val bytes: Long,
    val tracks: List<CachedTrack>,
    // Saved budget, and the budget this process actually opened (0 when none).
    val configuredMB: Int = 0,
    val attachedMB: Int = 0,
) {
    companion object {
        val EMPTY = CacheInfo(false, 0L, emptyList())
    }
}

// Megabytes occupied by [bytes], for the settings status line. Ten or more
// rounds to a whole number; less keeps one decimal so a small cache is not "0".
fun cacheMegabytes(bytes: Long): String {
    if (bytes <= 0L) return "0"
    val mb = bytes.toDouble() / (1024.0 * 1024.0)
    return if (mb >= 10.0) mb.roundToInt().toString()
    else String.format(Locale.getDefault(), "%.1f", mb)
}

// SessionJSON: {"tracks":[...],"index":I,"positionMs":N}, or {} when there is nothing to resume.
data class SavedSession(
    val tracks: List<Track>,
    val index: Int,
    val positionMs: Long,
)

data class LyricLine(val timeMs: Long, val text: String)

data class Lyrics(val plain: String, val lines: List<LyricLine>) {
    val isSynced: Boolean get() = lines.isNotEmpty()
}

data class SearchResults(
    val tracks: List<Track>,
    val albums: List<Album>,
    val artists: List<ArtistInfo>,
    val playlists: List<Playlist>,
    val podcasts: List<Podcast> = emptyList(),
    /** The types with more results, and the index where those begin. */
    val next: Map<String, Int> = emptyMap(),
) {
    /** These results and those of the [following] page, which can repeat some. */
    operator fun plus(following: SearchResults) = SearchResults(
        tracks = (tracks + following.tracks).distinctBy { it.id },
        albums = (albums + following.albums).distinctBy { it.id },
        artists = (artists + following.artists).distinctBy { it.id },
        playlists = (playlists + following.playlists).distinctBy { it.id },
        podcasts = (podcasts + following.podcasts).distinctBy { it.id },
        next = following.next,
    )

    /** The results of one [type], as [next] names them. */
    fun only(type: String) = SearchResults(
        tracks = if (type == "track") tracks else emptyList(),
        albums = if (type == "album") albums else emptyList(),
        artists = if (type == "artist") artists else emptyList(),
        playlists = if (type == "playlist") playlists else emptyList(),
        podcasts = if (type == "podcast") podcasts else emptyList(),
        next = next.filterKeys { it == type },
    )

    /** Nothing but podcasts counts as empty: only the search page shows them. */
    val isEmpty: Boolean
        get() = tracks.isEmpty() && albums.isEmpty() && artists.isEmpty() && playlists.isEmpty()

    companion object {
        val EMPTY = SearchResults(emptyList(), emptyList(), emptyList(), emptyList())
    }
}

data class ConnectDevice(
    val name: String,
    val addr: String,
    val client: String,
    val version: String,
    // A saved player of the user's tailnet. The engine tells the other two for those only.
    val tailnet: Boolean = false,
    val reachable: Boolean = true,
    val paired: Boolean = false,
)
// The client-id -> localized device-type label lives in a @Composable helper
// (ui.components.deviceTypeLabel) so it can resolve string resources.

data class WebRemoteInfo(
    val connectCode: String,
    val enabled: Boolean,
    val code: String,
    val url: String,
    val port: Int,
)

// Mirrors the engine's ConnectHostInfo JSON: {enabled, addr, port, name}.
data class ConnectHostInfo(
    val enabled: Boolean,
    val addr: String,
    val port: Int,
    val name: String,
)

// Mirrors the engine's EQJSON wire shape:
// {enabled, mono, preampDb, gainsDb: [10], preset, bands: [10], presets: [...]}.
data class EqState(
    val enabled: Boolean,
    val mono: Boolean,
    val preampDb: Double,
    val gainsDb: List<Double>,
    val preset: String,
    val bands: List<Double>,
    val presets: List<String>,
)

// Mirrors the engine's update.Info JSON: {current, latest, hasUpdate, url, notes}.
data class UpdateInfo(
    val current: String,
    val latest: String,
    val hasUpdate: Boolean,
    val url: String,
    val notes: String,
)

data class HomeData(
    val topTracks: List<Track>,
    val topAlbums: List<Album>,
    val playlists: List<Playlist>,
) {
    companion object {
        val EMPTY = HomeData(emptyList(), emptyList(), emptyList())
    }
}

/** Something to open or play on Home: the field of its kind is set. */
data class HomeCard(
    val track: Track? = null,
    /** The song stands for the mix that starts with it. */
    val mix: Boolean = false,
    val album: Album? = null,
    val artist: ArtistInfo? = null,
    val playlist: Playlist? = null,
    val podcast: Podcast? = null,
)

/** A row of Home that Deezer puts together for the listener. */
data class HomeSection(val title: String, val cards: List<HomeCard>)

/** A genre or a themed radio. */
data class Theme(val id: String, val name: String, val artworkUrl: String)

/** What there is to browse without typing a search. */
data class ExploreData(val genres: List<Theme>, val stations: List<Theme>, val albums: List<Album>)

// One machine-local listening-history entry (mirrors history.Entry's JSON tags).
data class HistoryEntry(
    val trackId: String,
    val title: String,
    val artist: String,
    val album: String,
    // "" / "track" = song, "episode" = podcast episode. Routes replay to the
    // right engine path (episodes resolve through playEpisode, not play).
    val kind: String,
    val startedAt: Long,        // unix seconds
    val durationPlayedSec: Long,
)

internal fun HistoryEntry.asTrack(): Track = Track(
    id = trackId,
    name = title,
    durationMs = 0L,
    artists = emptyList(),
    artistLine = artist,
    albumName = album,
    artworkUrl = "",
    explicit = false,
    isEpisode = kind == "episode",
)

// A snapshot of the engine-side queue (QueueJSON): the app adopts it when a
// remote controller edits this device's queue so now-playing + auto-advance
// stay correct. version bumps on every content change; index is the cursor.
data class QueueSnapshot(
    val version: Long,
    val index: Int,
    val tracks: List<Track>,
)

// Aggregated listening stats over a window (mirrors HistoryStatsJSON).
data class TrackStat(
    val trackId: String,
    val title: String,
    val artist: String,
    val plays: Int,
    val totalSec: Long,
)

data class ArtistStat(
    val artist: String,
    val plays: Int,
    val totalSec: Long,
)

data class HistoryStats(
    val topTracks: List<TrackStat>,
    val topArtists: List<ArtistStat>,
    val totalSeconds: Long,
) {
    companion object {
        val EMPTY = HistoryStats(emptyList(), emptyList(), 0L)
    }
}

// ---- parsing (org.json; tolerant of {"error":...} payloads) ----

object Json {

    private fun obj(s: String?): JSONObject? =
        try {
            if (s.isNullOrBlank()) null else JSONObject(s)
        } catch (_: Throwable) {
            null
        }

    /** True when the payload is missing/unparseable or an {"error":...} envelope. */
    fun hasError(s: String?): Boolean {
        val o = obj(s) ?: return true
        return o.has("error")
    }

    private fun JSONObject.artists(key: String): List<Artist> {
        val arr = optJSONArray(key) ?: return emptyList()
        return (0 until arr.length()).mapNotNull { i ->
            arr.optJSONObject(i)?.let { Artist(it.optString("id"), it.optString("name")) }
        }
    }

    private fun JSONObject.toTrack(episode: Boolean = false): Track {
        val arts = artists("artists")
        val line = optString("artistLine").ifBlank { arts.joinToString(", ") { it.name } }
        return Track(
            id = optString("id"),
            name = optString("name"),
            durationMs = optLong("durationMs"),
            artists = arts,
            artistLine = line,
            albumName = optString("albumName"),
            artworkUrl = optString("artworkUrl"),
            explicit = optBoolean("explicit"),
            isEpisode = episode || optString("kind") == "episode",
        )
    }

    private fun JSONObject.toAlbum(): Album {
        val arts = artists("artists")
        return Album(
            id = optString("id"),
            name = optString("name"),
            artistLine = arts.joinToString(", ") { it.name },
            artworkUrl = optString("artworkUrl"),
        )
    }

    private fun JSONObject.toPlaylist() = Playlist(
        id = optString("id"),
        name = optString("name"),
        owner = optString("owner"),
        ownerId = optString("ownerId").takeIf { it.isNotBlank() && it.all(Char::isDigit) && it != "0" }.orEmpty(),
        canEdit = opt("canEdit") == true,
        trackCount = optInt("trackCount"),
        artworkUrl = optString("artworkUrl"),
    )

    private fun JSONObject.toArtistInfo() = ArtistInfo(
        id = optString("id"),
        name = optString("name"),
        artworkUrl = optString("artworkUrl"),
        nbFans = optInt("nbFans"),
    )

    private fun JSONObject.toPodcast() = Podcast(
        id = optString("id"),
        name = optString("name"),
        description = optString("description"),
        artworkUrl = optString("artworkUrl"),
        episodeCount = optInt("episodeCount"),
    )

    private fun tracksOf(arr: JSONArray?): List<Track> {
        if (arr == null) return emptyList()
        return (0 until arr.length()).mapNotNull { arr.optJSONObject(it)?.toTrack() }
    }

    private fun albumsOf(arr: JSONArray?): List<Album> {
        if (arr == null) return emptyList()
        return (0 until arr.length()).mapNotNull { arr.optJSONObject(it)?.toAlbum() }
    }

    private fun artistsOf(arr: JSONArray?): List<ArtistInfo> {
        if (arr == null) return emptyList()
        return (0 until arr.length()).mapNotNull { arr.optJSONObject(it)?.toArtistInfo() }
    }

    private fun playlistsOf(arr: JSONArray?): List<Playlist> {
        if (arr == null) return emptyList()
        return (0 until arr.length()).mapNotNull { arr.optJSONObject(it)?.toPlaylist() }
    }

    fun tracks(s: String?): List<Track> = tracksOf(obj(s)?.optJSONArray("tracks"))

    fun savedSession(s: String?): SavedSession? {
        val o = obj(s) ?: return null
        val tracks = tracksOf(o.optJSONArray("tracks"))
        val index = o.optInt("index", -1)
        if (tracks.isEmpty() || index !in tracks.indices) return null
        return SavedSession(tracks, index, o.optLong("positionMs"))
    }

    fun profiles(s: String?): List<Listener> {
        val arr = try {
            if (s.isNullOrBlank() || s.trimStart().startsWith("{")) null else JSONArray(s)
        } catch (_: Throwable) {
            null
        } ?: return emptyList()
        return (0 until arr.length()).mapNotNull { i ->
            arr.optJSONObject(i)?.let {
                Listener(
                    userId = it.optString("userId"),
                    name = it.optString("name"),
                    isKid = it.optBoolean("isKid"),
                    current = it.optBoolean("current"),
                )
            }
        }.filter { it.userId.isNotBlank() }
    }

    fun cacheInfo(s: String?): CacheInfo {
        val o = obj(s) ?: return CacheInfo.EMPTY
        val arr = o.optJSONArray("tracks")
        val tracks = if (arr == null) emptyList() else (0 until arr.length()).mapNotNull { i ->
            arr.optJSONObject(i)?.let {
                CachedTrack(
                    id = it.optString("id"),
                    title = it.optString("title"),
                    artist = it.optString("artist"),
                    durationMs = it.optLong("durationMs"),
                )
            }
        }.filter { it.id.isNotBlank() }
        return CacheInfo(
            enabled = o.optBoolean("enabled"),
            bytes = o.optLong("bytes"),
            tracks = tracks,
            configuredMB = o.optInt("configuredMB"),
            attachedMB = o.optInt("attachedMB"),
        )
    }

    fun library(s: String?, expected: String): LibrarySnapshot? {
        val o = obj(s) ?: return null
        if (expected.isBlank() || o.has("error") || o.optString("listener") != expected) return null
        return LibrarySnapshot(
            listener = expected,
            albums = o.optJSONArray("albums")?.let(::albumsOf),
            artists = o.optJSONArray("artists")?.let(::artistsOf),
            playlists = o.optJSONArray("playlists")?.let(::playlistsOf),
        )
    }

    fun playlists(s: String?): List<Playlist> = playlistsOf(obj(s)?.optJSONArray("playlists"))

    fun search(s: String?): SearchResults {
        val o = obj(s) ?: return SearchResults.EMPTY
        val next = o.optJSONObject("next")
        // Added to nothing: a result that comes twice would stop a list with keys.
        return SearchResults.EMPTY + SearchResults(
            tracks = tracksOf(o.optJSONArray("tracks")),
            albums = albumsOf(o.optJSONArray("albums")),
            artists = artistsOf(o.optJSONArray("artists")),
            playlists = playlistsOf(o.optJSONArray("playlists")),
            podcasts = podcasts(s),
            next = next?.keys()?.asSequence()?.associateWith { next.optInt(it) }.orEmpty(),
        )
    }

    fun recentSearches(s: String?): List<String> {
        val arr = obj(s)?.optJSONArray("searches") ?: return emptyList()
        return (0 until arr.length()).map { arr.optString(it) }.filter { it.isNotBlank() }
    }

    fun podcasts(s: String?): List<Podcast> {
        val arr = obj(s)?.optJSONArray("podcasts") ?: return emptyList()
        return (0 until arr.length()).mapNotNull { arr.optJSONObject(it)?.toPodcast() }
    }

    fun episodes(s: String?): List<Episode> {
        val arr = obj(s)?.optJSONArray("episodes") ?: return emptyList()
        return episodeRows(arr)
    }

    internal fun episodeRows(arr: JSONArray): List<Episode> {
        return (0 until arr.length()).mapNotNull { i ->
            arr.optJSONObject(i)?.let {
                Episode(
                    id = it.optString("id"),
                    title = it.optString("title"),
                    podcastName = it.optString("podcastName"),
                    description = it.optString("description"),
                    releaseDate = it.optString("releaseDate"),
                    durationMs = it.optLong("durationMs"),
                    artworkUrl = it.optString("artworkUrl"),
                )
            }
        }
    }

    // ---- artist profile ----
    // Unlike the browse endpoints above (purpose-built DTOs with lowerCamelCase
    // json tags), ArtistProfile marshals the engine's raw Go structs, so Go's
    // default encoding emits the exported field names verbatim: Artist/Top/
    // Albums/Related, and ID/Name/DurationMS/ArtworkURL/... inside them.

    private fun JSONObject.rawArtists(key: String): List<Artist> {
        val arr = optJSONArray(key) ?: return emptyList()
        return (0 until arr.length()).mapNotNull { i ->
            arr.optJSONObject(i)?.let { Artist(it.optString("ID"), it.optString("Name")) }
        }
    }

    private fun JSONObject.toRawTrack(): Track {
        val arts = rawArtists("Artists")
        return Track(
            id = optString("ID"),
            name = optString("Name"),
            durationMs = optLong("DurationMS"),
            artists = arts,
            artistLine = arts.joinToString(", ") { it.name },
            albumName = optString("AlbumName"),
            artworkUrl = optString("ArtworkURL"),
            explicit = optBoolean("Explicit"),
        )
    }

    private fun JSONObject.toRawAlbum() = Album(
        id = optString("ID"),
        name = optString("Name"),
        artistLine = rawArtists("Artists").joinToString(", ") { it.name },
        artworkUrl = optString("ArtworkURL"),
    )

    private fun JSONObject.toRawArtistInfo() = ArtistInfo(
        id = optString("ID"),
        name = optString("Name"),
        artworkUrl = optString("ArtworkURL"),
        nbFans = optInt("NbFans"),
    )

    fun artistPage(s: String?): ArtistPage? {
        val o = obj(s) ?: return null
        if (o.has("error")) return null
        val info = o.optJSONObject("Artist") ?: return null
        val top = o.optJSONArray("Top")
        val albums = o.optJSONArray("Albums")
        val related = o.optJSONArray("Related")
        return ArtistPage(
            artist = info.toRawArtistInfo(),
            top = if (top == null) emptyList() else (0 until top.length()).mapNotNull { top.optJSONObject(it)?.toRawTrack() },
            albums = if (albums == null) emptyList() else (0 until albums.length()).mapNotNull { albums.optJSONObject(it)?.toRawAlbum() },
            related = if (related == null) emptyList() else (0 until related.length()).mapNotNull { related.optJSONObject(it)?.toRawArtistInfo() },
        )
    }

    private fun JSONObject.strings(key: String): List<String> {
        val arr = optJSONArray(key) ?: return emptyList()
        return (0 until arr.length()).map { arr.optString(it) }.filter { it.isNotBlank() }
    }

    fun releases(s: String?): List<Release> {
        val arr = obj(s)?.optJSONArray("releases") ?: return emptyList()
        return (0 until arr.length()).mapNotNull { arr.optJSONObject(it) }
            .map { Release(it.toAlbum(), it.optString("type"), it.optString("releaseDate")) }
    }

    fun albumDetails(s: String?): AlbumDetails? {
        val o = obj(s) ?: return null
        if (o.has("error")) return null
        return AlbumDetails(
            name = o.optString("name"),
            artists = o.artists("artists"),
            type = o.optString("type"),
            releaseDate = o.optString("releaseDate"),
            label = o.optString("label"),
            genres = o.strings("genres"),
        )
    }

    fun track(id: String, details: String?): Track =
        (obj(details)?.takeUnless { it.has("error") } ?: JSONObject()).toTrack().copy(id = id)

    fun trackDetails(s: String?): TrackDetails? {
        val o = obj(s) ?: return null
        if (o.has("error")) return null
        val track = o.toTrack()
        val credits = o.optJSONArray("credits")
        return TrackDetails(
            artists = track.artists,
            album = o.optString("albumId").takeIf { it.isNotBlank() }
                ?.let { Album(it, track.albumName, track.artistLine, track.artworkUrl) },
            trackNumber = o.optInt("trackNumber"),
            discNumber = o.optInt("discNumber"),
            releaseDate = o.optString("releaseDate"),
            credits = if (credits == null) emptyList() else (0 until credits.length())
                .mapNotNull { credits.optJSONObject(it) }
                .map { SongCredit(it.optString("role"), it.strings("names")) }
                .filter { it.names.isNotEmpty() },
        )
    }

    fun account(s: String?): Account? {
        val o = obj(s) ?: return null
        if (o.has("error")) return null
        return Account(
            userId = o.optString("userId"),
            name = o.optString("name"),
            offer = o.optString("offer"),
            canHq = o.optBoolean("canHq"),
            canHifi = o.optBoolean("canHifi"),
            premium = o.optBoolean("premium"),
            loggedIn = o.optBoolean("loggedIn"),
        )
    }

    fun nowPlaying(s: String?): Track? {
        val o = obj(s) ?: return null
        if (o.optString("id").isBlank()) return null
        return o.toTrack()
    }

    // Lyrics marshal the raw Go struct: {"Plain": "...", "Synced": [{"TimeMS":..,"Text":..}]}.
    fun lyrics(s: String?): Lyrics {
        val o = obj(s) ?: return Lyrics("", emptyList())
        val plain = o.optString("Plain")
        val synced = o.optJSONArray("Synced")
        val lines = if (synced == null) emptyList() else (0 until synced.length()).mapNotNull { i ->
            synced.optJSONObject(i)?.let { LyricLine(it.optLong("TimeMS"), it.optString("Text")) }
        }
        return Lyrics(plain, lines)
    }

    fun devices(s: String?): List<ConnectDevice> {
        val arr = try {
            if (s.isNullOrBlank()) null else JSONArray(s)
        } catch (_: Throwable) {
            null
        } ?: return emptyList()
        return (0 until arr.length()).mapNotNull { i ->
            arr.optJSONObject(i)?.let {
                ConnectDevice(
                    name = it.optString("name"),
                    addr = it.optString("addr"),
                    client = it.optString("client"),
                    version = it.optString("version"),
                    tailnet = it.optString("provider") == "tailnet",
                    reachable = it.optBoolean("reachable", true),
                    paired = it.optBoolean("paired"),
                )
            }
        }
    }

    fun playlistId(s: String?): String? {
        val o = obj(s) ?: return null
        val id = o.optString("id")
        return id.ifBlank { null }
    }

    fun webRemoteInfo(s: String?): WebRemoteInfo? {
        val o = obj(s) ?: return null
        return WebRemoteInfo(
            connectCode = o.optString("connectCode"),
            enabled = o.optBoolean("enabled"),
            code = o.optString("code"),
            url = o.optString("url"),
            port = o.optInt("port"),
        )
    }

    fun connectHostInfo(s: String?): ConnectHostInfo? {
        val o = obj(s) ?: return null
        return ConnectHostInfo(
            enabled = o.optBoolean("enabled"),
            addr = o.optString("addr"),
            port = o.optInt("port"),
            name = o.optString("name"),
        )
    }

    fun home(s: String?): HomeData {
        val o = obj(s) ?: return HomeData.EMPTY
        return HomeData(
            topTracks = tracksOf(o.optJSONArray("topTracks")),
            topAlbums = albumsOf(o.optJSONArray("topAlbums")),
            playlists = playlistsOf(o.optJSONArray("playlists")),
        )
    }

    fun homeSections(s: String?): List<HomeSection>? {
        val arr = obj(s)?.optJSONArray("sections") ?: return null
        return (0 until arr.length()).mapNotNull { arr.optJSONObject(it) }.map { section ->
            val cards = section.optJSONArray("cards") ?: JSONArray()
            HomeSection(
                title = section.optString("title"),
                cards = (0 until cards.length()).mapNotNull { cards.optJSONObject(it) }.map { card ->
                    HomeCard(
                        track = card.optJSONObject("track")?.toTrack(),
                        mix = card.optBoolean("mix"),
                        album = card.optJSONObject("album")?.toAlbum(),
                        artist = card.optJSONObject("artist")?.toArtistInfo(),
                        playlist = card.optJSONObject("playlist")?.toPlaylist(),
                        podcast = card.optJSONObject("podcast")?.toPodcast(),
                    )
                },
            )
        }
    }

    fun explore(s: String?): ExploreData? {
        val o = obj(s) ?: return null
        if (o.has("error")) return null
        return ExploreData(
            genres = themesOf(o.optJSONArray("genres")),
            stations = themesOf(o.optJSONArray("stations")),
            albums = albumsOf(o.optJSONArray("albums")),
        )
    }

    private fun themesOf(arr: JSONArray?): List<Theme> {
        if (arr == null) return emptyList()
        return (0 until arr.length()).mapNotNull { arr.optJSONObject(it) }
            .map { Theme(it.optString("id"), it.optString("name"), it.optString("artworkUrl")) }
    }

    // HistoryRecentJSON returns a bare JSON array (not an envelope), newest first.
    fun historyRecent(s: String?): List<HistoryEntry> {
        val arr = try {
            if (s.isNullOrBlank()) null else JSONArray(s)
        } catch (_: Throwable) {
            null
        } ?: return emptyList()
        return (0 until arr.length()).mapNotNull { i ->
            arr.optJSONObject(i)?.let {
                HistoryEntry(
                    trackId = it.optString("trackId"),
                    title = it.optString("title"),
                    artist = it.optString("artist"),
                    album = it.optString("album"),
                    kind = it.optString("kind"),
                    startedAt = it.optLong("startedAt"),
                    durationPlayedSec = it.optLong("durationPlayedSec"),
                )
            }
        }
    }

    // QueueJSON returns {"version":N,"index":I,"tracks":[..]} in the shared list
    // wire shape. Null when missing, unparseable, or not a snapshot. An object
    // without "tracks" is not an empty queue. {"tracks":[]} is.
    fun queueSnapshot(s: String?): QueueSnapshot? {
        val o = obj(s) ?: return null
        val arr = o.optJSONArray("tracks") ?: return null
        return QueueSnapshot(
            version = o.optLong("version"),
            index = o.optInt("index", -1),
            tracks = tracksOf(arr),
        )
    }

    fun historyStats(s: String?): HistoryStats {
        val o = obj(s) ?: return HistoryStats.EMPTY
        val tt = o.optJSONArray("topTracks")
        val ta = o.optJSONArray("topArtists")
        return HistoryStats(
            topTracks = if (tt == null) emptyList() else (0 until tt.length()).mapNotNull { i ->
                tt.optJSONObject(i)?.let {
                    TrackStat(
                        trackId = it.optString("trackId"),
                        title = it.optString("title"),
                        artist = it.optString("artist"),
                        plays = it.optInt("plays"),
                        totalSec = it.optLong("totalSec"),
                    )
                }
            },
            topArtists = if (ta == null) emptyList() else (0 until ta.length()).mapNotNull { i ->
                ta.optJSONObject(i)?.let {
                    ArtistStat(
                        artist = it.optString("artist"),
                        plays = it.optInt("plays"),
                        totalSec = it.optLong("totalSec"),
                    )
                }
            },
            totalSeconds = o.optLong("totalSeconds"),
        )
    }

    private fun doublesOf(arr: JSONArray?): List<Double> {
        if (arr == null) return emptyList()
        return (0 until arr.length()).map { arr.optDouble(it, 0.0) }
    }

    fun eqState(s: String?): EqState? {
        val o = obj(s) ?: return null
        if (o.has("error")) return null
        val presets = o.optJSONArray("presets")
        return EqState(
            enabled = o.optBoolean("enabled"),
            mono = o.optBoolean("mono"),
            preampDb = o.optDouble("preampDb", 0.0),
            gainsDb = doublesOf(o.optJSONArray("gainsDb")),
            preset = o.optString("preset"),
            bands = doublesOf(o.optJSONArray("bands")),
            presets = if (presets == null) emptyList() else (0 until presets.length()).map { presets.optString(it) },
        )
    }

    fun updateInfo(s: String?): UpdateInfo? {
        val o = obj(s) ?: return null
        if (o.has("error")) return null
        return UpdateInfo(
            current = o.optString("current"),
            latest = o.optString("latest"),
            hasUpdate = o.optBoolean("hasUpdate"),
            url = o.optString("url"),
            notes = o.optString("notes"),
        )
    }
}
