// Search: results while typing, one type at a time, and the last searches under the empty
// field.

using System;
using System.Collections.Generic;
using System.Linq;
using System.Text.Json;
using System.Threading.Tasks;
using Microsoft.UI.Dispatching;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Windows.System;
using DispatcherQueueTimer = Microsoft.UI.Dispatching.DispatcherQueueTimer;

namespace OpenDeezer;

public sealed partial class MainWindow
{
    // The engine's name for each type, its list in an answer, and its title.
    private static readonly (string Kind, string List, string Title)[] SearchKinds =
    {
        ("track", "tracks", "Search_TracksHeader"), ("album", "albums", "Section_Albums"), ("artist", "artists", "Section_Artists"),
        ("playlist", "playlists", "Section_Playlists"), ("podcast", "podcasts", "Nav_Podcasts"),
    };

    private SelectorBar _searchBar = null!;
    private StackPanel _searchFailed = null!;
    private TextBlock _searchNothing = null!;
    private Button _searchMore = null!;
    private Grid _recentSearches = null!;
    private ListView _recentSearchList = null!;
    private DispatcherQueueTimer _searchPause = null!; // runs from the last letter to the search
    private int _searchGen;            // drops answers to older text
    private string _searched = "";     // what the results are for
    private bool _searchError;
    private int _searchKind;           // the type on screen
    private readonly List<JsonElement>[] _found = { new(), new(), new(), new(), new() }; // by type; the songs are in _searchTracks
    private readonly HashSet<string> _foundIds = new();       // "album12"
    private readonly Dictionary<string, int> _searchNext = new(); // where a type goes on
    private Queue<(Image, string)> _searchCovers = new();

