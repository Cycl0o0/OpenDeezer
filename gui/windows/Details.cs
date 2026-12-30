// What is known about an album and a song: the line under an album's title, an artist's
// releases by type, and "Go to Artist", "Go to Album" and "Song Details" in the menu of a song.

using System;
using System.Collections.Generic;
using System.Linq;
using System.Text.Json;
using System.Threading.Tasks;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;

namespace OpenDeezer;

public sealed partial class MainWindow
{
    private static Task<JsonElement> Ask(Func<string, IntPtr> call, string id) => Task.Run(() => Answer(call, id));

    // The engine's answer; an empty one, where every field reads as missing, if it failed.
    private static JsonElement Answer(Func<string, IntPtr> call, string id)
    {
        try
        {
            using var doc = JsonDocument.Parse(DeezerCore.TakeJson(call(id)));
            return doc.RootElement.TryGetProperty("error", out _) ? default : doc.RootElement.Clone();
        }
        catch { return default; }
    }

    private static IEnumerable<JsonElement> Each(JsonElement o, string list)
    {
        var all = o.Arr(list);
        return all.ValueKind == JsonValueKind.Array ? all.EnumerateArray() : Enumerable.Empty<JsonElement>();
    }

    private static string Join(JsonElement o, string list) =>
        string.Join(", ", Each(o, list).Where(v => v.ValueKind == JsonValueKind.String).Select(v => v.GetString()));

    // ---- under the title of an album -----------------------------------------
    private TextBlock _albumLine = null!;
    private string _albumLineId = ""; // the album it is about

    /// The top of _tracksPage.
    private UIElement AboveTracks(UIElement actions)
    {
        _albumLine = new TextBlock { Style = Themed("SecondaryText"), TextWrapping = TextWrapping.Wrap, Visibility = Visibility.Collapsed };
        var top = new StackPanel { Spacing = 8 };
        top.Children.Add(_albumLine);
        top.Children.Add(actions);
        _tracksFailed = FailedRow(() => { ClearPage(_tracksPage); _load(); });
        top.Children.Add(_tracksFailed);
        return top;
    }

    /// "EP · March 7, 2001 · 8 tracks · 32 min · Electro, Pop · Source Records"; "" hides it.
    private async void ShowAlbumLine(string id)
    {
        _albumLine.Visibility = Shown(id != "");
        if (id != _albumLineId) _albumLine.Text = " "; // keeps its place, so that the songs do not move later
        _albumLineId = id;
        if (id == "") return;
        var o = await Ask(DeezerCore.DZAlbumDetailsJSON, id);
        if (id != _albumLineId || o.Str("id") == "") return;

        var facts = new List<string> { Loc.S("Release_" + ReleaseType(o)), Loc.Date(o.Str("releaseDate")) };
        if (o.Num("trackCount") is > 0 and var n) facts.Add(Loc.Plural("Tracks", n));
        long min = o.Num("durationMs") / 60000;
        if (min > 0) facts.Add(min < 60 ? Loc.Format("Length_Minutes", min) : Loc.Format("Length_HoursMinutes", min / 60, min % 60));
        facts.Add(Join(o, "genres"));
        facts.Add(o.Str("label"));
        _albumLine.Text = string.Join(" · ", facts.Where(f => f != ""));
    }

    // ---- the releases of an artist -------------------------------------------
    private SelectorBar _releaseBar = null!;
    private List<Album> _releases = new(); // of every type; _artistAlbums has those on screen
    private string _releaseType = "album"; // ... which are of this one
    private bool _releasesPending;         // only the few albums of the profile are known yet
    private Queue<(Image, string)> _releaseCovers = new();

    private static string ReleaseType(JsonElement o) => o.Str("type") is "ep" or "single" or "compile" ? o.Str("type") : "album";

    /// The heading of the artist page's albums.
    private UIElement BuildReleaseBar()
    {
        _releaseBar = new SelectorBar { Margin = new Thickness(0, 12, 0, 2) };
        foreach (var (type, name) in new[] { ("album", "Section_Albums"), ("ep", "Section_EPs"), ("single", "Section_Singles"), ("compile", "Section_Compilations") })
            _releaseBar.Items.Add(new SelectorBarItem { Tag = type, Text = Loc.S(name) });
        _releaseBar.SelectionChanged += (bar, _) =>
        {
            if (bar.SelectedItem?.Tag is not string type || type == _releaseType) return;
            _releaseType = type;
            FillArtistAlbums();
        };
        return _releaseBar;
    }

