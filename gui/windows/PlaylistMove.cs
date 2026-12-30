// The menu, preview and save all refer to the same complete playlist page.
using System;
using System.Collections.Generic;
using System.Globalization;
using System.Linq;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;

namespace OpenDeezer;

internal sealed class PlaylistMove
{
    private readonly string[] _ids;
    public string Id { get; }
    public List<Track> Rows { get; }
    public bool Repeated { get; }

    private PlaylistMove(string id, List<Track> rows)
    {
        Id = id;
        Rows = rows;
        _ids = rows.Select(t => t.Id).ToArray();
        Repeated = _ids.Distinct().Count() != rows.Count;
    }

    private static bool Valid(string id) => id.Length > 0 && id[0] != '0' && id.All(char.IsAsciiDigit) &&
        ulong.TryParse(id, NumberStyles.None, CultureInfo.InvariantCulture, out _);

    // Check the original wire rows too. The music table drops the kind field.
    public static PlaylistMove? Read(string id, string json, List<Track> rows)
    {
        if (!Valid(id) || rows.Count < 2) return null;
        try
        {
            using var doc = JsonDocument.Parse(json);
            var obj = doc.RootElement;
            if (obj.ValueKind != JsonValueKind.Object || obj.TryGetProperty("error", out _) ||
                (obj.TryGetProperty("id", out _) && obj.Str("id") != id) ||
                !obj.TryGetProperty("tracks", out var tracks) || tracks.ValueKind != JsonValueKind.Array ||
                tracks.GetArrayLength() != rows.Count) return null;
            int i = 0;
            foreach (var item in tracks.EnumerateArray())
            {
                var song = rows[i++];
                if (song.IsEpisode || !Valid(song.Id) || item.Str("id") != song.Id ||
                    (item.TryGetProperty("kind", out var kind) &&
                     (kind.ValueKind != JsonValueKind.String || kind.GetString() != ""))) return null;
            }
            return new PlaylistMove(id, rows);
        }
        catch (JsonException) { return null; }
    }

    public bool Matches(List<Track> rows, int count) => ReferenceEquals(rows, Rows) &&
        count == _ids.Length && rows.Count == count && rows.Select(t => t.Id).SequenceEqual(_ids);

    public int[] Preview(int from, int to)
    {
        if (Repeated || (uint)from >= _ids.Length || (uint)to >= _ids.Length)
            throw new ArgumentOutOfRangeException();
        var indices = Enumerable.Range(0, _ids.Length).ToList();
        indices.RemoveAt(from);
        indices.Insert(to, from);
        return indices.ToArray();
    }

    // One approval, one call. Reload only reads, even if the answer was lost.
    // A page and a message: the page has another order than the one that was saved.
    public (PlaylistMove? Page, string Message) Save(string listener, int from, int to,
        Func<bool> active, Func<string> owner, Func<string, string, string> send, Func<string, string> browse)
    {
        const string uncertain = "Move_Unconfirmed";
        if (listener == "" || from == to || Repeated || (uint)from >= _ids.Length || (uint)to >= _ids.Length)
            return (null, "Playlist_SelectionChanged");
        var expected = Preview(from, to).Select(i => _ids[i]).ToArray();
        var request = new JsonObject
        {
            ["action"] = "move", ["id"] = Id, ["from"] = from, ["to"] = to,
            ["tracks"] = new JsonArray(_ids.Select(id => (JsonNode?)JsonValue.Create(id)).ToArray())
        }.ToJsonString();
        string reply;
        try
        {
            if (!active() || owner() != listener || !active()) return (null, "Playlist_SelectionChanged");
            reply = send(listener, request);
        }
        catch { reply = ""; }

        try
        {
            if (!active() || owner() != listener || !active()) return (null, uncertain);
            string json = browse(Id);
            var page = Read(Id, json, Wire.ParseTracks(json));
            using var doc = JsonDocument.Parse(reply);
            var result = doc.RootElement;
            if (result.ValueKind != JsonValueKind.Object || result.TryGetProperty("error", out _))
                return (null, uncertain);
            string status = result.Str("status");
            if (status == "repeated") return (null, "Move_Repeated");
            if (status is "changed" or "readonly" or "limit") return (null, "Playlist_SelectionChanged");
            if (status == "differs" && page != null && result.TryGetProperty("order", out var there) &&
                there.ValueKind == JsonValueKind.Array &&
                there.EnumerateArray().Select(x => x.GetString()).SequenceEqual(page._ids))
                return (page, "Move_Differs");
            if (status != "ok" || result.Str("id") != Id ||
                !result.TryGetProperty("order", out var order) || order.ValueKind != JsonValueKind.Array ||
                !order.EnumerateArray().Select(x => x.GetString()).SequenceEqual(expected))
                return (null, uncertain);
            if (page == null) return (null, uncertain);
            if (!expected.SequenceEqual(page._ids)) return (null, "Move_Changed");
            return (page, "");
        }
        catch { return (null, uncertain); }
    }
}

