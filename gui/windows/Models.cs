// Wire models + JSON parsing for OpenDeezer (C# WinUI 3 port of main.cpp).
//
// The Go engine (libdeezercore.dll) returns UTF-8 JSON over its C ABI; these
// types mirror corelib's jTrack / jAlbum / jPlaylist / ... shapes 1:1 and the
// parsers pull the EXACT same keys the C++ front-end used (id, name, durationMs,
// artistLine, albumName, artworkUrl, explicit, artists[0].id, userId, offer,
// canHq, canHifi, loggedIn, premium, synced[].timeMs, ...). System.Text.Json
// (JsonDocument) replaces Windows.Data.Json; behavior is identical.

using System;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using System.Security.AccessControl;
using System.Security.Principal;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;

namespace OpenDeezer;

// ---- wire models (mirror corelib jTrack/jAlbum/jPlaylist) -------------------
// IsEpisode flags a podcast episode: it shares the queue but plays through the
// plain-stream path (DZPlayEpisode) and skips like / add-to-playlist / preload.
internal sealed class Track
{
    public string Id = "", Name = "", ArtistId = "", ArtistLine = "", AlbumName = "", ArtworkUrl = "";
    public long DurationMs;
    public bool IsEpisode;
    public bool IsExplicit;
}

internal sealed class Album { public string Id = "", Name = "", ArtistLine = "", ArtworkUrl = "", Type = "album", Year = ""; }

internal sealed class LibraryShelves
{
    public List<Album>? Albums;
    public List<ArtistInfo>? Artists;
    public List<Playlist>? Playlists;

    public bool? Saved(string kind, string id, string user, string owner)
    {
        if (string.IsNullOrEmpty(id) || id == "0") return null;
        if (kind == "album") return Albums?.Exists(a => a.Id == id);
        if (kind == "artist") return Artists?.Exists(a => a.Id == id);
        if (kind != "playlist" || Playlists == null) return null;
        var saved = Playlists.Find(p => p.Id == id);
        if (saved != null) owner = saved.OwnerId;
        if (!ulong.TryParse(owner, out var creator) || creator == 0 ||
            !ulong.TryParse(user, out var listener) || listener == 0 || creator == listener) return null;
        return saved != null;
    }
}

internal sealed class Playlist
{
    public string Id = "", Name = "", Owner = "", OwnerId = "", ArtworkUrl = "";
    public int TrackCount;
    public bool CanEdit;

    public bool OwnedBy(string user) => OwnerId == user && ulong.TryParse(user, out var owner) && owner > 0;
}

// Premium=false is a Deezer Free account that CANNOT stream on-demand -> the app
// gates itself behind a block message (see ShowBlocked / FinishLogin).
internal sealed class Account { public string UserId = "", Name = "", Offer = ""; public bool CanHq, CanHifi, LoggedIn, Premium; }

// DZProfilesJSON: [{userId,name,pictureUrl,isKid,isAdmin,current}] (Deezer Family members)
internal sealed class Profile { public string UserId = "", Name = "", PictureUrl = ""; public bool IsKid, IsAdmin, Current; }

internal sealed class Podcast { public string Id = "", Name = "", Description = "", ArtworkUrl = ""; public int EpisodeCount; }

internal sealed class Episode { public string Id = "", Title = "", Description = "", ArtworkUrl = "", ReleaseDate = "", PodcastName = ""; public long DurationMs; }

// jArtistInfo: {id,name,artworkUrl,nbFans} (related artists + artist header)
internal sealed class ArtistInfo { public string Id = "", Name = "", ArtworkUrl = ""; public long NbFans; }

// DZLyricsJSON: {plain, synced:[{timeMs,text}], isSynced}
internal sealed class LyricLine { public long TimeMs; public string Text = ""; }
internal sealed class Lyrics { public string Plain = ""; public List<LyricLine> Synced = new(); public bool IsSynced; }

// DZArtistProfileJSON: {artist, top:[T], albums:[A], related:[Ar]}
internal sealed class ArtistProfile { public ArtistInfo Artist = new(); public List<Track> Top = new(); public List<Album> Albums = new(); public List<ArtistInfo> Related = new(); }

// DZAudioDevicesJSON -> {"devices":[{id,name,isDefault}]} (id "" = default).
internal sealed class AudioDevice { public string Id = "", Name = ""; public bool IsDefault; }

// DZDiscoverDevices -> [{name,addr,client,version}]. A player of the tailnet also has
// provider "tailnet", reachable and paired.
internal sealed class ConnectDevice { public string Name = "", Addr = "", Client = "", Version = ""; public bool Tailnet, Reachable, Paired; }