    /// Offers the types there are, open at `type` if it is one of them.
    private void ShowReleases(List<Album> releases, string type)
    {
        _releases = releases;
        foreach (var item in _releaseBar.Items) item.Visibility = Shown(releases.Exists(a => a.Type == (string)item.Tag));
        var offered = _releaseBar.Items.Where(i => i.Visibility == Visibility.Visible).ToList();
        var open = offered.Find(i => (string)i.Tag == type) ?? offered.FirstOrDefault();
        _releaseType = open?.Tag as string ?? "album";
        _releaseBar.SelectedItem = open;
        _releaseBar.Visibility = Shown(open != null);
        FillArtistAlbums();
    }

    /// They replace the albums of the profile, which stay without an answer.
    private async void LoadReleases(string artistId)
    {
        _releasesPending = true;
        string artist = _artistHeader.Text;
        int profile = _profileVersion;
        var o = await Ask(DeezerCore.DZDiscographyJSON, artistId);
        if (_artistId != artistId || profile != _profileVersion) return; // another artist is shown by now
        var all = Each(o, "releases").Select(r => new Album
        {
            Id = r.Str("id"),
            Name = r.Str("name"),
            ArtistLine = artist,
            ArtworkUrl = r.Str("artworkUrl"),
            Type = ReleaseType(r),
            Year = r.Str("releaseDate").Split('-')[0],
        }).ToList();
        if (all.Count == 0) return;
        _releasesPending = false;
        ShowReleases(all, _releaseType);
    }

    private void FillArtistAlbums()
    {
        _artistAlbums = _releases.FindAll(a => a.Type == _releaseType);
        _artistAlbumsGrid.Items.Clear();
        _releaseCovers = new();
        for (int i = 0; i < _artistAlbums.Count; i++)
        {
            var a = _artistAlbums[i];
            var tile = (StackPanel)MakeTile(a.Name, a.Year != "" ? a.Year : a.ArtistLine, "", i);
            if (a.ArtworkUrl != "") _releaseCovers.Enqueue(((Image)tile.Children[0], a.ArtworkUrl));
            AttachCopy(tile, "album", a.Id);
            _artistAlbumsGrid.Items.Add(tile);
        }
        var covers = _releaseCovers;
        int gen = _artGen;
        LoadCovers(covers, () => ReferenceEquals(covers, _releaseCovers) && gen == _artGen);
    }

    // Six at a time, for as long as they are wanted: there can be hundreds of singles, and all
    // at once their covers would keep a song that is asked for meanwhile waiting.
    private void LoadCovers(Queue<(Image, string)> covers, Func<bool> wanted)
    {
        for (int i = 0; i < 6; i++) LoadNext();
        async void LoadNext()
        {
            while (wanted() && covers.TryDequeue(out var c))
            {
                int gen = _artGen;
                await LoadArt(c.Item1, c.Item2, gen, false);
                if (gen != _artGen) covers.Enqueue(c); // LoadArt drops what comes after another page was filled
            }
        }
    }

    // ---- from the menu of a song ---------------------------------------------
    private void AddDetailItems(MenuFlyout menu, Track t, bool toAlbum)
    {
        if (t.ArtistId is not ("" or "0")) Add("Menu_GoToArtist", () => OpenArtist(t.ArtistId));
        if (toAlbum) Add("Menu_GoToAlbum", () => GoToAlbum(t.Id));
        Add("Menu_SongDetails", () => ShowSongDetails(t.Id, t.Name));
        void Add(string text, Action run)
        {
            var item = new MenuFlyoutItem { Text = Loc.S(text) };
            item.Click += (_, _) =>
            {
                _queueFlyout?.Hide(); // the page would open behind Up Next
                run();
            };
            menu.Items.Add(item);
        }
    }

