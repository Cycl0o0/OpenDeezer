// Listener-bound state for the Windows playlist dialog. Only the UI thread
// changes the draft and phase. The worker receives a serialized snapshot.
using System;
using System.Globalization;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Threading.Tasks;

namespace OpenDeezer;

internal sealed class PlaylistForm
{
    internal enum Phase
    {
        Initial, Reading, Ready, Writing, Conflict, Unavailable, ReadOnly, Unconfirmed, Review, Added, Partial, SelectionChanged, Closed
    }

    private readonly string _listener, _profile, _id;
    private readonly JsonObject? _selection;
    private string _token = "";
    private string _target = "";
    public long Repeats { get; private set; }
    private readonly Func<string, string, string> _send;
    private JsonObject? _before;

    public PlaylistForm(string listener, string profile, string id, JsonObject? selection,
        Func<string, string, string> send)
    {
        _listener = listener;
        _profile = profile;
        _id = id;
        _selection = selection;
        _send = send;
        State = Creating ? Phase.Ready : Phase.Initial;
    }

    public Phase State { get; private set; }
    public bool Creating => _id.Length == 0;
    public bool CanRead => State is Phase.Initial or Phase.Unavailable or Phase.Conflict;
    public bool HasSnapshot => _before != null;
    public string Title { get; private set; } = "";
    public string Description { get; private set; } = "";
    public string Visibility { get; private set; } = "private";
    public bool Refresh { get; private set; }
    public string ConfirmedTitle { get; private set; } = "";
    public void Close()
    {
        State = Phase.Closed;
        if (_token != "") _ = Request(Consume("cancel"));
    }

    private JsonObject Consume(string action)
    {
        string token = _token;
        _token = "";
        return new JsonObject { ["action"] = action, ["token"] = token };
    }

    public async Task Append(string id)
    {
        if (State != Phase.Ready || _selection == null || !ValidId(id)) return;
        _target = id;
        var request = _selection.DeepClone().AsObject();
        request["action"] = "append";
        request["id"] = id;
        await WriteSelection(request, true);
    }

    public async Task Confirm()
    {
        if (State != Phase.Review) return;
        await WriteSelection(Consume("confirm"), false);
    }

    private async Task WriteSelection(JsonObject request, bool mayReview)
    {
        State = Phase.Writing;
        var reply = await Request(request);
        string status = reply.Str("status");
        if (status == "duplicates")
        {
            _token = reply.Str("token");
            Repeats = reply.Num("repeats");
            if (State == Phase.Closed || !mayReview || _token == "" || Repeats <= 0)
            {
                if (_token != "") _ = Request(Consume("cancel"));
                if (State != Phase.Closed) State = Phase.Unconfirmed;
                return;
            }
            State = Phase.Review;
            return;
        }
        if (State == Phase.Closed || status == "listener") { Close(); return; }
        Refresh = true;
        string id = reply.Str("id");
        State = status switch
        {
            "ok" when ValidId(id) && (_target == "" || id == _target) => Phase.Added,
            "created" when _target == "" && ValidId(id) => Phase.Partial,
            "changed" => Phase.SelectionChanged,
            "readonly" => Phase.ReadOnly,
            _ => Phase.Unconfirmed,
        };
    }

    private static bool ValidId(string id) =>
        id.Length > 0 && id[0] != '0' && ulong.TryParse(id, NumberStyles.None, CultureInfo.InvariantCulture, out _);

    private async Task<JsonElement> Request(JsonObject request)
    {
        try
        {
            string payload = request.ToJsonString();
            string json = await Task.Run(() => _send(_listener, payload));
            using var doc = JsonDocument.Parse(json);
            return doc.RootElement.Clone();
        }
        catch (Exception) { return default; } // An ambiguous write must never be replayed.
    }

    public async Task Read()
    {
        if (Creating || !CanRead) return;
        State = Phase.Reading;
        var reply = await Request(new JsonObject { ["action"] = "details", ["id"] = _id });
        if (State == Phase.Closed || reply.Str("status") == "listener") { Close(); return; }
        if (reply.Str("status") == "readonly") { Refresh = true; State = Phase.ReadOnly; return; }
        State = Phase.Unavailable;
        if (reply.Str("status") != "ok" || !reply.TryGetProperty("details", out var details) ||
            details.Str("id") != _id || !ValidId(_id)) return;
        if (!ValidId(_profile) || details.Str("ownerId") != _profile) { Refresh = true; State = Phase.ReadOnly; return; }
        if (!details.TryGetProperty("settings", out var settings) || settings.ValueKind != JsonValueKind.Object ||
            string.IsNullOrWhiteSpace(settings.Str("title")) ||
            !settings.TryGetProperty("description", out var description) || description.ValueKind != JsonValueKind.String ||
            settings.Str("visibility") is not ("private" or "public" or "collaborative")) return;

        _before = JsonNode.Parse(details.GetRawText())!.AsObject();
        Title = settings.Str("title");
        Description = settings.Str("description");
        Visibility = settings.Str("visibility");
        State = Phase.Ready;
    }

    public async Task Save(string title, string description, string visibility)
    {
        if (State != Phase.Ready || (!Creating && !HasSnapshot) ||
            string.IsNullOrWhiteSpace(title) || visibility is not ("private" or "public" or "collaborative")) return;
        // Preserve untouched values for exact confirmation. WinUI uses CR for new lines.
        if (Creating || title != Title) title = title.Trim();
        if (Creating || description != Description)
            description = description.Replace("\r\n", "\n").Replace('\r', '\n');
        State = Phase.Writing;
        var request = new JsonObject
        {
            ["action"] = Creating ? "create" : "update",
            ["settings"] = new JsonObject { ["title"] = title, ["description"] = description, ["visibility"] = visibility },
        };
        if (_before != null) request["before"] = _before.DeepClone();
        if (_selection != null)
        {
            request["action"] = "createWithTracks";
            foreach (var item in _selection) request[item.Key] = item.Value?.DeepClone();
            await WriteSelection(request, true);
            return;
        }
        var reply = await Request(request);
        if (State == Phase.Closed) return;
        string status = reply.Str("status");
        if (status == "listener") { Close(); return; }
        if (status == "readonly") { Refresh = true; State = Phase.ReadOnly; return; }
        if (status == "changed" && !Creating) { Refresh = true; State = Phase.Conflict; return; }
        if (status == "invalid") { State = Phase.Ready; return; }

        Refresh = true;
        string id = reply.Str("id");
        if (status != "ok" || !ValidId(id) || (!Creating && id != _id))
        {
            State = Phase.Unconfirmed;
            return;
        }
        ConfirmedTitle = title;
        Close();
    }
}