// DZTailnetStatusJSON -> {"config":{"provider","peers":[s]},"managed":[s]} and more. On:
// Connect lists the players of the tailnet. Managed: what an environment variable sets.
internal sealed class TailnetSettings { public bool On; public List<string> Peers = new(), Managed = new(); }

// DZHomeJSON -> {"topTracks":[T],"topAlbums":[A],"playlists":[P]}
internal sealed class HomeData { public List<Track> TopTracks = new(); public List<Playlist> Playlists = new(); }

// DZCheckUpdateJSON -> {"current","latest","hasUpdate","url","notes"}.
internal sealed class UpdateInfo { public string Current = "", Latest = "", Url = "", Notes = ""; public bool HasUpdate; }

// DZSessionJSON -> {"tracks":[T],"index":I,"positionMs":N} or {}.
internal sealed class SavedSession { public List<Track> Tracks = new(); public int Index; public long PositionMs; }

// DZQueueJSON -> {"version":N,"index":I,"tracks":[T]}.
internal sealed class QueueSnapshot
{
    public long Version;
    public int Index = -1;
    public List<Track> Tracks = new();
    public bool Valid;
}

// DZCacheJSON -> {"enabled":bool,"bytes":N,"tracks":[{id,format,bytes,title,artist,durationMs}]}.
internal sealed class CachedTrack { public string Id = "", Format = "", Title = "", Artist = ""; public long Bytes, DurationMs; }
internal sealed class CacheInfo { public bool Enabled; public long Bytes; public List<CachedTrack> Tracks = new(); }

// Listening-history stats (DZHistoryStatsJSON). TrackStat/ArtistStat aggregate a
// track/artist over the window; TotalSeconds is total time listened in it.
internal sealed class TrackStat { public string TrackId = "", Title = "", Artist = ""; public int Plays; public long TotalSec; }
internal sealed class ArtistStat { public string Artist = ""; public int Plays; public long TotalSec; }
internal sealed class HistoryStats { public List<TrackStat> TopTracks = new(); public List<ArtistStat> TopArtists = new(); public long TotalSeconds; }

// DZEQJSON -> {enabled,mono,preampDb,gainsDb:[10],preset,bands:[10],presets:[...]}.
// Live engine state (persisted engine-side in eq.json, NEVER in settings.json);
// Preset is "custom" whenever any band was edited by hand. Mono is independent
// of Enabled. Gains/preamp are dB in -12..+12.
internal sealed class EQState
{
    public bool Enabled, Mono;
    public double PreampDb;
    public double[] GainsDb = new double[10];
    public double[] Bands = { 31.5, 63, 125, 250, 500, 1000, 2000, 4000, 8000, 16000 };
    public string Preset = "flat";
    public List<string> Presets = new();
}

// Persisted settings. quality: 0 Normal,1 High,2 HiFi. audioDevice "" = default. crossfadeMs 0 = off.
internal sealed class Settings
{
    public int Quality = 1;
    public bool CloseToTray = true;
    public bool ReplayGain;
    public bool Gapless;
    public int CrossfadeMs;
    public string AudioDevice = "";
    public string Language = ""; // BCP-47 UI language tag; "" = follow the OS
}

// ---- small JsonElement accessors (defaulting, never throwing) ----------------
internal static class JsonExt
{
    public static string Str(this JsonElement e, string name, string def = "")
    {
        if (e.ValueKind == JsonValueKind.Object && e.TryGetProperty(name, out var v) && v.ValueKind == JsonValueKind.String)
            return v.GetString() ?? def;
        return def;
    }

    public static long Num(this JsonElement e, string name, long def = 0)
    {
        if (e.ValueKind == JsonValueKind.Object && e.TryGetProperty(name, out var v) && v.ValueKind == JsonValueKind.Number)
        {
            if (v.TryGetInt64(out var l)) return l;
            if (v.TryGetDouble(out var d)) return (long)d;
        }
        return def;
    }

    public static double Dbl(this JsonElement e, string name, double def = 0)
    {
        if (e.ValueKind == JsonValueKind.Object && e.TryGetProperty(name, out var v) && v.ValueKind == JsonValueKind.Number && v.TryGetDouble(out var d))
            return d;
        return def;
    }

    public static bool Bool(this JsonElement e, string name, bool def = false)
    {
        if (e.ValueKind == JsonValueKind.Object && e.TryGetProperty(name, out var v))
        {
            if (v.ValueKind == JsonValueKind.True) return true;
            if (v.ValueKind == JsonValueKind.False) return false;
        }
        return def;
    }

    // Returns the named array element, or an Undefined element (caller must check ValueKind).
    public static JsonElement Arr(this JsonElement e, string name)
    {
        if (e.ValueKind == JsonValueKind.Object && e.TryGetProperty(name, out var v) && v.ValueKind == JsonValueKind.Array)
            return v;
        return default;
    }
}