    private void BuildSearchPage()
    {
        _searchPause = DispatcherQueue.CreateTimer(); // a search is five requests, and Deezer allows 50 in 5 s
        _searchPause.Interval = TimeSpan.FromMilliseconds(300);
        _searchPause.IsRepeating = false;
        _searchPause.Tick += (_, _) => RunSearch();

        _searchBox = new TextBox { PlaceholderText = Loc.S("Search_Placeholder") };
        _searchBox.KeyDown += (_, e) => { if (e.Key == VirtualKey.Enter) SearchNow(); };
        _searchBox.TextChanged += (_, _) =>
        {
            _searchGen++;
            _searchPause.Stop();
            if (_searchBox.Text.Trim() == "") ShowSearch();
            else if (!DeezerCore.LooksLikeLink(_searchBox.Text)) _searchPause.Start(); // Return opens a link
        };
        var go = new Button { Content = Loc.S("Nav_Search") };
        go.Click += (_, _) => SearchNow();
        var query = new Grid { ColumnSpacing = 8 };
        query.ColumnDefinitions.Add(ColStar());
        query.ColumnDefinitions.Add(ColAuto());
        query.Children.Add(_searchBox);
        Grid.SetColumn(go, 1); query.Children.Add(go);

        _searchFailed = FailedRow(RunSearch, "Results_LoadFail");
        _searchNothing = new TextBlock { Text = Loc.S("Search_Nothing") };
        _searchBar = new SelectorBar();
        for (int i = 0; i < SearchKinds.Length; i++) _searchBar.Items.Add(new SelectorBarItem { Tag = i, Text = Loc.S(SearchKinds[i].Title) });
        _searchBar.SelectionChanged += (bar, _) =>
        {
            if (bar.SelectedItem?.Tag is not int kind || kind == _searchKind) return;
            _searchKind = kind;
            FillFound(0);
            ShowSearch();
        };
        var top = new StackPanel { Spacing = 8, Children = { query, _searchFailed, _searchNothing, _searchBar } };

        _searchTrackList = new ListView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _searchTrackList.ItemClick += (_, e) => { int i = TagIndex(e.ClickedItem); if (i >= 0) { KeepSearch(); PlayFrom(_searchTracks, i); } };
        _searchGrid = new GridView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _searchGrid.ItemClick += (_, e) => { int i = TagIndex(e.ClickedItem); if (i >= 0 && i < _found[_searchKind].Count) { KeepSearch(); OpenFound(_found[_searchKind][i]); } };
        _searchMore = new Button { Content = Loc.S("Search_More") };
        _searchMore.Click += (_, _) => SearchOn();

        var title = new TextBlock { Text = Loc.S("Search_Recent"), FontWeight = FontWeights.SemiBold, VerticalAlignment = VerticalAlignment.Center };
        var clear = new Button { Content = Loc.S("Search_ClearRecent") };
        clear.Click += async (_, _) =>
        {
            _searchBox.Focus(FocusState.Programmatic); // the button goes
            string listener = _listener;
            await Task.Run(() => DeezerCore.DZRecentSearchesClearFor(listener));
            ShowSearch();
        };
        _recentSearchList = new ListView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        AutomationProperties.SetName(_recentSearchList, title.Text);
        _recentSearchList.ItemClick += (_, e) =>
        {
            _searchBox.Text = e.ClickedItem as string ?? ""; // which searches
            _searchBox.Focus(FocusState.Programmatic);
        };
        _recentSearches = new Grid { RowSpacing = 8 };
        _recentSearches.RowDefinitions.Add(RowAuto());
        _recentSearches.RowDefinitions.Add(RowStar());
        _recentSearches.ColumnDefinitions.Add(ColStar());
        _recentSearches.ColumnDefinitions.Add(ColAuto());
        _recentSearches.Children.Add(title);
        Grid.SetColumn(clear, 1); _recentSearches.Children.Add(clear);
        Grid.SetRow(_recentSearchList, 1); Grid.SetColumnSpan(_recentSearchList, 2); _recentSearches.Children.Add(_recentSearchList);

        var page = new Grid { Padding = new Thickness(4), RowSpacing = 8 };
        page.RowDefinitions.Add(RowAuto());
        page.RowDefinitions.Add(RowStar());
        page.RowDefinitions.Add(RowAuto());
        page.Children.Add(top);
        foreach (var body in new FrameworkElement[] { _searchTrackList, _searchGrid, _recentSearches })
        {
            Grid.SetRow(body, 1); page.Children.Add(body);
        }
        Grid.SetRow(_searchMore, 2); page.Children.Add(_searchMore);
        _searchPage = page;
        ShowSearch();
    }

    /// The part of the page that the text in the field and the last answer ask for.
    private async void ShowSearch()
    {
        bool none = _searchBox.Text.Trim() == "";
        if (none) _searched = "";
        bool answered = _searched != "", found = answered && !_searchError && _foundIds.Count > 0;
        _searchFailed.Visibility = Shown(answered && _searchError);
        _searchNothing.Visibility = Shown(answered && !_searchError && !found);
        _searchBar.Visibility = Shown(found);
        _searchTrackList.Visibility = Shown(found && _searchKind == 0);
        _searchGrid.Visibility = Shown(found && _searchKind != 0);
        _searchMore.Visibility = Shown(found && _searchNext.ContainsKey(SearchKinds[_searchKind].Kind));
        if (!none) { _recentSearches.Visibility = Visibility.Collapsed; return; }

        int gen = _searchGen;
        var recent = _loggedIn ? await Ask(DeezerCore.DZRecentSearchesForJSON, _listener) : default;
        if (gen != _searchGen) return; // something was typed meanwhile
        _recentSearchList.Items.Clear();
        foreach (var q in Each(recent, "searches")) if (q.ValueKind == JsonValueKind.String) _recentSearchList.Items.Add(q.GetString());
        _recentSearches.Visibility = Shown(_recentSearchList.Items.Count > 0);
    }

    /// Nothing of the listener before.
    private void ClearSearch()
    {
        _searchGen++;
        _searchPause.Stop();
        _searchBox.Text = "";
        _searchTracks = new();
        foreach (var found in _found) found.Clear();
        _foundIds.Clear();
        _searchNext.Clear();
        FillFound(0);
        _recentSearchList.Items.Clear();
        ShowSearch();
    }

