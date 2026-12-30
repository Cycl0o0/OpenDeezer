// Back navigation. The sidebar's section is the first page; albums, playlists,
// artists, shows, radios and lyrics open on top of it (OpenPage), and Back returns
// to the one before with what it showed. Every kind of page is a single control
// that is filled again for each one, so leaving a page saves its content.

using System;
using System.Collections.Generic;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using Windows.System;

namespace OpenDeezer;

public sealed partial class MainWindow
{
    private sealed class SavedPage
    {
        public object? Header, Content;
        public Action Load = () => { };
        public bool Reload; // it was left before its content arrived
        public double Scroll;
        // _tracksPage
        public List<Track> Tracks = new();
        public CollectionKind Kind;
        public string CollectionId = "", LinkKind = "", LinkId = "";
        public PlaylistMove? Move;
        public SavedSource? Save;
        // _artistPage
        public string ArtistId = "", ArtistName = "", ArtistFans = "";
        public List<Track> ArtistTop = new();
        public List<Album> Releases = new();
        public string ReleaseType = "";
        public bool ReleasesPending;
        public List<ArtistInfo> ArtistRelated = new();
    }

    private readonly Stack<SavedPage> _back = new();
    private Action _load = () => { };          // fills the page on screen
    private bool _tracksPending, _artistPending; // ... and has not finished yet

    /// Open a page over the current one. load fills it, and runs again if the
    /// listener comes back to it before that was done.
    private void OpenPage(string header, UIElement page, Action load)
    {
        _back.Push(SavePage());
        _load = load;
        ShowPage(header, page);
        ClearPage(page);
        load();
    }

    private void GoBack()
    {
        if (_back.Count == 0) return;
        var p = _back.Pop();
        _load = p.Load;
        _browseGen++; // what is still loading belongs to the page being closed
        ShowPage(p.Header, p.Content);
        if (p.Reload)
        {
            _podcastScroll = ReferenceEquals(p.Content, _podcastPage) ? p.Scroll : 0;
            ClearPage(p.Content);
            p.Load();
            return;
        }
        if (ReferenceEquals(p.Content, _tracksPage))
        {
            SetCollectionContext(p.Kind, p.CollectionId);
            SetPageLink(p.LinkKind, p.LinkId);
            SetSaveTarget(p.Save);
            _tracks = p.Tracks;
            _movePage = p.Move;
            _artGen++;
            FillTrackList(_trackList, _tracks);
        }
        else if (ReferenceEquals(p.Content, _artistPage))
        {
            _artistId = p.ArtistId;
            _artistPending = false;
            _artistFailed.Visibility = Visibility.Collapsed;
            _artistHeader.Text = p.ArtistName;
            _artistFans.Text = p.ArtistFans;
            _artistTop = p.ArtistTop;
            _artistRelated = p.ArtistRelated;
            _artGen++;
            FillTrackList(_artistTopList, _artistTop);
            ShowReleases(p.Releases, p.ReleaseType);
            _releasesPending = p.ReleasesPending;
            if (_releasesPending) LoadReleases(p.ArtistId);
            FillArtistRelated();
        }
        else return; // the other pages were not refilled, so they kept their place
        try
        {
            _nav.UpdateLayout(); // the rows need a size before the list can scroll
            PageScroll(p.Content)?.ChangeView(null, p.Scroll, null, true);
        }
        catch { }
    }

    /// Close every page over the section.
    private void BackToSection()
    {
        while (_back.Count > 1) _back.Pop();
        GoBack();
    }

    /// The sidebar chose a section: there is nothing to go back to.
    private void StartSection(string tag)
    {
        LeaveFlow();
        _back.Clear();
        _browseGen++;
        _refreshProgress = null;
        _load = tag switch { "liked" => LoadFavorites, "charts" => () => LoadCharts(), _ => () => { } };
        ClearPage(_tracksPage);
        _nav.IsBackEnabled = false;
    }

    private void ShowPage(object? header, object? content)
    {
        _moveApproval?.Cancel(); // it was given to the page that goes away
        _nav.Header = header;
        _nav.Content = content;
        _nav.IsBackEnabled = _back.Count > 0;
        _lyricsShown = ReferenceEquals(content, _lyricsPage);
    }

    // The previous list must not stay under the new title, where it could be played.
    private void ClearPage(object? content)
    {
        if (ReferenceEquals(content, _tracksPage))
        {
            _tracksPending = true;
            _tracksFailed.Visibility = Visibility.Collapsed;
            _tracks = new List<Track>();
            _movePage = null;
            _trackList.Items.Clear();
        }
        else if (ReferenceEquals(content, _artistPage)) _artistPending = true;
    }