// ---- parsers + small display helpers ----------------------------------------
internal static class Wire
{
    public static string TimeText(long ms)
    {
        if (ms < 0) ms = 0;
        long s = ms / 1000;
        return $"{s / 60}:{s % 60:D2}";
    }

    public static string ByteText(long n)
    {
        if (n < 0) n = 0;
        if (n < 1024) return n.ToString(CultureInfo.CurrentCulture) + " B";
        double kb = n / 1024.0;
        if (kb < 1024) return kb.ToString("0.#", CultureInfo.CurrentCulture) + " KB";
        double mb = kb / 1024.0;
        if (mb < 1024) return mb.ToString("0.#", CultureInfo.CurrentCulture) + " MB";
        return (mb / 1024.0).ToString("0.#", CultureInfo.CurrentCulture) + " GB";
    }

    // "1,234,567 fans" (thousands-grouped, localized + pluralized); empty when unknown.
    public static string FansText(long n)
    {
        if (n <= 0) return "";
        return Loc.Plural("Fans", n);
    }

    // EQ band-center label: 31.5 -> "31", 500 -> "500", 1000 -> "1k", 16000 -> "16k".
    public static string BandText(double hz) =>
        hz >= 1000 ? (hz / 1000).ToString("0.#", CultureInfo.InvariantCulture) + "k"
                   : ((long)hz).ToString(CultureInfo.InvariantCulture);

    // EQ preset id -> display label: "bass-boost" -> "Bass Boost", "flat" -> "Flat".
    public static string PresetLabel(string id)
    {
        var parts = (id ?? "").Split('-');
        for (int i = 0; i < parts.Length; i++)
            if (parts[i].Length > 0) parts[i] = char.ToUpperInvariant(parts[i][0]) + parts[i].Substring(1);
        return string.Join(" ", parts);
    }

    // Map a discovery client/platform id to a friendly device type for the picker.
    public static string ConnectTypeLabel(string client)
    {
        string c = (client ?? "").ToLowerInvariant();
        if (c == "tui") return Loc.S("ConnectType_Terminal");
        if (c == "darwin" || c == "macos") return "macOS";   // OS names kept verbatim
        if (c == "windows") return "Windows";
        if (c == "linux" || c == "gnome" || c == "kde") return "Linux";
        return string.IsNullOrEmpty(client) ? Loc.S("ConnectType_Device") : client;
    }

    // This PC's name, advertised over OpenDeezer Connect discovery.
    public static string ThisDeviceName()
    {
        try { var n = Environment.MachineName; if (!string.IsNullOrEmpty(n)) return n; } catch { }
        return "OpenDeezer for Windows";
    }

    // One jTrack object -> Track. Pulls artists[0].id so a row can open its artist.
    public static Track TrackFromObj(JsonElement o)
    {
        var t = new Track
        {
            Id = o.Str("id"),
            Name = o.Str("name"),
            DurationMs = o.Num("durationMs"),
            ArtistLine = o.Str("artistLine"),
            AlbumName = o.Str("albumName"),
            ArtworkUrl = o.Str("artworkUrl"),
            IsExplicit = o.Bool("explicit"),
        };
        var artists = o.Arr("artists");
        if (artists.ValueKind == JsonValueKind.Array)
            foreach (var a in artists.EnumerateArray()) { t.ArtistId = a.Str("id"); break; }
        return t;
    }

    private static Album AlbumFromObj(JsonElement o)
    {
        var a = new Album { Id = o.Str("id"), Name = o.Str("name"), ArtworkUrl = o.Str("artworkUrl") };
        var artists = o.Arr("artists");
        if (artists.ValueKind == JsonValueKind.Array)
            foreach (var ar in artists.EnumerateArray()) { a.ArtistLine = ar.Str("name"); break; }
        return a;
    }

    private static ArtistInfo ArtistFromObj(JsonElement o) =>
        new() { Id = o.Str("id"), Name = o.Str("name"), ArtworkUrl = o.Str("artworkUrl"), NbFans = o.Num("nbFans") };

    private static JsonDocument? TryParse(string json)
    {
        try { return JsonDocument.Parse(string.IsNullOrEmpty(json) ? "{}" : json); }
        catch { return null; }
    }

    public static List<Track> ParseTracks(string json)
    {
        var outl = new List<Track>();
        using var doc = TryParse(json);
        if (doc == null) return outl;
        var arr = doc.RootElement.Arr("tracks");
        if (arr.ValueKind == JsonValueKind.Array)
            foreach (var v in arr.EnumerateArray()) outl.Add(TrackFromObj(v));
        return outl;
    }

