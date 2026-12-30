// The engine owns a single page across dialogs. Order native calls so an
// outstanding open cannot displace the page of a newly opened window.
using System;
using System.Collections.Generic;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Threading;
using System.Threading.Tasks;

namespace OpenDeezer;

internal sealed class RecommendationReview
{
    internal sealed record Row(int Number, string Id, string Name, string Detail, string Action);
    internal sealed record Page(string Tab, string Handle, List<Row> Rows, bool More, long Estimate);

    private readonly string _listener;
    private readonly Func<string, string, string> _send;
    private static Task _tail = Task.CompletedTask;
    private volatile bool _closed;
    internal Page? Displayed { get; private set; }
    internal Row? Selection { get; private set; }
    internal bool Working { get; private set; }
    internal bool Writing { get; private set; }
    internal string Status { get; private set; } = "";

    internal RecommendationReview(string listener, Func<string, string, string> send)
    {
        _listener = listener;
        _send = send;
    }

    // Only the UI thread enqueues work. A queued write has already been
    // approved. Never replay it, even when the acknowledgement is lost.
    private Task<JsonElement> Request(string tab, string action, string handle = "", string id = "")
    {
        var cmd = new JsonObject { ["tab"] = tab, ["action"] = action };
        if (handle.Length > 0) cmd["handle"] = handle;
        if (id.Length > 0) { cmd["id"] = id; cmd["confirmed"] = true; }
        string body = cmd.ToJsonString();
        var job = _tail.ContinueWith(_ =>
        {
            try
            {
                if (_closed && action == "open") return default(JsonElement);
                if (_closed && action == "next")
                {
                    // The cursor command took the page out of the UI. Retire
                    // its handle without reading another page for a closed view.
                    _send(_listener, new JsonObject
                    {
                        ["action"] = "close", ["tab"] = tab, ["handle"] = handle
                    }.ToJsonString());
                    return default(JsonElement);
                }
                using var doc = JsonDocument.Parse(_send(_listener, body));
                return doc.RootElement.Clone();
            }
            catch (Exception) { return default(JsonElement); }
        }, CancellationToken.None, TaskContinuationOptions.None, TaskScheduler.Default);
        _tail = job;
        return job;
    }

    private void Release()
    {
        var old = Displayed;
        Displayed = null;
        Selection = null;
        if (old != null) _ = Request(old.Tab, "close", old.Handle);
    }

    internal void Close()
    {
        _closed = true;
        Release();
    }

    internal static Page? Parse(string tab, JsonElement reply)
    {
        string handle = reply.Str("handle");
        var items = reply.Arr("items");
        if (reply.Str("status") != "ok" || handle.Length == 0 || items.ValueKind != JsonValueKind.Array)
            return null;
        var rows = new List<Row>();
        var byId = new Dictionary<string, string>();
        int number = 0;
        foreach (var item in items.EnumerateArray())
        {
            number++;
            string id = item.Str("id"), name = item.Str("name"), action = item.Str("action");
            if (id.Length == 0) continue;
            if (!item.TryGetProperty("banned", out var flag) ||
                !(action == "ban" && flag.ValueKind == JsonValueKind.False && tab == "includedArtists" ||
                  action == "allow" && flag.ValueKind == JsonValueKind.True))
                action = "";
            if (byId.TryGetValue(id, out var previous) && previous != action) action = "";
            byId[id] = action;
            if (string.IsNullOrWhiteSpace(name)) continue;
            var details = new List<string>();
            foreach (var key in new[] { "artist", "album", "favoritedAt", "bannedAt" })
            {
                string value = item.Str(key);
                if (!string.IsNullOrWhiteSpace(value)) details.Add(value);
            }
            rows.Add(new Row(number, id, name, string.Join(" · ", details), action));
        }
        // Keep repeated occurrences in service order, including their distinct credits.
        for (int i = 0; i < rows.Count; i++)
            if (byId[rows[i].Id] == "") rows[i] = rows[i] with { Action = "" };
        return new Page(tab, handle, rows, reply.Bool("more"), reply.Num("estimatedCount", -1));
    }

    internal async Task Load(string tab, Page? next = null)
    {
        if (_closed || Working || Selection != null || _listener.Length == 0 ||
            (next != null && (!ReferenceEquals(next, Displayed) || !next.More || next.Tab != tab))) return;
        Working = true;
        if (next == null) Release();
        else Displayed = null;
        Status = "";
        var reply = await Request(tab, next == null ? "open" : "next", next?.Handle ?? "");
        var page = Parse(tab, reply);
        if (_closed)
        {
            if (page != null) _ = Request(tab, "close", page.Handle);
            return;
        }
        Displayed = page;
        Working = false;
        Status = reply.Str("status") == "listener" ? "listener" : page == null ? "failed" : "ok";
    }

    internal bool Select(Page page, Row row)
    {
        if (_closed || Working || Selection != null || !ReferenceEquals(Displayed, page) ||
            row.Action == "" || !page.Rows.Exists(item => ReferenceEquals(item, row))) return false;
        Selection = row;
        return true;
    }

    internal void Cancel() => Selection = null;

    internal async Task Approve(Page page, Row row)
    {
        if (_closed || Working || !ReferenceEquals(page, Displayed) || !ReferenceEquals(row, Selection)) return;
        Selection = null;
        Displayed = null;
        Working = Writing = true;
        var reply = await Request(page.Tab, row.Action, page.Handle, row.Id);
        if (_closed) return;
        Working = Writing = false;
        if (reply.Str("status") == "listener") { Status = "listener"; return; }
        if (reply.Str("status") != "ok") { Status = "unconfirmed"; return; }
        await Load(page.Tab);
        if (!_closed && Status != "listener") Status = Displayed == null ? "savedFailed" : "saved";
    }
}
