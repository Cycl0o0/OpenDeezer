// A listener owns a snapshot. A job token owns a single estimate or transfer.
// UI code never approves by collection ID and never retries a write on error.
using System;
using System.Collections.Generic;
using System.Text.Json;
using System.Threading.Tasks;

namespace OpenDeezer;

internal sealed record SavedSource(string Kind, string Id, string Title, string Cover = "")
{
    public string Name => Kind == "liked" ? Loc.S("Nav_LikedSongs") :
        string.IsNullOrEmpty(Title) ? Id : Title;

    public bool Matches(SavedSource? other) =>
        other != null && Kind == other.Kind && (Kind == "liked" || Id == other.Id);
}

internal sealed record SavedSong(string Id, string Title, string Artist, long DurationMs, long Bytes)
{
    public bool Playable => Bytes > 0 && !string.IsNullOrEmpty(Id);
    public string Name => string.IsNullOrEmpty(Title) ? Id : Title;
    public Track AsTrack() => new()
    {
        Id = Id, Name = Name, ArtistLine = Artist, DurationMs = DurationMs
    };
}

internal sealed record SavedList(string Listener, string Kind, string Id, string Title,
                                 string Cover, List<SavedSong> Tracks)
{
    public SavedSource Source => new(Kind, Id, Title, Cover);

    // Selected is an occurrence in the displayed snapshot. Check even the
    // pending positions before using it as a cursor in the compact queue.
    public (List<Track> Songs, int Index)? Queue(SavedList displayed, int selected)
    {
        if (Listener != displayed.Listener || Id != displayed.Id || Kind != displayed.Kind ||
            Tracks.Count != displayed.Tracks.Count) return null;
        var songs = new List<Track>();
        int index = -1;
        for (int i = 0; i < Tracks.Count; i++)
        {
            var song = Tracks[i];
            if (song != displayed.Tracks[i]) return null;
            if (!song.Playable) continue;
            if (i == selected) index = songs.Count;
            songs.Add(song.AsTrack());
        }
        if (index < 0) return null;
        return (songs, index);
    }
}

internal sealed record SavedEstimate(int Rows, int Cached, int Missing, long Required, long Available,
                                     List<string> Skipped);
internal sealed record SavedProgress(int Completed, int Total, int Skipped, long Downloaded, long InFlight);

internal sealed record SavedReply(string Status, string Job = "", SavedSource? Source = null,
    SavedEstimate? Estimate = null, SavedProgress? Progress = null, List<SavedList>? Collections = null)
{
    public bool Running => Status is "estimate" or "download";
    public bool Active => Running || Status == "ready";
    public bool CanStart => Status == "ready" && !string.IsNullOrEmpty(Job) && Source != null &&
        Estimate is { Required: >= 0, Available: >= 0 } q && q.Required <= q.Available;
}

internal sealed class SavedLibrary
{
    private readonly string _owner;
    private readonly Func<string, string, string> _call;
    private readonly Func<string> _current;
    private static readonly JsonSerializerOptions Options = new(JsonSerializerDefaults.Web);

    public SavedLibrary(string owner, Func<string, string, string> call, Func<string> current)
    {
        _owner = owner;
        _call = call;
        _current = current;
    }

    private SavedReply Send(object request)
    {
        if (_owner.Length == 0 || _owner != _current()) return new("listener");
        string json = _call(_owner, JsonSerializer.Serialize(request, Options));
        if (_owner != _current()) return new("listener");
        var reply = JsonSerializer.Deserialize<SavedReply>(json, Options);
        if (reply == null || string.IsNullOrEmpty(reply.Status)) return new("failed");
        if (reply.Active && (string.IsNullOrEmpty(reply.Job) || reply.Source == null)) return new("failed");
        if (reply.Status == "ready" && reply.Estimate?.Skipped == null) return new("failed");
        return reply;
    }

    public Task<SavedReply> Request(string action, SavedSource? source = null, string job = "") =>
        Task.Run(() =>
        {
            try
            {
                if (action is "start" or "cancel" or "status" && job.Length > 0)
                    return Send(new { action, job });
                if (action is "start" or "cancel") return new SavedReply("stale");
                if (action is "prepare" or "forget")
                {
                    if (source == null) return new SavedReply("invalid");
                    if (action == "prepare" && source.Kind == "liked")
                        return Send(new { action, source.Kind, source.Title });
                    return Send(new { action, source.Kind, source.Id, source.Title, source.Cover });
                }
                if (action != "list") return Send(new { action });
                var result = Send(new { action });
                if (result.Status != "ok") return result;
                if (result.Collections == null || result.Collections.Exists(list =>
                    list == null || list.Listener != _owner || list.Tracks == null ||
                    list.Tracks.Exists(song => song == null))) return new SavedReply("listener");
                return result;
            }
            catch { return new SavedReply("failed"); }
        });
}