    // Blank, unparseable, or an object with a non-empty "error" string.
    // {"tracks":[]} is a successful empty list. TryParse turns a blank string
    // into "{}", so a null engine pointer has to be rejected here, before that.
    // A bare array is not an error envelope; the list endpoints return objects,
    // so an array from one of them is still a failure.
    public static bool LoadFailed(string json)
    {
        if (string.IsNullOrWhiteSpace(json)) return true;
        try
        {
            using var doc = JsonDocument.Parse(json);
            var root = doc.RootElement;
            if (root.ValueKind != JsonValueKind.Object) return true;
            if (root.TryGetProperty("error", out var err) && err.ValueKind == JsonValueKind.String
                && !string.IsNullOrEmpty(err.GetString()))
                return true;
            return false;
        }
        catch { return true; }
    }

    // The engine fills a failed Home section with an empty array instead of
    // failing the page. No top tracks, no top albums and no playlists is the
    // signal that the load did not land. A brand-new account with nothing on
    // Home looks the same, so it gets Retry too.
    public static bool HomeEmpty(string json)
    {
        try
        {
            using var doc = JsonDocument.Parse(json);
            var root = doc.RootElement;
            if (root.ValueKind != JsonValueKind.Object) return false;
            return ArrayLen(root, "topTracks") == 0
                && ArrayLen(root, "topAlbums") == 0
                && ArrayLen(root, "playlists") == 0;
        }
        catch { return false; }
    }

    private static int ArrayLen(JsonElement obj, string name)
    {
        if (obj.TryGetProperty(name, out var v) && v.ValueKind == JsonValueKind.Array)
            return v.GetArrayLength();
        return 0;
    }

    public static QueueSnapshot ParseQueueSnapshot(string json)
    {
        var s = new QueueSnapshot();
        using var doc = TryParse(json);
        if (doc == null || doc.RootElement.ValueKind != JsonValueKind.Object) return s;
        var root = doc.RootElement;
        var arr = root.Arr("tracks");
        if (arr.ValueKind != JsonValueKind.Array) return s;
        foreach (var v in arr.EnumerateArray()) s.Tracks.Add(TrackFromObj(v));
        s.Version = root.Num("version");
        s.Index = (int)root.Num("index", -1);
        s.Valid = true;
        return s;
    }

    public static SavedSession ParseSession(string json)
    {
        var s = new SavedSession();
        using var doc = TryParse(json);
        if (doc == null || doc.RootElement.ValueKind != JsonValueKind.Object) return s;
        var arr = doc.RootElement.Arr("tracks");
        if (arr.ValueKind == JsonValueKind.Array)
            foreach (var v in arr.EnumerateArray()) s.Tracks.Add(TrackFromObj(v));
        s.Index = (int)doc.RootElement.Num("index");
        s.PositionMs = (long)doc.RootElement.Num("positionMs");
        return s;
    }

    public static CacheInfo ParseCache(string json)
    {
        var c = new CacheInfo();
        using var doc = TryParse(json);
        if (doc == null || doc.RootElement.ValueKind != JsonValueKind.Object) return c;
        c.Enabled = doc.RootElement.Bool("enabled");
        c.Bytes = (long)doc.RootElement.Num("bytes");
        var arr = doc.RootElement.Arr("tracks");
        if (arr.ValueKind == JsonValueKind.Array)
            foreach (var v in arr.EnumerateArray())
                c.Tracks.Add(new CachedTrack
                {
                    Id = v.Str("id"),
                    Format = v.Str("format"),
                    Bytes = (long)v.Num("bytes"),
                    Title = v.Str("title"),
                    Artist = v.Str("artist"),
                    DurationMs = (long)v.Num("durationMs"), // 0 when unknown
                });
        return c;
    }

    // DZProfilesJSON is a bare array (an error envelope parses to an empty list).
    public static List<Profile> ParseProfiles(string json)
    {
        var outl = new List<Profile>();
        using var doc = TryParse(json);
        if (doc == null || doc.RootElement.ValueKind != JsonValueKind.Array) return outl;
        foreach (var v in doc.RootElement.EnumerateArray())
            outl.Add(new Profile
            {
                UserId = v.Str("userId"),
                Name = v.Str("name"),
                PictureUrl = v.Str("pictureUrl"),
                IsKid = v.Bool("isKid"),
                IsAdmin = v.Bool("isAdmin"),
                Current = v.Bool("current"),
            });
        return outl;
    }

    public static Playlist PlaylistFromObj(JsonElement v) => new Playlist
    {
        Id = v.Str("id"),
        Name = v.Str("name"),
        Owner = v.Str("owner"),
        OwnerId = v.Str("ownerId"),
        CanEdit = v.Bool("canEdit"),
        TrackCount = (int)v.Num("trackCount"),
        ArtworkUrl = v.Str("artworkUrl"),
    };

