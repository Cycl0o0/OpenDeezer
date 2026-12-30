// Explore: albums picked by Deezer, genres and radios. A genre opens the page of the
// charts, a radio plays like the one of a song.

using System;
using System.Collections.Generic;
using System.Linq;
using System.Text.Json;
using System.Threading.Tasks;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;

namespace OpenDeezer;

public sealed partial class MainWindow
{
    private Grid _explorePage = null!;
    private SelectorBar _exploreBar = null!;
    private GridView _exploreGrid = null!;
    private UIElement _exploreFailed = null!;
    private JsonElement _explore;            // the answer the page shows
    private string _exploreList = "";        // ... and which list of it
    private List<JsonElement> _exploreTiles = new();
    private Queue<(Image, string)> _exploreCovers = new();

    private void BuildExplorePage()
    {
        _exploreFailed = FailedRow(LoadExplore);
        _exploreBar = new SelectorBar();
        foreach (var (list, name) in new[] { ("albums", "Explore_Picked"), ("genres", "Explore_Genres"), ("stations", "Explore_Radios") })
            _exploreBar.Items.Add(new SelectorBarItem { Tag = list, Text = Loc.S(name), Visibility = Visibility.Collapsed });
        _exploreBar.SelectionChanged += (bar, _) => { if (bar.SelectedItem?.Tag is string list && list != _exploreList) FillExplore(list); };
        _exploreGrid = new GridView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _exploreGrid.ItemClick += OnExploreClick;

        var top = new StackPanel { Children = { _exploreFailed, _exploreBar } };
        _explorePage = new Grid { RowSpacing = 8, Padding = new Thickness(4) };
        _explorePage.RowDefinitions.Add(RowAuto());
        _explorePage.RowDefinitions.Add(RowStar());
        _explorePage.Children.Add(top);
        Grid.SetRow(_exploreGrid, 1); _explorePage.Children.Add(_exploreGrid);
    }

    /// Over a page that got no answer.
    private static StackPanel FailedRow(Action retry, string text = "Load_Failed")
    {
        var again = new HyperlinkButton { Content = Loc.S("Action_Retry") };
        again.Click += (_, _) => retry();
        var label = new TextBlock { Text = Loc.S(text), VerticalAlignment = VerticalAlignment.Center };
        return new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8, Visibility = Visibility.Collapsed, Children = { label, again } };
    }

    private async void LoadExplore()
    {
        if (!_loggedIn) return;
        int profile = _profileVersion;
        var o = await Ask(DeezerCore.DZExploreJSON, Loc.Language);
        if (profile != _profileVersion) return;
        bool failed = o.ValueKind != JsonValueKind.Object, empty = _explore.ValueKind != JsonValueKind.Object;
        _exploreFailed.Visibility = Shown(failed && empty);
        if (failed || (!empty && o.GetRawText() == _explore.GetRawText())) return; // what is there stays
        _explore = o;
        foreach (var item in _exploreBar.Items) item.Visibility = Shown(Each(o, (string)item.Tag).Any());
        var open = _exploreBar.Items.FirstOrDefault(i => i.Visibility == Visibility.Visible && (string)i.Tag == _exploreList)
            ?? _exploreBar.Items.FirstOrDefault(i => i.Visibility == Visibility.Visible);
        FillExplore(open?.Tag as string ?? "");
        _exploreBar.SelectedItem = open;
    }

    /// Nothing of the listener before, here and on the page of the charts.
    private void ClearExplore()
    {
        _explore = default;
        _exploreFailed.Visibility = Visibility.Collapsed;
        foreach (var item in _exploreBar.Items) item.Visibility = Visibility.Collapsed;
        FillExplore("");
        _chartsGenre = "";
        _chartsPending = false;
        _chartsFailed.Visibility = Visibility.Collapsed;
        FillCharts("");
    }

    private void FillExplore(string list)
    {
        _exploreList = list;
        _exploreTiles = Each(_explore, list).ToList();
        _exploreGrid.Items.Clear();
        _exploreCovers = new();
        for (int i = 0; i < _exploreTiles.Count; i++)
        {
            var o = _exploreTiles[i];
            var tile = (StackPanel)MakeTile(o.Str("name"), list == "albums" ? FirstArtist(o) : "", "", i);
            if (o.Str("artworkUrl") != "") _exploreCovers.Enqueue(((Image)tile.Children[0], o.Str("artworkUrl")));
            if (list == "albums") AttachCopy(tile, "album", o.Str("id"));
            _exploreGrid.Items.Add(tile);
        }
        var covers = _exploreCovers;
        LoadCovers(covers, () => ReferenceEquals(covers, _exploreCovers)); // also with another page over this one
    }

    private static string FirstArtist(JsonElement album) => Each(album, "artists").FirstOrDefault().Str("name");

    private void OnExploreClick(object s, ItemClickEventArgs e)
    {
        int i = TagIndex(e.ClickedItem);
        if (i < 0 || i >= _exploreTiles.Count) return;
        var o = _exploreTiles[i];
        string id = o.Str("id"), name = o.Str("name");
        if (_exploreList == "albums") OpenAlbum(new Album { Id = id, Name = name, ArtistLine = FirstArtist(o) });
        else if (_exploreList == "genres") OpenPage(name, _chartsPage, () => LoadCharts(id));
        else StartMix(name, () => DeezerCore.DZStationTracksJSON(id));
    }

    // ---- the page of the charts: all music, or a genre -----------------------
    private UIElement _chartsFailed = null!;
    private string _chartsGenre = "";
    private bool _chartsPending; // the page on screen has not got its charts yet

    private async void LoadCharts(string genre = "")
    {
        if (!_loggedIn) return;
        if (genre != _chartsGenre) FillCharts(""); // nothing of the other charts under this title
        _chartsGenre = genre;
        _chartsPending = true;
        if (_library == null) EnsureLibrary(); // the menus of the tiles say what is saved
        _chartsFailed.Visibility = Visibility.Collapsed;
        int profile = _profileVersion;
        var o = await Ask(id => id == "" ? DeezerCore.DZChartsJSON() : DeezerCore.DZGenreChartsJSON(id), genre);
        if (profile != _profileVersion) return;
        if (genre != _chartsGenre || !ReferenceEquals(_nav.Content, _chartsPage)) return; // asked again on the way back
        _chartsPending = false;
        bool failed = o.ValueKind != JsonValueKind.Object;
        _chartsFailed.Visibility = Shown(failed);
        if (failed) return; // what is there stays
        FillCharts(o.GetRawText());
        try { _chartsScroll.ChangeView(null, 0.0, null); } catch { }
    }

    private void FillCharts(string json)
    {
        _chartsTracks = Wire.ParseTracks(json);
        _chartsAlbums = Wire.ParseAlbums(json);
        _chartsArtists = Wire.ParseArtists(json);
        _chartsPlaylists = Wire.ParsePlaylists(json);
        _artGen++;
        FillTrackList(_chartsTrackList, _chartsTracks);
        FillTileGrid(_chartsAlbumsGrid, _chartsAlbums);
        FillArtistTiles(_chartsArtistsGrid, _chartsArtists);
        FillPlaylistTiles(_chartsPlaylistsGrid, _chartsPlaylists);
    }
}