    /// Return and the button.
    private void SearchNow()
    {
        string q = _searchBox.Text.Trim();
        if (DeezerCore.LooksLikeLink(q)) { OpenLink(q); return; }
        KeepSearch();
        if (_searchBox.Text.Trim() != _searched || _searchError) RunSearch();
    }

    /// Return, or opening a result: this is what one was looking for.
    private void KeepSearch()
    {
        string q = _searchBox.Text.Trim();
        string listener = _listener;
        if (q != "" && !DeezerCore.LooksLikeLink(q)) _ = Task.Run(() => DeezerCore.DZRecentSearchAddFor(listener, q));
    }

    private int _linkAsked;

    /// Opens a Deezer link over the results. Other text in the field, or another page, drops
    /// the answer.
    private async void OpenLink(string link)
    {
        if (!_loggedIn) return;
        var from = (++_linkAsked, _browseGen, _back.Count);
        bool Dropped() => from != (_linkAsked, _browseGen, _back.Count) || _searchBox.Text.Trim() != link;
        var o = await Ask(DeezerCore.DZResolveLinkJSON, link);
        string kind = o.Str("kind"), id = o.Str("id");
        // The link has no name, and the page or the player bar needs one.
        var about = id == "" ? default : kind switch
        {
            "track" => await Ask(DeezerCore.DZTrackDetailsJSON, id),
            "album" => await Ask(DeezerCore.DZAlbumDetailsJSON, id),
            "playlist" => await Ask(DeezerCore.DZPlaylistInfoJSON, id),
            "show" or "podcast" => await Ask(DeezerCore.DZPodcastEpisodesJSON, id),
            _ => default,
        };
        if (Dropped()) return;
        if (kind == "playlist" && about.ValueKind == JsonValueKind.Object) about.TryGetProperty("playlist", out about);
        string name = about.Str("name");
        switch (id == "" ? "" : kind)
        {
            case "track":
                var song = Wire.TrackFromObj(about);
                song.Id = id;
                PlayFrom(new List<Track> { song }, 0);
                break;
            case "episode": PlayFrom(new List<Track> { new Track { Id = id, IsEpisode = true } }, 0); break;
            case "album": OpenAlbum(new Album { Id = id, Name = name }); break;
            case "playlist": OpenPlaylist(new Playlist { Id = id, Name = name }); break;
            case "artist": OpenArtist(id); break;
            case "show" or "podcast": OpenPodcast(new Podcast { Id = id, Name = Each(about, "episodes").FirstOrDefault().Str("podcastName") }); break;
            default: ShowOfflineInfo(false, Loc.S("Link_OpenFailed"), ""); break;
        }
    }

    /// The results on screen stay until the new ones are here.
    private async void RunSearch()
    {
        _searchPause.Stop();
        string q = _searchBox.Text.Trim();
        if (!_loggedIn || q == "") return;
        int gen = ++_searchGen;
        if (_library == null) EnsureLibrary(); // the menus of the results say what is saved
        var o = await Ask(DeezerCore.DZSearchJSON, q);
        if (gen != _searchGen) return; // the text has changed since
        _searchGen++; // more of the results that go now may still be on its way
        _searched = q;
        _searchError = o.ValueKind != JsonValueKind.Object;
        _searchTracks = new();
        _foundIds.Clear();
        _searchNext.Clear();
        for (int i = 0; i < SearchKinds.Length; i++)
        {
            _found[i].Clear();
            AddFound(i, o);
            _searchBar.Items[i].Visibility = Shown(FoundCount(i) > 0);
        }
        // the type one was looking at, else the first there is
        if (FoundCount(_searchKind) == 0) _searchKind = Enumerable.Range(0, SearchKinds.Length).FirstOrDefault(i => FoundCount(i) > 0);
        _searchBar.SelectedItem = _searchBar.Items[_searchKind];
        FillTrackList(_searchTrackList, _searchTracks);
        FillFound(0);
        ShowSearch();
    }