    private static List<T>? Shelf<T>(JsonElement root, string key, Func<JsonElement, T> parse)
    {
        var rows = root.Arr(key);
        if (rows.ValueKind != JsonValueKind.Array) return null;
        var items = new List<T>();
        foreach (var row in rows.EnumerateArray()) items.Add(parse(row));
        return items;
    }

    private static List<T> BrowseRows<T>(string json, string key, Func<JsonElement, T> parse)
    {
        using var doc = TryParse(json);
        return Shelf(doc?.RootElement ?? default, key, parse) ?? new();
    }

    public static List<Album> ParseAlbums(string json) => BrowseRows(json, "albums", AlbumFromObj);
    public static List<ArtistInfo> ParseArtists(string json) => BrowseRows(json, "artists", ArtistFromObj);
    public static List<Playlist> ParsePlaylists(string json) => BrowseRows(json, "playlists", PlaylistFromObj);

    // A null shelf is unavailable. Only an array establishes membership.
    public static LibraryShelves? ParseLibrary(string json, string listener)
    {
        using var doc = TryParse(json);
        if (doc == null || listener.Length == 0 || doc.RootElement.Str("listener") != listener) return null;
        var root = doc.RootElement;
        return new LibraryShelves
        {
            Albums = Shelf(root, "albums", AlbumFromObj),
            Artists = Shelf(root, "artists", ArtistFromObj),
            Playlists = Shelf(root, "playlists", PlaylistFromObj),
        };
    }

    public static List<Podcast> ParsePodcasts(string json)
    {
        var outl = new List<Podcast>();
        using var doc = TryParse(json);
        if (doc == null) return outl;
        var arr = doc.RootElement.Arr("podcasts");
        if (arr.ValueKind == JsonValueKind.Array)
            foreach (var v in arr.EnumerateArray())
                outl.Add(new Podcast
                {
                    Id = v.Str("id"),
                    Name = v.Str("name"),
                    Description = v.Str("description"),
                    ArtworkUrl = v.Str("artworkUrl"),
                    EpisodeCount = (int)v.Num("episodeCount"),
                });
        return outl;
    }

    public static List<Episode> ParseEpisodes(string json)
    {
        using var doc = TryParse(json);
        if (doc == null) return new();
        return EpisodeRows(doc.RootElement.Arr("episodes"));
    }

    internal static List<Episode> EpisodeRows(JsonElement arr)
    {
        var outl = new List<Episode>();
        if (arr.ValueKind == JsonValueKind.Array)
            foreach (var v in arr.EnumerateArray())
                outl.Add(new Episode
                {
                    Id = v.Str("id"),
                    Title = v.Str("title"),
                    Description = v.Str("description"),
                    ArtworkUrl = v.Str("artworkUrl"),
                    DurationMs = v.Num("durationMs"),
                    PodcastName = v.Str("podcastName"),
                    ReleaseDate = v.Str("releaseDate"),
                });
        return outl;
    }

    public static Account ParseAccount(string json)
    {
        var a = new Account();
        using var doc = TryParse(json);
        if (doc == null) return a;
        var o = doc.RootElement;
        a.UserId = o.Str("userId");
        a.Name = o.Str("name");
        a.Offer = o.Str("offer");
        a.CanHq = o.Bool("canHq");
        a.CanHifi = o.Bool("canHifi");
        a.LoggedIn = o.Bool("loggedIn");
        a.Premium = o.Bool("premium"); // false = Deezer Free (no on-demand)
        return a;
    }

    public static Lyrics ParseLyrics(string json)
    {
        var ly = new Lyrics();
        using var doc = TryParse(json);
        if (doc == null) return ly;
        var o = doc.RootElement;
        ly.Plain = o.Str("plain");
        ly.IsSynced = o.Bool("isSynced");
        var arr = o.Arr("synced");
        if (arr.ValueKind == JsonValueKind.Array)
            foreach (var v in arr.EnumerateArray())
                ly.Synced.Add(new LyricLine { TimeMs = v.Num("timeMs"), Text = v.Str("text") });
        return ly;
    }

    public static ArtistProfile ParseArtistProfile(string json)
    {
        var p = new ArtistProfile();
        using var doc = TryParse(json);
        if (doc == null) return p;
        var o = doc.RootElement;
        if (o.ValueKind == JsonValueKind.Object && o.TryGetProperty("artist", out var ar) && ar.ValueKind == JsonValueKind.Object)
            p.Artist = ArtistFromObj(ar);
        var top = o.Arr("top");
        if (top.ValueKind == JsonValueKind.Array) foreach (var v in top.EnumerateArray()) p.Top.Add(TrackFromObj(v));
        var albums = o.Arr("albums");
        if (albums.ValueKind == JsonValueKind.Array) foreach (var v in albums.EnumerateArray()) p.Albums.Add(AlbumFromObj(v));
        var related = o.Arr("related");
        if (related.ValueKind == JsonValueKind.Array) foreach (var v in related.EnumerateArray()) p.Related.Add(ArtistFromObj(v));
        return p;
    }