    // Over the songs, when there was no answer. The page counts as not loaded: Retry and
    // Back ask again.
    private StackPanel _tracksFailed = null!;

    private void ListFailed()
    {
        if (ReferenceEquals(_nav.Content, _tracksPage)) _tracksFailed.Visibility = Visibility.Visible;
    }

    // The list may have been left before its songs came. They are kept with it.
    private void TracksArrived()
    {
        _tracksPending = false;
        _tracksFailed.Visibility = Visibility.Collapsed;
        _addAlbum.Visibility = Shown(_collectionKind == CollectionKind.Album && _tracks.Count > 0);
        if (ReferenceEquals(_nav.Content, _tracksPage)) return;
        foreach (var p in _back) // the nearest page first
        {
            if (!ReferenceEquals(p.Content, _tracksPage)) continue;
            p.Tracks = _tracks;
            p.Move = _movePage;
            p.Save = _saveTarget;
            p.Reload = false;
            return;
        }
    }

    /// A playlist changed while another page was open: Back reads it again.
    private void ReadAgain(string playlistId)
    {
        foreach (var p in _back)
            if (p.Kind == CollectionKind.Playlist && p.CollectionId == playlistId) p.Reload = true;
    }

    private SavedPage SavePage()
    {
        var p = new SavedPage { Header = _nav.Header, Content = _nav.Content, Load = _load };
        if (ReferenceEquals(p.Content, _tracksPage))
        {
            p.Reload = _tracksPending;
            p.Tracks = _tracks;
            p.Kind = _collectionKind;
            p.CollectionId = _collectionId;
            p.LinkKind = _pageLinkKind;
            p.LinkId = _pageLinkId;
            p.Move = _movePage;
            p.Save = _saveTarget;
        }
        else if (ReferenceEquals(p.Content, _artistPage))
        {
            p.Reload = _artistPending;
            p.ArtistId = _artistId;
            p.ArtistName = _artistHeader.Text;
            p.ArtistFans = _artistFans.Text;
            p.ArtistTop = _artistTop;
            p.Releases = _releases;
            p.ReleaseType = _releaseType;
            p.ReleasesPending = _releasesPending;
            p.ArtistRelated = _artistRelated;
        }
        else if (ReferenceEquals(p.Content, _chartsPage)) p.Reload = _chartsPending;
        // Another song may be playing by then, and other episodes may have been heard.
        else p.Reload = ReferenceEquals(p.Content, _lyricsPage) || ReferenceEquals(p.Content, _podcastPage);
        p.Scroll = PageScroll(p.Content)?.VerticalOffset ?? 0;
        return p;
    }

    private ScrollViewer? PageScroll(object? content) =>
        ReferenceEquals(content, _artistPage) ? _artistScroll
        : ReferenceEquals(content, _tracksPage) ? FindScroll(_trackList)
        : ReferenceEquals(content, _podcastPage) ? FindScroll(_podcastBody) : null;

    private static ScrollViewer? FindScroll(DependencyObject o)
    {
        if (o is ScrollViewer sv) return sv;
        for (int i = 0; i < VisualTreeHelper.GetChildrenCount(o); i++)
            if (FindScroll(VisualTreeHelper.GetChild(o, i)) is { } found) return found;
        return null;
    }

    /// Alt+Left, the keyboard's Back key and the mouse's Back button.
    private void AddBackInput()
    {
        foreach (var (key, mod) in new[] { (VirtualKey.Left, VirtualKeyModifiers.Menu), (VirtualKey.GoBack, VirtualKeyModifiers.None) })
        {
            var back = new KeyboardAccelerator { Key = key, Modifiers = mod };
            back.Invoked += (_, args) => { args.Handled = _back.Count > 0; GoBack(); };
            RootGrid.KeyboardAccelerators.Add(back);
        }
        // otherwise a tooltip with the shortcuts follows the pointer over the window
        RootGrid.KeyboardAcceleratorPlacementMode = KeyboardAcceleratorPlacementMode.Hidden;
        RootGrid.AddHandler(UIElement.PointerPressedEvent, new PointerEventHandler((_, e) =>
        {
            if (!e.GetCurrentPoint(RootGrid).Properties.IsXButton1Pressed) return;
            e.Handled = true;
            GoBack();
        }), true);
    }

    /// A tile outside a grid: a button, so that Tab and Enter reach it.
    private static Button TileButton(UIElement tile, Action open)
    {
        var b = new Button
        {
            Content = tile,
            Padding = new Thickness(0),
            BorderThickness = new Thickness(0),
            Background = new SolidColorBrush(Microsoft.UI.Colors.Transparent),
        };
        AutomationProperties.SetName(b, AutomationProperties.GetName(tile));
        b.Click += (_, _) => open();
        return b;
    }
}
