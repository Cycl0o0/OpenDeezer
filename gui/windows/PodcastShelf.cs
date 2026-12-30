using System;
using System.Collections.Generic;
using System.Linq;
using System.Text.Json;

namespace OpenDeezer;

// Each read creates a new snapshot, even if the same listener gets identical
// data. The page that offered an action must still own that snapshot on click.
internal sealed class PodcastShelf
{
    internal readonly record struct Progress(long PositionMs, bool Played)
    {
        internal long Resume(long duration) =>
            !Played && PositionMs > 0 && (duration <= 0 || PositionMs < duration) ? PositionMs : 0;
    }

    internal readonly List<Podcast> Shows = new();
    internal readonly Dictionary<string, Progress> Episodes = new();
    internal readonly List<Episode> Latest = new();
    internal int Missing;
    private List<Episode>? _feedOrder;

    internal static PodcastShelf? Read(string json, string listener)
    {
        if (string.IsNullOrEmpty(listener) || string.IsNullOrWhiteSpace(json)) return null;
        try
        {
            using var doc = JsonDocument.Parse(json);
            var root = doc.RootElement;
            if (root.ValueKind != JsonValueKind.Object || root.Str("listener") != listener || root.TryGetProperty("error", out _) ||
                root.Arr("shows").ValueKind != JsonValueKind.Array ||
                !root.TryGetProperty("episodes", out var episodes) || episodes.ValueKind != JsonValueKind.Object ||
                root.Num("missing", -1) < 0) return null;

            var shelf = new PodcastShelf { Missing = (int)root.Num("missing") };
            foreach (var show in root.Arr("shows").EnumerateArray())
            {
                if (show.Str("id") == "" || show.Str("name") == "") return null;
                shelf.Shows.Add(new Podcast { Id = show.Str("id"), Name = show.Str("name"), ArtworkUrl = show.Str("artworkUrl") });
            }
            foreach (var row in episodes.EnumerateObject())
            {
                var value = row.Value;
                if (value.ValueKind != JsonValueKind.Object) return null;
                if (value.TryGetProperty("played", out var flag) &&
                    flag.ValueKind is not (JsonValueKind.True or JsonValueKind.False)) return null;
                long position = value.Num("positionMs", value.TryGetProperty("positionMs", out _) ? -1 : 0);
                if (position < 0 || row.Name.Length == 0) return null;
                shelf.Episodes.Add(row.Name, new Progress(position, value.Bool("played")));
            }
            if (root.TryGetProperty("latest", out var latest))
            {
                if (latest.ValueKind != JsonValueKind.Array) return null;
                shelf.Latest.AddRange(Wire.EpisodeRows(latest));
            }
            return shelf;
        }
        catch (JsonException) { return null; }
        catch (ArgumentException) { return null; }
    }

    internal bool Follows(string id) => Shows.Exists(show => show.Id == id);
    internal Progress Status(string id) => Episodes.GetValueOrDefault(id);

    internal string Subscription(Podcast pod) => JsonSerializer.Serialize(new
    {
        action = Follows(pod.Id) ? "unfollow" : "follow",
        show = new { id = pod.Id, name = pod.Name, artworkUrl = pod.ArtworkUrl }
    });

    internal string Mark(string id) =>
        JsonSerializer.Serialize(new { action = Status(id).Played ? "unplayed" : "played", id });

    // An edit returns only the local library. Preserve the order we got from
    // the provider within each date and keep the partial-feed warning.
    internal void UpdateFeed(PodcastShelf previous)
    {
        Missing = previous.Missing;
        // A second toggle must still start from the original response. Using
        // the last rendered rows moves equal-date episodes after a round trip.
        _feedOrder = previous._feedOrder ?? previous.Latest;
        Latest.AddRange(_feedOrder.OrderBy(e => Status(e.Id).Played)
            .ThenByDescending(e => e.ReleaseDate, StringComparer.Ordinal));
    }
}