    public static List<AudioDevice> ParseDevices(string json)
    {
        var outl = new List<AudioDevice>();
        using var doc = TryParse(json);
        if (doc == null) return outl;
        var arr = doc.RootElement.Arr("devices");
        if (arr.ValueKind == JsonValueKind.Array)
            foreach (var v in arr.EnumerateArray())
                outl.Add(new AudioDevice { Id = v.Str("id"), Name = v.Str("name"), IsDefault = v.Bool("isDefault") });
        return outl;
    }

    // DZDiscoverDevices returns a BARE array [{...}] (or an {"error":...} object,
    // which is not an array -> parses to empty).
    public static List<ConnectDevice> ParseConnectDevices(string json)
    {
        var outl = new List<ConnectDevice>();
        using var doc = TryParse(json);
        if (doc == null) return outl;
        var root = doc.RootElement;
        if (root.ValueKind == JsonValueKind.Array)
            foreach (var v in root.EnumerateArray())
                outl.Add(new ConnectDevice
                {
                    Name = v.Str("name"),
                    Addr = v.Str("addr"),
                    Client = v.Str("client"),
                    Version = v.Str("version"),
                    Tailnet = v.Str("provider") == "tailnet",
                    Reachable = v.Bool("reachable"),
                    Paired = v.Bool("paired"),
                });
        return outl;
    }

    public static TailnetSettings ParseTailnet(string json)
    {
        var t = new TailnetSettings();
        using var doc = TryParse(json);
        if (doc == null || doc.RootElement.ValueKind != JsonValueKind.Object) return t;
        static void Fill(List<string> to, JsonElement from)
        {
            if (from.ValueKind != JsonValueKind.Array) return;
            foreach (var v in from.EnumerateArray())
                if (v.ValueKind == JsonValueKind.String) to.Add(v.GetString()!);
        }
        Fill(t.Managed, doc.RootElement.Arr("managed"));
        if (doc.RootElement.TryGetProperty("config", out var config) && config.ValueKind == JsonValueKind.Object)
        {
            t.On = config.Str("provider") == "system";
            Fill(t.Peers, config.Arr("peers"));
        }
        return t;
    }

    // DZHistoryRecentJSON returns a BARE array [{trackId,title,artist,album,kind}].
    // Each entry becomes an id-playable Track (duration unknown -> the engine fills
    // it on play; no artwork url is stored in history). kind=="episode" flags a
    // podcast episode so the shared play path routes it through DZPlayEpisode
    // (B14 history replay).
    public static List<Track> ParseHistoryRecent(string json)
    {
        var outl = new List<Track>();
        using var doc = TryParse(json);
        if (doc == null) return outl;
        var root = doc.RootElement;
        if (root.ValueKind == JsonValueKind.Array)
            foreach (var v in root.EnumerateArray())
            {
                string id = v.Str("trackId");
                if (string.IsNullOrEmpty(id)) continue;
                outl.Add(new Track
                {
                    Id = id,
                    Name = v.Str("title"),
                    ArtistLine = v.Str("artist"),
                    AlbumName = v.Str("album"),
                    IsEpisode = v.Str("kind") == "episode",
                });
            }
        return outl;
    }

    // A bare JSON array of ids (["123",...] or [123,...]) -> list of string ids.
    // Seeds the GUI liked-ids cache from DZFavoriteIDsJSON; tolerates numeric ids.
    public static List<string> ParseIdArray(string json)
    {
        var outl = new List<string>();
        using var doc = TryParse(json);
        if (doc == null) return outl;
        var root = doc.RootElement;
        if (root.ValueKind == JsonValueKind.Array)
            foreach (var v in root.EnumerateArray())
            {
                if (v.ValueKind == JsonValueKind.String)
                {
                    var s = v.GetString();
                    if (!string.IsNullOrEmpty(s)) outl.Add(s);
                }
                else if (v.ValueKind == JsonValueKind.Number)
                {
                    outl.Add(v.GetRawText());
                }
            }
        return outl;
    }

    // DZHistoryStatsJSON: {topTracks:[...], topArtists:[...], totalSeconds:N}.
    public static HistoryStats ParseHistoryStats(string json)
    {
        var s = new HistoryStats();
        using var doc = TryParse(json);
        if (doc == null) return s;
        var o = doc.RootElement;
        s.TotalSeconds = o.Num("totalSeconds");
        var tt = o.Arr("topTracks");
        if (tt.ValueKind == JsonValueKind.Array)
            foreach (var v in tt.EnumerateArray())
                s.TopTracks.Add(new TrackStat
                {
                    TrackId = v.Str("trackId"),
                    Title = v.Str("title"),
                    Artist = v.Str("artist"),
                    Plays = (int)v.Num("plays"),
                    TotalSec = v.Num("totalSec"),
                });
        var ta = o.Arr("topArtists");
        if (ta.ValueKind == JsonValueKind.Array)
            foreach (var v in ta.EnumerateArray())
                s.TopArtists.Add(new ArtistStat
                {
                    Artist = v.Str("artist"),
                    Plays = (int)v.Num("plays"),
                    TotalSec = v.Num("totalSec"),
                });
        return s;
    }