    private int FoundCount(int kind) => kind == 0 ? _searchTracks.Count : _found[kind].Count;

    /// Keeps the results of one type, each once: Deezer's pages overlap.
    private void AddFound(int kind, JsonElement answer)
    {
        var (name, list, _) = SearchKinds[kind];
        if (kind == 0) _searchTracks.AddRange(Wire.ParseTracks(answer.ValueKind == JsonValueKind.Object ? answer.GetRawText() : "").Where(t => _foundIds.Add(name + t.Id)));
        else _found[kind].AddRange(Each(answer, list).Where(o => _foundIds.Add(name + o.Str("id"))));
        _searchNext.Remove(name);
        if (answer.ValueKind == JsonValueKind.Object && answer.TryGetProperty("next", out var next) && next.Num(name) is > 0 and var index) _searchNext[name] = (int)index;
    }

    /// Tiles for the type on screen, from the given one on.
    private void FillFound(int from)
    {
        if (from == 0) { _searchGrid.Items.Clear(); _searchCovers = new(); }
        var covers = _searchCovers;
        for (int i = from; i < _found[_searchKind].Count; i++)
        {
            var o = _found[_searchKind][i];
            string line = SearchKinds[_searchKind].Kind switch
            {
                "album" => FirstArtist(o),
                "artist" => Wire.FansText(o.Num("nbFans")),
                "playlist" => o.Str("owner"),
                _ => o.Num("episodeCount") is > 0 and var n ? Loc.Plural("Episodes", n) : "",
            };
            var tile = (StackPanel)MakeTile(o.Str("name"), line, "", i);
            if (o.Str("artworkUrl") != "") covers.Enqueue(((Image)tile.Children[0], o.Str("artworkUrl")));
            string kind = SearchKinds[_searchKind].Kind, id = o.Str("id");
            if (kind == "podcast") AttachCopy(tile, "show", id);
            else LibraryTile(tile, kind, id, kind == "playlist" ? Wire.PlaylistFromObj(o) : null);
            _searchGrid.Items.Add(tile);
        }
        LoadCovers(covers, () => ReferenceEquals(covers, _searchCovers));
    }

    private async void SearchOn()
    {
        int gen = _searchGen, kind = _searchKind;
        string name = SearchKinds[kind].Kind;
        if (!_searchNext.TryGetValue(name, out int index)) return;
        _searchMore.IsEnabled = false;
        var o = await Ask(q => DeezerCore.DZSearchMoreJSON(q, name, index), _searched);
        _searchMore.IsEnabled = true;
        if (gen != _searchGen) return;
        if (o.ValueKind != JsonValueKind.Object) { ShowOfflineInfo(false, Loc.S("Results_LoadFail"), ""); return; }
        int from = FoundCount(kind);
        AddFound(kind, o);
        if (kind == 0) for (int i = from; i < _searchTracks.Count; i++) _searchTrackList.Items.Add(MakeTrackRow(_searchTrackList, _searchTracks[i], i));
        else if (kind == _searchKind) FillFound(from);
        ShowSearch();
        if (FoundCount(kind) == from) SearchOn(); // a page can bring only what is there already
    }

    private void OpenFound(JsonElement o)
    {
        string id = o.Str("id"), name = o.Str("name"), art = o.Str("artworkUrl");
        switch (SearchKinds[_searchKind].Kind)
        {
            case "album": OpenAlbum(new Album { Id = id, Name = name, ArtistLine = FirstArtist(o), ArtworkUrl = art }); break;
            case "artist": OpenArtist(id); break;
            case "playlist": OpenPlaylist(Wire.PlaylistFromObj(o)); break;
            case "podcast": OpenPodcast(new Podcast { Id = id, Name = name, ArtworkUrl = art }); break;
        }
    }
}