    /// The same for the song that is playing. The bar's own menu has its artist already.
    private void AddNowPlayingItems(MenuFlyout menu, bool toArtist)
    {
        if (toArtist)
        {
            var artist = new MenuFlyoutItem { Text = Loc.S("Menu_GoToArtist") };
            artist.Click += (_, _) => OpenArtist(CurrentArtistId());
            menu.Items.Add(artist);
            menu.Opening += (_, _) => artist.IsEnabled = !_nowIsEpisode && CurrentArtistId() is not ("" or "0");
        }
        var album = new MenuFlyoutItem { Text = Loc.S("Menu_GoToAlbum") };
        album.Click += (_, _) => GoToAlbum(CurrentTrackId());
        var details = new MenuFlyoutItem { Text = Loc.S("Menu_SongDetails") };
        details.Click += (_, _) => ShowSongDetails(CurrentTrackId(), _nowTitle.Text);
        menu.Items.Add(album);
        menu.Items.Add(details);
        // "Add to playlist" is off for the same ones: episodes have no album
        menu.Opening += (_, _) => album.IsEnabled = details.IsEnabled = _addBtn.IsEnabled && CurrentTrackId() != "";
    }

    private int _albumAsked;

    // Songs in lists do not say which album they are on. Who goes elsewhere before the
    // answer stays there.
    private async void GoToAlbum(string trackId)
    {
        var from = (++_albumAsked, _browseGen, _back.Count);
        var o = await Ask(DeezerCore.DZTrackDetailsJSON, trackId);
        if (from != (_albumAsked, _browseGen, _back.Count)) return;
        if (o.Str("albumId") == "") ShowOfflineInfo(false, Loc.S("Album_OpenFail"), "");
        else OpenAlbumOf(o);
    }

    private void OpenAlbumOf(JsonElement song)
    {
        string id = song.Str("albumId");
        if (ReferenceEquals(_nav.Content, _tracksPage) && _collectionKind == CollectionKind.Album && _collectionId == id) return; // already there
        OpenAlbum(new Album { Id = id, Name = song.Str("albumName") });
    }

    // ---- a song --------------------------------------------------------------
    private async void ShowSongDetails(string id, string name)
    {
        var form = new Grid { ColumnSpacing = 16, RowSpacing = 8, MinWidth = 320 };
        form.ColumnDefinitions.Add(ColAuto());
        form.ColumnDefinitions.Add(ColStar());
        var state = new TextBlock { Text = Loc.S("Status_Loading") };
        Grid.SetColumnSpan(state, 2);
        form.Children.Add(state);
        var dlg = new ContentDialog
        {
            XamlRoot = Content.XamlRoot,
            Title = name,
            Content = new ScrollViewer { Content = form },
            CloseButtonText = Loc.S("Btn_Close"),
        };
        _ = ShowDialog(dlg);

        var o = await Ask(DeezerCore.DZTrackDetailsJSON, id);
        if (o.Str("id") == "") { state.Text = Loc.S("Details_LoadFail"); return; }
        form.Children.Remove(state);

        void Row(string label, FrameworkElement value)
        {
            int row = form.RowDefinitions.Count;
            form.RowDefinitions.Add(RowAuto());
            var l = new TextBlock { Text = label, Style = Themed("SecondaryText") };
            Grid.SetRow(l, row); form.Children.Add(l);
            Grid.SetRow(value, row); Grid.SetColumn(value, 1); form.Children.Add(value);
            AutomationProperties.SetLabeledBy(value, l);
        }
        void Text(string label, string value) =>
            Row(label, new TextBlock { Text = value, TextWrapping = TextWrapping.Wrap, IsTextSelectionEnabled = true });
        void Link(string label, string value, Action open)
        {
            var link = new HyperlinkButton { Content = new TextBlock { Text = value, TextWrapping = TextWrapping.Wrap }, Padding = new Thickness(0) };
            AutomationProperties.SetName(link, value);
            link.Click += (_, _) => { dlg.Hide(); open(); };
            Row(label, link);
        }

        if (o.Str("albumId") != "") Link(Loc.S("Details_Album"), o.Str("albumName"), () => OpenAlbumOf(o));
        foreach (var artist in Each(o, "artists"))
            if (artist.Str("id") is not ("" or "0") and var artistId)
                Link(Loc.S("Nav_Artist"), artist.Str("name"), () => OpenArtist(artistId));
        if (o.Str("releaseDate") != "") Text(Loc.S("Details_ReleaseDate"), Loc.Date(o.Str("releaseDate")));
        long track = o.Num("trackNumber"), disc = o.Num("discNumber");
        if (track > 0) Text(Loc.S("Details_TrackNumber"), disc > 1 ? $"{disc}-{track}" : $"{track}");
        foreach (var credit in Each(o, "credits"))
        {
            string role = credit.Str("role"), key = "Role_" + role, label = Loc.S(key);
            Text(label == key ? role : label, Join(credit, "names"));
        }
    }
}