    public static UpdateInfo ParseUpdateInfo(string json)
    {
        var u = new UpdateInfo();
        using var doc = TryParse(json);
        if (doc == null) return u;
        var o = doc.RootElement;
        u.Current = o.Str("current");
        u.Latest = o.Str("latest");
        u.HasUpdate = o.Bool("hasUpdate");
        u.Url = o.Str("url");
        u.Notes = o.Str("notes");
        return u;
    }

    public static EQState ParseEQ(string json)
    {
        var eq = new EQState();
        using var doc = TryParse(json);
        if (doc == null) return eq;
        var o = doc.RootElement;
        eq.Enabled = o.Bool("enabled");
        eq.Mono = o.Bool("mono");
        eq.PreampDb = o.Dbl("preampDb");
        eq.Preset = o.Str("preset", eq.Preset);
        FillDoubles(o.Arr("gainsDb"), eq.GainsDb);
        FillDoubles(o.Arr("bands"), eq.Bands); // keep the built-in centers if absent
        var presets = o.Arr("presets");
        if (presets.ValueKind == JsonValueKind.Array)
            foreach (var v in presets.EnumerateArray())
                if (v.ValueKind == JsonValueKind.String) eq.Presets.Add(v.GetString() ?? "");
        return eq;
    }

    // Copy a JSON number array into a fixed-size buffer (extra elements ignored,
    // missing/short arrays leave the defaults in place).
    private static void FillDoubles(JsonElement arr, double[] dst)
    {
        if (arr.ValueKind != JsonValueKind.Array) return;
        int i = 0;
        foreach (var v in arr.EnumerateArray())
        {
            if (i >= dst.Length) break;
            if (v.ValueKind == JsonValueKind.Number && v.TryGetDouble(out var d)) dst[i] = d;
            i++;
        }
    }

    public static HomeData ParseHome(string json)
    {
        var h = new HomeData();
        using var doc = TryParse(json);
        if (doc == null) return h;
        var o = doc.RootElement;
        var tracks = o.Arr("topTracks");
        if (tracks.ValueKind == JsonValueKind.Array)
            foreach (var v in tracks.EnumerateArray()) h.TopTracks.Add(TrackFromObj(v));
        var plists = o.Arr("playlists");
        if (plists.ValueKind == JsonValueKind.Array)
            foreach (var v in plists.EnumerateArray())
                h.Playlists.Add(new Playlist
                {
                    Id = v.Str("id"),
                    Name = v.Str("name"),
                    Owner = v.Str("owner"),
                    OwnerId = v.Str("ownerId"),
                    CanEdit = v.Bool("canEdit"),
                    TrackCount = (int)v.Num("trackCount"),
                    ArtworkUrl = v.Str("artworkUrl"),
                });
        return h;
    }
}

