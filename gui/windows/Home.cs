// Home: the sections Deezer puts together for the listener, a row of tiles each. They
// take the place of the charts, which come back when Deezer sends none.

using System;
using System.Collections.Generic;
using System.Linq;
using System.Text.Json;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using Windows.System;

namespace OpenDeezer;

public sealed partial class MainWindow
{
    private StackPanel _homePicks = null!;
    private TextBlock _homeTracksTitle = null!;
    private JsonElement _homeSections;       // the answer the page shows
    private int _homePicksGen;               // the question it has to answer
    private Queue<(Image, string)> _homeCovers = new();

    // Asked each time the sidebar opens Home. Back does not come through here: the rows are
    // as they were.
    private async void LoadHomePicks()
    {
        int gen = ++_homePicksGen;
        var o = await ReadOwn(() => Answer(DeezerCore.DZHomeSectionsJSON, Loc.Language));
        if (gen != _homePicksGen) return; // asked again meanwhile, or for another listener
        if (o.ValueKind == JsonValueKind.Object) ShowHomePicks(o); // otherwise what is there stays
        _homeTracksTitle.Visibility = _homeTrackList.Visibility = Shown(_homePicks.Children.Count == 0);
    }

    /// Nothing of the listener before.
    private void ClearHomePicks()
    {
        _homePicksGen++;
        ShowHomePicks(default);
    }

    private void ShowHomePicks(JsonElement answer)
    {
        if (answer.ValueKind == JsonValueKind.Object && _homeSections.ValueKind == JsonValueKind.Object
            && answer.GetRawText() == _homeSections.GetRawText()) return;
        _homeSections = answer;
        _homePicks.Children.Clear();
        var covers = _homeCovers = new();
        foreach (var section in Each(answer, "sections"))
        {
            var title = Section(section.Str("title"));
            title.TextTrimming = TextTrimming.CharacterEllipsis;
            var row = HomeRow();
            var songs = new List<Track>();
            foreach (var card in Each(section, "cards"))
            {
                string type = card.Str("type");
                if (!card.TryGetProperty(type, out var o)) continue;
                string line = type switch
                {
                    "track" => o.Str("artistLine"),
                    "album" => FirstArtist(o),
                    "playlist" => o.Str("owner"),
                    _ => "",
                };
                Action open = () => OpenHomeCard(type, o);
                if (type == "track" && card.Bool("mix")) open = () => StartTrackRadio(o.Str("id"));
                else if (type == "track")
                {
                    int i = songs.Count;
                    songs.Add(Wire.TrackFromObj(o));
                    open = () => PlayFrom(songs, i);
                }
                var tile = (StackPanel)MakeTile(o.Str("name"), line, "", row.Children.Count);
                if (o.Str("artworkUrl") != "") covers.Enqueue(((Image)tile.Children[0], o.Str("artworkUrl")));
                var button = TileButton(tile, open);
                AttachCopy(button, type == "podcast" ? "show" : type, o.Str("id"));
                row.Children.Add(button);
            }
            _homePicks.Children.Add(title);
            _homePicks.Children.Add(new ScrollViewer
            {
                Content = row,
                HorizontalScrollMode = ScrollMode.Auto,
                HorizontalScrollBarVisibility = ScrollBarVisibility.Auto,
                VerticalScrollMode = ScrollMode.Disabled,
                VerticalScrollBarVisibility = ScrollBarVisibility.Disabled,
            });
        }
        _homePicks.Visibility = Shown(_homePicks.Children.Count > 0);
        LoadCovers(covers, () => ReferenceEquals(covers, _homeCovers)); // also with another page over this one
    }

    /// Tab stops at a row once, and the arrows go along it.
    private StackPanel HomeRow()
    {
        var row = new StackPanel
        {
            Orientation = Orientation.Horizontal,
            Spacing = 4,
            Background = new SolidColorBrush(Microsoft.UI.Colors.Transparent), // the wheel counts between two tiles too
            TabFocusNavigation = KeyboardNavigationMode.Once,
            XYFocusKeyboardNavigation = XYFocusKeyboardNavigationMode.Enabled,
        };
        // A row takes the wheel to move sideways, and the page would stop at the first one
        // that comes under the pointer. Shift and the wheel, or a sideways swipe, move the row.
        row.PointerWheelChanged += (_, e) =>
        {
            var wheel = e.GetCurrentPoint(row).Properties;
            if (wheel.IsHorizontalMouseWheel || e.KeyModifiers != VirtualKeyModifiers.None) return;
            e.Handled = true;
            _homeScroll.ChangeView(null, _homeScroll.VerticalOffset - wheel.MouseWheelDelta, null, true);
        };
        return row;
    }

    private void OpenHomeCard(string type, JsonElement o)
    {
        string id = o.Str("id"), name = o.Str("name"), art = o.Str("artworkUrl");
        switch (type)
        {
            case "album": OpenAlbum(new Album { Id = id, Name = name, ArtistLine = FirstArtist(o), ArtworkUrl = art }); break;
            case "artist": OpenArtist(id); break;
            case "playlist": OpenPlaylist(new Playlist { Id = id, Name = name, Owner = o.Str("owner"), ArtworkUrl = art }); break;
            case "podcast": OpenPodcast(new Podcast { Id = id, Name = name, ArtworkUrl = art }); break;
        }
    }
}