public sealed partial class MainWindow
{
    private PlaylistMove? _movePage;
    private int _moveRows;

    private Playlist? MoveTarget() => _collectionKind == CollectionKind.Playlist && _listener != "" ?
        _playlists.Find(p => p.Id == _collectionId && p.CanEdit) : null;

    private void AddMoveAction(MenuFlyout menu, int index, Track song)
    {
        var page = _movePage;
        var target = MoveTarget();
        if (page == null || target == null || page.Id != target.Id || !page.Matches(_tracks, target.TrackCount) ||
            index < 0 || index >= _tracks.Count || !ReferenceEquals(_tracks[index], song)) return;
        int rows = _moveRows, view = _browseGen, profile = _profileVersion;
        string listener = _listener;
        var item = new MenuFlyoutItem { Text = Loc.S("Move_Action") };
        item.Click += async (_, _) =>
        {
            bool Current() => rows == _moveRows && view == _browseGen && profile == _profileVersion &&
                listener == _listener && _movePage == page && ReferenceEquals(_nav.Content, _tracksPage) &&
                page.Id == _collectionId && page.Matches(_tracks, MoveTarget()?.TrackCount ?? 0);
            if (!Current() || _playlistDialog != null) return;
            if (page.Repeated)
            {
                await ShowMessage(Loc.S("Move_Title"), Loc.S("Move_Repeated"));
                return;
            }
            await ShowSongMove(page, target, index, listener, Current);
        };
        menu.Items.Add(item);
    }