// ---- config dir + arl + settings persistence --------------------------------
// SAME on-disk formats as main.cpp so existing logins/settings carry over:
//   %APPDATA%\opendeezer\arl.txt      (the login, until it moves into the Credential Manager)
//   %APPDATA%\opendeezer\settings.json {quality,closeToTray,replayGain,gapless,crossfadeMs,audioDevice}
internal static class Config
{
    public static string ConfigDir()
    {
        var appdata = Environment.GetEnvironmentVariable("APPDATA");
        if (string.IsNullOrEmpty(appdata)) appdata = Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData);
        return string.IsNullOrEmpty(appdata) ? "" : Path.Combine(appdata, "opendeezer");
    }

    private static string SettingsPath()
    {
        var d = ConfigDir();
        return string.IsNullOrEmpty(d) ? "" : Path.Combine(d, "settings.json");
    }

    // Restrict the config directory, arl.txt and session files to the current
    // Windows user. Go's chmod is a no-op here, so this is the Windows half of
    // item 7. ACL edits do not open or read the credential.
    public static void TightenPrivate()
    {
        var d = ConfigDir();
        if (string.IsNullOrEmpty(d) || !Directory.Exists(d)) return;
        RestrictDir(d);
        RestrictFile(Path.Combine(d, "arl.txt"));
        RestrictFile(Path.Combine(d, "control-token.txt"));
        RestrictFile(Path.Combine(d, "peer-sessions.json"));
        RestrictFile(Path.Combine(d, "history.jsonl"));
        RestrictFile(Path.Combine(d, "resume.json"));
        var mc = Path.Combine(d, "mediacache");
        if (Directory.Exists(mc))
        {
            RestrictDir(mc);
            try { foreach (var p in Directory.GetFiles(mc)) RestrictFile(p); } catch { }
        }
        try
        {
            foreach (var p in Directory.GetFiles(d, "session-*.json")) RestrictFile(p);
        }
        catch { }
    }

    private static void RestrictDir(string path)
    {
        try
        {
            var id = WindowsIdentity.GetCurrent().User;
            if (id == null) return;
            var info = new DirectoryInfo(path);
            if ((info.Attributes & FileAttributes.ReparsePoint) != 0) return;
            var acl = info.GetAccessControl();
            acl.SetAccessRuleProtection(true, false);
            foreach (FileSystemAccessRule rule in acl.GetAccessRules(true, true, typeof(SecurityIdentifier)))
                acl.RemoveAccessRule(rule);
            acl.AddAccessRule(new FileSystemAccessRule(id, FileSystemRights.FullControl,
                InheritanceFlags.ContainerInherit | InheritanceFlags.ObjectInherit,
                PropagationFlags.None, AccessControlType.Allow));
            info.SetAccessControl(acl);
        }
        catch { }
    }

    private static void RestrictFile(string path)
    {
        try
        {
            if (!File.Exists(path)) return;
            var id = WindowsIdentity.GetCurrent().User;
            if (id == null) return;
            var info = new FileInfo(path);
            if ((info.Attributes & FileAttributes.ReparsePoint) != 0) return;
            var acl = info.GetAccessControl();
            acl.SetAccessRuleProtection(true, false);
            foreach (FileSystemAccessRule rule in acl.GetAccessRules(true, true, typeof(SecurityIdentifier)))
                acl.RemoveAccessRule(rule);
            acl.AddAccessRule(new FileSystemAccessRule(id, FileSystemRights.FullControl, AccessControlType.Allow));
            info.SetAccessControl(acl);
        }
        catch { }
    }

    // The login for DZInit: %DEEZER_ARL%, else the one saved last, else "".
    public static string LoadArl()
    {
        TightenPrivate(); // modes/ACL only; does not open arl.txt
        return DeezerCore.TakeJson(DeezerCore.DZLoadARL());
    }

    // Keep a login that worked for the next launch.
    public static void SaveArl(string arl)
    {
        var d = ConfigDir();
        if (string.IsNullOrEmpty(d)) return;
        try
        {
            Directory.CreateDirectory(d);
            RestrictDir(d); // restrict directory first so new arl.txt inherits owner-only ACL
        }
        catch { }
        DeezerCore.DZSaveARL(arl);
        TightenPrivate();
    }

    public static Settings LoadSettings()
    {
        var s = new Settings();
        try
        {
            var path = SettingsPath();
            if (string.IsNullOrEmpty(path) || !File.Exists(path)) return s;
            using var doc = JsonDocument.Parse(File.ReadAllText(path));
            var o = doc.RootElement;
            s.Quality = (int)o.Num("quality", s.Quality);
            s.CloseToTray = o.Bool("closeToTray", s.CloseToTray);
            s.ReplayGain = o.Bool("replayGain", s.ReplayGain);
            s.Gapless = o.Bool("gapless", s.Gapless);
            s.CrossfadeMs = (int)o.Num("crossfadeMs", s.CrossfadeMs);
            s.AudioDevice = o.Str("audioDevice", s.AudioDevice);
            s.Language = o.Str("language", s.Language);
        }
        catch { }
        return s;
    }

    public static void SaveSettings(Settings s)
    {
        var dir = ConfigDir();
        if (string.IsNullOrEmpty(dir)) return;
        try
        {
            Directory.CreateDirectory(dir);
            var o = new JsonObject
            {
                ["quality"] = s.Quality,
                ["closeToTray"] = s.CloseToTray,
                ["replayGain"] = s.ReplayGain,
                ["gapless"] = s.Gapless,
                ["crossfadeMs"] = s.CrossfadeMs,
                ["audioDevice"] = s.AudioDevice,
                ["language"] = s.Language,
            };
            File.WriteAllText(SettingsPath(), o.ToJsonString());
        }
        catch { }
    }
}

/// <summary>Shows a slider's millisecond value as m:ss in its thumb tooltip.</summary>
public sealed partial class TimeTextConverter : Microsoft.UI.Xaml.Data.IValueConverter
{
    public object Convert(object value, Type targetType, object parameter, string language) =>
        Wire.TimeText(value is double ms ? (long)ms : 0);

    public object ConvertBack(object value, Type targetType, object parameter, string language) =>
        throw new NotSupportedException();
}