    private async Task ShowSongMove(PlaylistMove page, Playlist target, int from, string listener, Func<bool> current)
    {
        string Label(int i)
        {
            var track = page.Rows[i];
            return string.IsNullOrEmpty(track.ArtistLine) ? track.Name : track.Name + " — " + track.ArtistLine;
        }
        var picker = new ComboBox
        {
            Header = Loc.S("Move_Position"), HorizontalAlignment = HorizontalAlignment.Stretch,
            ItemsSource = Enumerable.Range(1, page.Rows.Count).Select(n => n.ToString(CultureInfo.CurrentCulture)).ToArray(),
            SelectedIndex = from
        };
        var preview = new ListView { SelectionMode = ListViewSelectionMode.None, MaxHeight = 240 };
        AutomationProperties.SetName(preview, Loc.S("Move_Preview"));
        var message = new TextBlock { TextWrapping = TextWrapping.Wrap, Visibility = Visibility.Collapsed };
        AutomationProperties.SetLiveSetting(message, Microsoft.UI.Xaml.Automation.Peers.AutomationLiveSetting.Polite);
        var body = new StackPanel { Spacing = 10 };
        body.Children.Add(new TextBlock { Text = target.Name + " · " + Label(from), TextWrapping = TextWrapping.Wrap, MaxLines = 2,
            TextTrimming = TextTrimming.CharacterEllipsis });
        body.Children.Add(picker);
        body.Children.Add(preview);
        body.Children.Add(message);
        var dialog = new ContentDialog
        {
            XamlRoot = Content.XamlRoot, Title = Loc.S("Move_Title"), Content = body,
            PrimaryButtonText = Loc.S("Btn_Save"), CloseButtonText = Loc.S("Btn_Cancel"),
            IsPrimaryButtonEnabled = false
        };
        _playlistDialog = dialog;
        bool saving = false, consumed = false;
        int shown = from, reloadRows = -1, view = _browseGen, version = _profileVersion;
        void Preview()
        {
            int to = picker.SelectedIndex;
            if (consumed) return;
            dialog.IsPrimaryButtonEnabled = false;
            if (to < 0 || to >= page.Rows.Count) return;
            shown = to;
            var order = page.Preview(from, to);
            var lines = new string[order.Length];
            for (int i = 0; i < order.Length; i++)
                lines[i] = Loc.Format("Move_Row", i + 1, Label(order[i]));
            preview.ItemsSource = lines;
            preview.ScrollIntoView(lines[to]);
            dialog.IsPrimaryButtonEnabled = from != to;
        }
        picker.SelectionChanged += (_, _) => Preview();
        dialog.Opened += (_, _) => Preview();
        dialog.Closing += (_, e) => { if (saving && _playlistDialog == dialog) e.Cancel = true; };
        dialog.PrimaryButtonClick += async (_, e) =>
        {
            e.Cancel = true;
            if (consumed || _playlistDialog != dialog) return;
            if (!current()) { dialog.Hide(); return; }
            int to = shown;
            if (to == from || picker.SelectedIndex != to) return;
            saving = consumed = true;
            picker.IsEnabled = dialog.IsPrimaryButtonEnabled = false;
            message.Visibility = Visibility.Visible;
            message.Text = Loc.S("Playlist_Saving");
            using var approval = new CancellationTokenSource();
            _moveApproval = approval;
            var result = await Task.Run(() => page.Save(listener, from, to,
                // Navigation can advance while Go is resolving the owner, before new rows arrive.
                () => !approval.IsCancellationRequested && view == Volatile.Read(ref _browseGen) &&
                    version == Volatile.Read(ref _profileVersion),
                () => DeezerCore.TakeJson(DeezerCore.DZListenerKey()), SendPlaylist,
                id => DeezerCore.TakeJson(DeezerCore.DZPlaylistTracksJSON(id))));
            if (_moveApproval == approval) _moveApproval = null;
            saving = false;
            if (_playlistDialog != dialog) return;
            if (!current())
            {
                ReadAgain(page.Id);
                dialog.Hide();
                return;
            }
            _movePage = result.Page;
            if (result.Page != null)
            {
                _tracks = result.Page.Rows;
                _artGen++;
                FillTrackList(_trackList, _tracks);
                _trackList.ScrollIntoView(_trackList.Items[Math.Min(to, _tracks.Count - 1)]);
                if (result.Message == "") { dialog.Hide(); return; }
                message.Text = Loc.S(result.Message);
                picker.Visibility = preview.Visibility = Visibility.Collapsed;
                dialog.PrimaryButtonText = "";
                dialog.CloseButtonText = Loc.S("Btn_Close");
                return;
            }

            // Retire old menus and the draft. Reload is a separate read.
            FillTrackList(_trackList, _tracks);
            reloadRows = _moveRows;
            message.Text = Loc.S(result.Message);
            picker.Visibility = preview.Visibility = Visibility.Collapsed;
            dialog.PrimaryButtonText = "";
            dialog.CloseButtonText = Loc.S("Btn_Close");
            dialog.SecondaryButtonText = Loc.S("Playlist_Reload");
        };
        ContentDialogResult choice;
        try { choice = await ShowDialog(dialog); }
        finally
        {
            if (_playlistDialog == dialog)
            {
                _moveApproval?.Cancel();
                _moveApproval = null;
                _playlistDialog = null;
            }
        }
        if (choice == ContentDialogResult.Secondary && reloadRows == _moveRows && version == _profileVersion &&
            view == _browseGen && _listener == listener &&
            _collectionId == page.Id && ReferenceEquals(_nav.Content, _tracksPage))
        {
            ClearPage(_tracksPage);
            _load();
        }
    }

    private CancellationTokenSource? _moveApproval;
}
