// OpenDeezer - native Windows front-end (WinUI 3, C# / .NET 8, Fluent).
//
// The whole engine (login, browse, Blowfish decrypt, MP3/FLAC decode, WASAPI
// playback) is the Go core compiled to a C-ABI shared library
// (lib/libdeezercore.dll) and called in-process via P/Invoke (see DeezerCore.cs).
// This file is UI only: a code-built NavigationView + track ListView + playlist /
// search grids + Charts / Podcasts / Artist / Lyrics pages + a bottom now-playing
// transport bar + About / Settings / login dialogs. It is a 1:1 port of the
// previous C++/WinRT main.cpp; App.xaml (compiled by the XAML markup compiler)
// supplies XamlControlsResources so the Fluent theme actually resolves.
//
// Threading: every blocking DZ* call (DZInit / browse / DZPlay / DZFetch) runs on
// the thread pool via `await Task.Run(...)`; because these handlers start on the
// UI thread (which carries the DispatcherQueueSynchronizationContext), the code
// after each await resumes back on the UI thread automatically. A single 300 ms
// DispatcherQueueTimer polls cheap player state and auto-advances when
// DZFinishedCount() increments.
//
// Login: on startup a saved/env ARL is tried silently; otherwise a chooser offers
// "Log in with Deezer" -- a WebView2 pointed at the Deezer web login whose
// CoreWebView2 cookie store is polled until the HttpOnly "arl" cookie appears,
// then captured and saved in the Credential Manager -- with manual ARL
// entry kept as a fallback.
//
// OS integration: SystemMediaTransportControls (media overlay / media keys, via
// ISystemMediaTransportControlsInterop::GetForWindow), a Settings dialog persisted
// to %APPDATA%\opendeezer\settings.json, a tray icon (Shell_NotifyIcon) with
// close-to-tray background playback, and OpenDeezer Connect (LAN device transfer).

using System;
using System.Collections.Generic;
using System.Globalization;
using System.Linq;
using System.Text.Json;
using System.Text.Json.Nodes;
using Phase = OpenDeezer.PlaylistForm.Phase;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.UI.Dispatching;
using Microsoft.UI.Text;
using Microsoft.UI.Windowing;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Controls.Primitives;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Imaging;
using Windows.ApplicationModel.DataTransfer;
using Windows.Foundation;
using Windows.Graphics;
using Windows.Media;
using Windows.Storage.Streams;
using Windows.System;
using Windows.UI;
// Both Microsoft.UI.Dispatching and Windows.System expose DispatcherQueueTimer;
// WinUI 3 uses the Microsoft.UI one.
using DispatcherQueueTimer = Microsoft.UI.Dispatching.DispatcherQueueTimer;

namespace OpenDeezer;

public sealed partial class MainWindow : Window
{
    public MainWindow()
    {
        InitializeComponent();
        _settings = Config.LoadSettings();
        Loc.SetLanguage(_settings.Language); // choose the UI language BEFORE any UI is built
        BuildUi();
        try { SizeWindow(); } catch { }
        // The poll timer + login both need the live DispatcherQueue / XamlRoot, and
        // the HWND (SMTC + tray) only exists once the window is up -- so do that work
        // on first activation, mirroring the C++ Activate().
        Activated += OnFirstActivated;
    }

    private bool _initDone;
    private void OnFirstActivated(object sender, WindowActivatedEventArgs e)
    {
        if (_initDone) return;
        _initDone = true;
        Activated -= OnFirstActivated;
        _appHwnd = WinRT.Interop.WindowNative.GetWindowHandle(this);
        _timer = DispatcherQueue.CreateTimer();
        _timer.Interval = TimeSpan.FromMilliseconds(300);
        _timer.Tick += OnTick;
        SetupSmtc();
        SetupTray();
        AppWindow.Closing += OnClosing;
        _ = StartLogin();
        StartBackgroundUpdateCheck(); // fire-and-forget: never blocks startup
    }

    // ---- grid helpers --------------------------------------------------------
    private static ColumnDefinition ColAuto() => new() { Width = new GridLength(0, GridUnitType.Auto) };
    private static ColumnDefinition ColStar(double w = 1) => new() { Width = new GridLength(w, GridUnitType.Star) };
    private static RowDefinition RowAuto() => new() { Height = new GridLength(0, GridUnitType.Auto) };
    private static RowDefinition RowStar(double w = 1) => new() { Height = new GridLength(w, GridUnitType.Star) };

    // ---- UI construction -----------------------------------------------------
    private void BuildUi()
    {
        // RootGrid is the window content (from MainWindow.xaml): row0 the (normally
        // collapsed) update banner, row1 content, row2 the transport bar.
        RootGrid.RowDefinitions.Add(RowAuto());
        RootGrid.RowDefinitions.Add(RowStar());
        RootGrid.RowDefinitions.Add(RowAuto());

        // Row 0 hosts the (collapsed) update banner and a transient offline-download
        // status InfoBar, stacked so either can show without reserving space.
        var topBars = new StackPanel { Spacing = 0 };
        topBars.Children.Add(BuildUpdateBar());
        _offlineInfoBar = new InfoBar { IsOpen = false, IsClosable = true };
        topBars.Children.Add(_offlineInfoBar);
        // A playback failure stays up until Retry or a later success.
        // The offline-download bar dismisses itself; this one must not.
        var playRetry = new Button { Content = Loc.S("Action_Retry") };
        playRetry.Click += (_, _) => PlayCurrent();
        _playErrorBar = new InfoBar
        {
            IsOpen = false,
            IsClosable = false,
            Severity = InfoBarSeverity.Error,
            ActionButton = playRetry,
        };
        topBars.Children.Add(_playErrorBar);
        Grid.SetRow(topBars, 0);
        RootGrid.Children.Add(topBars);

        BuildNav();
        BuildPages();
        Grid.SetRow(_nav, 1);
        RootGrid.Children.Add(_nav);

        var bar = BuildTransport();
        Grid.SetRow(bar, 2);
        RootGrid.Children.Add(bar);

        // Ctrl+F follows the Windows Find convention from anywhere in the app:
        // reveal Search in the navigation view and put the caret in its field.
        var find = new KeyboardAccelerator
        {
            Key = VirtualKey.F,
            Modifiers = VirtualKeyModifiers.Control,
        };
        find.Invoked += (_, args) =>
        {
            if (!_loggedIn) return;
            _nav.SelectedItem = _searchItem;
            BackToSection(); // when Search was selected already, with a page over it
            _searchBox.Focus(FocusState.Keyboard);
            args.Handled = true;
        };
        RootGrid.KeyboardAccelerators.Add(find);
        AddBackInput();
        RootGrid.PreviewKeyDown += OnPlaybackKey;

        // Arabic (and any RTL UI language): mirror the whole visual tree. ContentDialogs
        // are mirrored separately in ShowDialog(); the Connect flyout in BuildTransport.
        if (Loc.IsRtl) RootGrid.FlowDirection = FlowDirection.RightToLeft;

        _nav.Content = _homePage; // show the (empty) Home page until login fills it
        _nav.Header = Loc.S("Nav_Home");
    }

    // Small dismissible "a newer version is available" banner above the nav.
    // IsOpen starts false, which collapses the Auto row to zero height, so it
    // never reserves space (and never blocks startup) unless an update is found.
    private InfoBar BuildUpdateBar()
    {
        var downloadBtn = new Button { Content = Loc.S("Btn_Download") };
        downloadBtn.Click += async (_, _) =>
        {
            if (string.IsNullOrEmpty(_updateUrl)) return;
            try { await Launcher.LaunchUriAsync(new Uri(_updateUrl)); } catch { }
        };
        _updateBar = new InfoBar
        {
            Severity = InfoBarSeverity.Informational,
            IsOpen = false,
            IsClosable = true,
            ActionButton = downloadBtn,
        };
        return _updateBar;
    }

    // Best-effort, silent, off-thread GitHub release check. Never blocks startup
    // and never surfaces a network/parse failure to the user.
    private async void StartBackgroundUpdateCheck()
    {
        UpdateInfo info;
        try { info = await Task.Run(() => DeezerCore.CheckUpdate()); }
        catch { return; }
        if (info.HasUpdate) ShowUpdateNotice(info);
    }

    private void ShowUpdateNotice(UpdateInfo info)
    {
        _updateUrl = info.Url;
        _updateBar.Title = Loc.Format("Update_TitleFormat", info.Latest);
        _updateBar.Message = string.IsNullOrEmpty(info.Notes)
            ? Loc.S("Update_BodyDefault")
            : (info.Notes.Length > 240 ? info.Notes[..240] + "…" : info.Notes);
        _updateBar.IsOpen = true;
    }

    private NavigationViewItem NavItem(string text, Symbol sym, string tag) =>
        new() { Content = text, Icon = new SymbolIcon(sym), Tag = tag };

    private void BuildNav()
    {
        _nav = new NavigationView
        {
            PaneDisplayMode = NavigationViewPaneDisplayMode.Auto, // icons only below 1008, a menu button below 641
            IsBackButtonVisible = NavigationViewBackButtonVisible.Visible,
            IsBackEnabled = false,
            IsSettingsVisible = false,
            PaneTitle = "OpenDeezer",
        };
        _homeItem = NavItem(Loc.S("Nav_Home"), Symbol.Home, "home");
        _likedItem = NavItem(Loc.S("Nav_LikedSongs"), Symbol.Audio, "liked");
        _flowItem = NavItem(Loc.S("Nav_Flow"), Symbol.Play, "flow");
        _playlistsItem = NavItem(Loc.S("Nav_Library"), Symbol.List, "playlists");
        _chartsItem = NavItem(Loc.S("Nav_Charts"), Symbol.World, "charts");
        _exploreItem = new NavigationViewItem { Content = Loc.S("Nav_Explore"), Icon = new FontIcon { Glyph = "\uE942" }, Tag = "explore" }; // CompassNW
        _podcastsItem = NavItem(Loc.S("Nav_Podcasts"), Symbol.Microphone, "podcasts");
        // Recently played + listening stats (machine-local history). Symbol has no
        // "history" member, so use the Segoe MDL2 History glyph directly.
        _recentItem = new NavigationViewItem { Content = Loc.S("Nav_Recent"), Icon = new FontIcon { Glyph = "" }, Tag = "recent" };
        _searchItem = NavItem(Loc.S("Nav_Search"), Symbol.Find, "search");
        _nav.MenuItems.Add(_homeItem);
        _nav.MenuItems.Add(_likedItem);
        _nav.MenuItems.Add(_flowItem);
        _nav.MenuItems.Add(_playlistsItem);
        _nav.MenuItems.Add(NavItem(Loc.S("Saved_Title"), Symbol.Download, "saved"));
        _nav.MenuItems.Add(NavItem(Loc.S("Files_Title"), Symbol.Save, "downloads"));
        _nav.MenuItems.Add(_chartsItem);
        _nav.MenuItems.Add(_exploreItem);
        _nav.MenuItems.Add(_podcastsItem);
        _nav.MenuItems.Add(_recentItem);
        _nav.MenuItems.Add(_searchItem);

        // Account: re-open the login chooser to re-auth / switch accounts; handled
        // like About in OnNav (a modal action, not a page).
        _accountItem = NavItem(Loc.S("Nav_Account"), Symbol.Contact, "account");
        _settingsItem = NavItem(Loc.S("Nav_Settings"), Symbol.Setting, "settings");
        _phoneRemoteItem = NavItem(Loc.S("Nav_PhoneRemote"), Symbol.Phone, "phoneremote");
        _aboutItem = NavItem(Loc.S("Nav_About"), Symbol.Help, "about");
        _nav.FooterMenuItems.Add(_accountItem);
        _nav.FooterMenuItems.Add(_settingsItem);
        _nav.FooterMenuItems.Add(_phoneRemoteItem);
        _nav.FooterMenuItems.Add(_aboutItem);

        _nav.SelectionChanged += OnNav;
        _nav.BackRequested += (_, _) => GoBack();
        // The item of the open section again: back to its start. ItemInvoked comes before
        // SelectionChanged and SelectedItem is already the new item by then, so compare
        // with the section: About must leave the page as it is.
        _nav.ItemInvoked += (_, e) => { if (ReferenceEquals(e.InvokedItemContainer, _lastContentItem)) BackToSection(); };
    }

    private void BuildPages()
    {
        // Liked / playlist-detail track list (reused for liked/album/playlist/radio).
        // Wrapped in a grid with an optional context action bar that reveals
        // "Download album/playlist" only on an album or playlist view.
        _trackList = new ListView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _trackList.ItemClick += OnTrackClick;
        {
            var tg = new Grid { RowSpacing = 8, Padding = new Thickness(4) };
            tg.RowDefinitions.Add(RowAuto());
            tg.RowDefinitions.Add(RowStar());
            _tracksActionBar = new WrapRow { Visibility = Visibility.Collapsed };
            _tracksDownloadBtn = new Button();
            var dc = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 6 };
            dc.Children.Add(new FontIcon { Glyph = "", FontSize = 14 }); // Download
            _tracksDownloadLabel = new TextBlock { VerticalAlignment = VerticalAlignment.Center };
            dc.Children.Add(_tracksDownloadLabel);
            _tracksDownloadBtn.Content = dc;
            _tracksDownloadBtn.Click += OnDownloadCollection;
            _addAlbum = new Button { Content = Loc.S("Playlist_Album"), Visibility = Visibility.Collapsed };
            _addAlbum.Click += (_, _) =>
            {
                if (_collectionKind == CollectionKind.Album) PickPlaylist(new JsonObject { ["album"] = _collectionId });
            };
            _tracksActionBar.Children.Add(_addAlbum);
            _saveList.Content = Loc.S("Saved_Save");
            _saveList.Click += (_, _) =>
            {
                if (_saveTarget != null && _account.Premium && ReferenceEquals(_nav.Content, _tracksPage))
                    ShowSavedLists(_saveTarget);
            };
            _tracksActionBar.Children.Add(_saveList);
            _tracksActionBar.Children.Add(_tracksDownloadBtn);
            _tracksCopyBtn = new Button { Content = Loc.S("Link_Copy"), Visibility = Visibility.Collapsed };
            _tracksCopyBtn.Click += (_, _) => CopyLink(_pageLinkKind, _pageLinkId);
            _tracksActionBar.Children.Add(_tracksCopyBtn);
            tg.Children.Add(AboveTracks(_tracksActionBar));
            Grid.SetRow(_trackList, 1); tg.Children.Add(_trackList);
            _tracksPage = tg;
        }

        // Library uses one grid. The shelf picker changes which tiles open on click.
        _playlistGrid = new GridView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _playlistGrid.ItemClick += OnPlaylistClick;
        {
            var pg = new Grid { RowSpacing = 8, Padding = new Thickness(4) };
            pg.RowDefinitions.Add(RowAuto());
            pg.RowDefinitions.Add(RowStar());
            var bar = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8 };
            var newBtn = new Button();
            var c = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 6 };
            c.Children.Add(new FontIcon { Glyph = "\uE710" }); // Add
            c.Children.Add(new TextBlock { Text = Loc.S("Btn_NewPlaylist") });
            newBtn.Content = c;
            newBtn.Click += OnNewPlaylist;
            _shelfPicker = new ComboBox();
            AutomationProperties.SetName(_shelfPicker, Loc.S("Nav_Library"));
            foreach (string key in new[] { "Section_Playlists", "Section_Albums", "Section_Artists" })
                _shelfPicker.Items.Add(Loc.S(key));
            _shelfPicker.SelectedIndex = 0;
            _shelfPicker.SelectionChanged += (_, _) => FillPlaylistGrid();
            bar.Children.Add(_shelfPicker);
            bar.Children.Add(newBtn);
            _libraryLoading = new TextBlock { Text = Loc.S("Status_Loading"), VerticalAlignment = VerticalAlignment.Center, Visibility = Visibility.Collapsed };
            bar.Children.Add(_libraryLoading);
            _retryLibrary = new Button { Content = Loc.S("Action_Retry"), Visibility = Visibility.Collapsed };
            _retryLibrary.Click += (_, _) => LoadPlaylists();
            bar.Children.Add(_retryLibrary);
            Grid.SetRow(bar, 0); pg.Children.Add(bar);
            Grid.SetRow(_playlistGrid, 1); pg.Children.Add(_playlistGrid);
            _playlistsPage = pg;
        }

        BuildSearchPage();
        BuildHomePage();
        BuildArtistPage();
        BuildLyricsPage();
        BuildChartsPage();
        BuildExplorePage();
        BuildPodcastPage();
        BuildRecentPage();
        BuildSettingsPage();
    }

    // Recently played + listening stats: a scrolling column of the machine-local
    // history (recent plays + top tracks/artists over 30 days + total time). Inner
    // lists don't scroll; the outer ScrollViewer does (like Charts).
    private void BuildRecentPage()
    {
        _recentScroll = new ScrollViewer
        {
            Padding = new Thickness(16, 12, 16, 16),
            HorizontalScrollMode = ScrollMode.Disabled,
            HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
        };
        var col = new StackPanel { Spacing = 8 };

        col.Children.Add(HistoryPeriodRow());
        _recentTotalText = new TextBlock { FontSize = 14, Style = Themed("SecondaryText"), TextWrapping = TextWrapping.Wrap };
        col.Children.Add(_recentTotalText);

        col.Children.Add(Section(Loc.S("Section_RecentlyPlayed")));
        _recentList = new ListView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _recentList.ItemClick += OnRecentTrackClick;
        NoInnerScroll(_recentList);
        col.Children.Add(_recentList);

        col.Children.Add(Section(Loc.S("Section_TopTracks")));
        _recentTopTracksList = new ListView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _recentTopTracksList.ItemClick += OnRecentTopTrackClick;
        NoInnerScroll(_recentTopTracksList);
        col.Children.Add(_recentTopTracksList);

        col.Children.Add(Section(Loc.S("Section_TopArtists")));
        _recentTopArtistsList = new ListView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = false };
        NoInnerScroll(_recentTopArtistsList);
        col.Children.Add(_recentTopArtistsList);

        _recentEmpty = new TextBlock { Text = Loc.S("Recent_Empty"), Style = Themed("SecondaryText"), TextWrapping = TextWrapping.Wrap, Visibility = Visibility.Collapsed };
        col.Children.Add(_recentEmpty);

        _recentScroll.Content = col;
        _recentPage = _recentScroll;
    }

    private static TextBlock Section(string text) =>
        new() { Text = text, FontWeight = FontWeights.SemiBold, FontSize = 18, Margin = new Thickness(0, 12, 0, 2) };

    private static void NoInnerScroll(DependencyObject el)
    {
        ScrollViewer.SetVerticalScrollMode(el, ScrollMode.Disabled);
        ScrollViewer.SetVerticalScrollBarVisibility(el, ScrollBarVisibility.Disabled);
    }

    // Charts: a scrolling column of Top Tracks + Albums + Artists + Playlists
    // (inner lists don't scroll; the outer ScrollViewer does).
    private void BuildChartsPage()
    {
        _chartsScroll = new ScrollViewer
        {
            Padding = new Thickness(16, 12, 16, 16),
            HorizontalScrollMode = ScrollMode.Disabled,
            HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
        };
        var col = new StackPanel { Spacing = 8 };

        _chartsFailed = FailedRow(() => LoadCharts(_chartsGenre));
        col.Children.Add(_chartsFailed);
        col.Children.Add(Section(Loc.S("Section_TopTracks")));
        _chartsTrackList = new ListView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _chartsTrackList.ItemClick += OnChartsTrackClick;
        NoInnerScroll(_chartsTrackList);
        col.Children.Add(_chartsTrackList);

        col.Children.Add(Section(Loc.S("Section_Albums")));
        _chartsAlbumsGrid = new GridView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _chartsAlbumsGrid.ItemClick += OnChartsAlbumClick;
        NoInnerScroll(_chartsAlbumsGrid);
        col.Children.Add(_chartsAlbumsGrid);

        col.Children.Add(Section(Loc.S("Section_Artists")));
        _chartsArtistsGrid = new GridView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _chartsArtistsGrid.ItemClick += OnChartsArtistClick;
        NoInnerScroll(_chartsArtistsGrid);
        col.Children.Add(_chartsArtistsGrid);

        col.Children.Add(Section(Loc.S("Section_Playlists")));
        _chartsPlaylistsGrid = new GridView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _chartsPlaylistsGrid.ItemClick += OnChartsPlaylistClick;
        NoInnerScroll(_chartsPlaylistsGrid);
        col.Children.Add(_chartsPlaylistsGrid);

        _chartsScroll.Content = col;
        _chartsPage = _chartsScroll;
    }

    private void BuildPodcastPage()
    {
        var pp = new Grid { Padding = new Thickness(4), RowSpacing = 8 };
        pp.RowDefinitions.Add(RowAuto());
        pp.RowDefinitions.Add(RowAuto());
        pp.RowDefinitions.Add(RowAuto());
        pp.RowDefinitions.Add(RowStar());

        var queryRow = new Grid { ColumnSpacing = 8 };
        queryRow.ColumnDefinitions.Add(ColStar());
        queryRow.ColumnDefinitions.Add(ColAuto());
        _podcastBox = new TextBox { PlaceholderText = Loc.S("Podcast_SearchPlaceholder") };
        _podcastBox.KeyDown += OnPodcastKey;
        Grid.SetColumn(_podcastBox, 0);
        var pbtn = new Button { Content = Loc.S("Nav_Search") };
        pbtn.Click += (_, _) => RunPodcastSearch();
        Grid.SetColumn(pbtn, 1);
        queryRow.Children.Add(_podcastBox);
        queryRow.Children.Add(pbtn);
        Grid.SetRow(queryRow, 0); pp.Children.Add(queryRow);

        Grid.SetRow(_podcastCommands, 1); pp.Children.Add(_podcastCommands);
        _podcastStatus.Style = Themed("SecondaryText");
        AutomationProperties.SetLiveSetting(_podcastStatus, Microsoft.UI.Xaml.Automation.Peers.AutomationLiveSetting.Polite);
        Grid.SetRow(_podcastStatus, 2); pp.Children.Add(_podcastStatus);
        Grid.SetRow(_podcastBody, 3); pp.Children.Add(_podcastBody);
        _podcastPage = pp;
    }

    // Home: time-based greeting + quick-pick cards + Top Tracks list + playlists rail.
    private void BuildHomePage()
    {
        _homeScroll = new ScrollViewer
        {
            Padding = new Thickness(16, 12, 16, 16),
            HorizontalScrollMode = ScrollMode.Disabled,
            HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
        };
        var col = new StackPanel { Spacing = 8 };

        // Greeting -- refreshed to the current hour each time LoadHome() runs.
        int hour = DateTime.Now.Hour;
        string greeting = hour < 12 ? Loc.S("Greeting_Morning") : hour < 18 ? Loc.S("Greeting_Afternoon") : Loc.S("Greeting_Evening");
        _homeGreeting = new TextBlock
        {
            Text = greeting,
            FontSize = 32,
            FontWeight = FontWeights.SemiBold,
            Margin = new Thickness(0, 0, 0, 4),
        };
        col.Children.Add(_homeGreeting);

        // Subtle non-Premium hint: Free accounts play full tracks at 128 kbps, so the
        // only difference worth surfacing is the standard quality ceiling. Hidden by
        // default; LoadHome() reveals it once the account tier is known.
        _homeFreeHint = new TextBlock
        {
            Text = Loc.S("Account_FreeQualityHint"),
            FontSize = 12,
            Style = Themed("SecondaryText"),
            Margin = new Thickness(0, 0, 0, 4),
            Visibility = Visibility.Collapsed,
        };
        col.Children.Add(_homeFreeHint);

        // Resume is an action on the existing Home, never an automatic restore.
        _homeResumeBtn = new Button
        {
            HorizontalAlignment = HorizontalAlignment.Left,
        };
        _homeResumeBtn.Click += (_, _) => ResumeSavedSession();
        var dismiss = QueueIconButton("\uE711", Loc.S("Btn_Dismiss"), 0); // Cancel
        dismiss.Click += (_, _) => DismissResume();
        _homeResume = new StackPanel
        {
            Orientation = Orientation.Horizontal,
            Spacing = 4,
            Margin = new Thickness(0, 0, 0, 4),
            Visibility = Visibility.Collapsed,
        };
        _homeResume.Children.Add(_homeResumeBtn); _homeResume.Children.Add(dismiss);
        col.Children.Add(_homeResume);

        // Quick-pick cards: tap to navigate to that existing page.
        var quickRow = new WrapRow { Margin = new Thickness(0, 8, 0, 4) };
        quickRow.Children.Add(MakeQuickCard(Loc.S("Nav_LikedSongs"), Symbol.Audio, () => { _nav.SelectedItem = _likedItem; }));
        quickRow.Children.Add(MakeQuickCard(Loc.S("Nav_Flow"), Symbol.Play, () => { _nav.SelectedItem = _flowItem; }));
        quickRow.Children.Add(MakeQuickCard(Loc.S("Nav_Charts"), Symbol.World, () => { _nav.SelectedItem = _chartsItem; }));
        quickRow.Children.Add(MakeQuickCard(Loc.S("Nav_Podcasts"), Symbol.Microphone, () => { _nav.SelectedItem = _podcastsItem; }));
        col.Children.Add(quickRow);

        // Deezer's own sections. LoadHomePicks() fills them, or shows the charts below.
        _homePicks = new StackPanel { Spacing = 8, Visibility = Visibility.Collapsed };
        col.Children.Add(_homePicks);

        _homeFailed = FailedRow(LoadHome);
        col.Children.Add(_homeFailed);

        // Top Tracks (vertical list; inner scroll disabled so the outer ScrollViewer drives).
        _homeTracksTitle = Section(Loc.S("Section_TopTracks"));
        _homeTracksTitle.Visibility = Visibility.Collapsed;
        col.Children.Add(_homeTracksTitle);
        _homeTrackList = new ListView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true, Visibility = Visibility.Collapsed };
        _homeTrackList.ItemClick += OnHomeTrackClick;
        NoInnerScroll(_homeTrackList);
        col.Children.Add(_homeTrackList);

        // Your Playlists (horizontal scroll rail of tiles).
        col.Children.Add(Section(Loc.S("Section_YourPlaylists")));
        _homePlaylistScroll = new ScrollViewer
        {
            HorizontalScrollMode = ScrollMode.Auto,
            HorizontalScrollBarVisibility = ScrollBarVisibility.Auto,
            VerticalScrollMode = ScrollMode.Disabled,
            VerticalScrollBarVisibility = ScrollBarVisibility.Disabled,
            Margin = new Thickness(0, 0, 0, 8),
        };
        _homePlaylistPanel = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 4 };
        _homePlaylistScroll.Content = _homePlaylistPanel;
        col.Children.Add(_homePlaylistScroll);

        _homeScroll.Content = col;
        _homePage = _homeScroll;
    }

    // A quick-pick navigation card: icon + label inside a standard Button.
    private Button MakeQuickCard(string label, Symbol sym, Action onClick)
    {
        var sp = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8, VerticalAlignment = VerticalAlignment.Center };
        sp.Children.Add(new SymbolIcon(sym));
        sp.Children.Add(new TextBlock { Text = label, VerticalAlignment = VerticalAlignment.Center });
        var btn = new Button
        {
            Content = sp,
            MinWidth = 128,
            Padding = new Thickness(12, 10, 12, 10),
        };
        btn.Click += (_, _) => onClick();
        return btn;
    }

    // Artist detail: a scrolling column of name/fans + Top Tracks + Albums +
    // Related Artists (inner lists' own scrolling disabled; outer scrolls).
    private void BuildArtistPage()
    {
        _artistScroll = new ScrollViewer
        {
            Padding = new Thickness(16, 12, 16, 16),
            HorizontalScrollMode = ScrollMode.Disabled,
            HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
        };
        var col = new StackPanel { Spacing = 8 };

        _artistHeader = new TextBlock { FontSize = 28, FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.Wrap };
        col.Children.Add(_artistHeader);
        _artistFans = new TextBlock { Style = Themed("SecondaryText") };
        col.Children.Add(_artistFans);
        _artistFailed = FailedRow(() => LoadArtist(_artistId));
        col.Children.Add(_artistFailed);

        // Start radio: an "artist radio" mix seeded from this artist.
        _artistRadioBtn = new Button { Margin = new Thickness(0, 4, 0, 0) };
        var arc = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 6 };
        arc.Children.Add(new FontIcon { Glyph = "", FontSize = 14 }); // Play
        arc.Children.Add(new TextBlock { Text = Loc.S("Menu_StartRadio"), VerticalAlignment = VerticalAlignment.Center });
        _artistRadioBtn.Content = arc;
        _artistRadioBtn.Click += (_, _) => StartArtistRadio(_artistId);
        _artistCopyBtn = new Button { Content = Loc.S("Link_Copy"), Margin = new Thickness(0, 4, 0, 0) };
        _artistCopyBtn.Click += (_, _) => CopyLink("artist", _artistId);
        var artistActions = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8 };
        artistActions.Children.Add(_artistRadioBtn);
        artistActions.Children.Add(_artistCopyBtn);
        col.Children.Add(artistActions);

        col.Children.Add(Section(Loc.S("Section_TopTracks")));
        _artistTopList = new ListView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _artistTopList.ItemClick += OnArtistTopClick;
        NoInnerScroll(_artistTopList);
        col.Children.Add(_artistTopList);

        col.Children.Add(BuildReleaseBar());
        _artistAlbumsGrid = new GridView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _artistAlbumsGrid.ItemClick += OnArtistAlbumClick;
        NoInnerScroll(_artistAlbumsGrid);
        col.Children.Add(_artistAlbumsGrid);

        col.Children.Add(Section(Loc.S("Section_RelatedArtists")));
        _artistRelatedGrid = new GridView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _artistRelatedGrid.ItemClick += OnArtistRelatedClick;
        NoInnerScroll(_artistRelatedGrid);
        col.Children.Add(_artistRelatedGrid);

        _artistScroll.Content = col;
        _artistPage = _artistScroll;
    }

    // Lyrics: a scrolling stack of per-line TextBlocks (synced) or one block (plain).
    private void BuildLyricsPage()
    {
        _lyricsScroll = new ScrollViewer
        {
            Padding = new Thickness(24, 16, 24, 24),
            HorizontalScrollMode = ScrollMode.Disabled,
            HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
        };
        _lyricsPanel = new StackPanel
        {
            TabFocusNavigation = KeyboardNavigationMode.Once,
            XYFocusKeyboardNavigation = XYFocusKeyboardNavigationMode.Enabled,
        };
        _lyricsScroll.Content = _lyricsPanel;
        _lyricsPage = _lyricsScroll;
        ShowLyricsMessage(Loc.S("Lyrics_PlayPrompt"));
    }

    private Grid BuildTransport()
    {
        // Groove-Music-style Fluent bar: three zones - now-playing on the left,
        // the transport CENTERED (play is a filled accent circle) with the seek
        // bar + times directly under it, and secondary actions + volume on the
        // right. The two sides are equal, which keeps the centre cluster dead-centre
        // in the bar; it takes its share of the width up to a 420 wide seek bar.
        var bar = new Grid
        {
            Padding = new Thickness(16, 8, 16, 10),
            Style = Themed("TransportBar"),
        };
        bar.ColumnDefinitions.Add(ColStar()); // left zone (now-playing)
        bar.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1.2, GridUnitType.Star), MinWidth = 216, MaxWidth = 508 }); // centre zone (transport + seek)
        bar.ColumnDefinitions.Add(ColStar()); // right zone (actions + volume)

        // ---- LEFT: cover + title/artist + like + add ----
        // A long title is cut; it must not push the buttons out of the bar.
        var left = new Grid { ColumnSpacing = 12, VerticalAlignment = VerticalAlignment.Center, HorizontalAlignment = HorizontalAlignment.Left };
        left.ColumnDefinitions.Add(ColAuto());
        left.ColumnDefinitions.Add(ColStar());
        left.ColumnDefinitions.Add(ColAuto());
        var leftBtns = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 12, VerticalAlignment = VerticalAlignment.Center };
        _cover = new Image { Width = 48, Height = 48, VerticalAlignment = VerticalAlignment.Center };
        left.Children.Add(_cover);
        _nowPanel = new StackPanel { VerticalAlignment = VerticalAlignment.Center, MinWidth = 80, MaxWidth = 240 };
        _nowTitle = new TextBlock { Text = Loc.S("Status_LoggingIn"), FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.NoWrap, TextTrimming = TextTrimming.CharacterEllipsis };
        _nowArtist = new TextBlock { Style = Themed("SecondaryText"), FontSize = 12, TextWrapping = TextWrapping.NoWrap, TextTrimming = TextTrimming.CharacterEllipsis };
        _nowExplicit = MakeExplicitBadge();
        _nowExplicit.Visibility = Visibility.Collapsed;
        var nowTitleRow = new Grid { ColumnSpacing = 6 };
        nowTitleRow.ColumnDefinitions.Add(ColAuto());
        nowTitleRow.ColumnDefinitions.Add(ColStar());
        Grid.SetColumn(_nowExplicit, 0); nowTitleRow.Children.Add(_nowExplicit);
        Grid.SetColumn(_nowTitle, 1); nowTitleRow.Children.Add(_nowTitle);
        _nowPanel.Children.Add(nowTitleRow); _nowPanel.Children.Add(_nowArtist);
        Grid.SetColumn(_nowPanel, 1); left.Children.Add(_nowPanel);
        // "Preview" badge: shown only while the current stream is a 30-second sample
        // (surfaced by DZIsPreview and toggled in OnTick). Collapsed by default.
        _previewBadge = new Border
        {
            Style = Themed("AccentBadge"),
            CornerRadius = new CornerRadius(3),
            Padding = new Thickness(6, 1, 6, 2),
            VerticalAlignment = VerticalAlignment.Center,
            Visibility = Visibility.Collapsed,
            Child = new TextBlock
            {
                Text = Loc.S("Preview_Badge"),
                FontSize = 10,
                FontWeight = FontWeights.Bold,
                Style = Themed("AccentBadgeText"),
            },
        };
        leftBtns.Children.Add(_previewBadge);
        _likeBtn = new ToggleButton { Content = new FontIcon { Glyph = "", FontSize = 14 }, Padding = new Thickness(6, 2, 6, 2) }; // Heart
        SetHint(_likeBtn, Loc.S("Tooltip_Like"), $"Ctrl+{Loc.S("Key_Shift")}+L");
        _likeBtn.Click += OnLike;
        _addBtn = new Button { Content = new FontIcon { Glyph = "", FontSize = 14 }, Padding = new Thickness(6, 2, 6, 2) }; // Add to playlist
        ToolTipService.SetToolTip(_addBtn, Loc.S("Tooltip_AddToPlaylist"));
        AutomationProperties.SetName(_addBtn, Loc.S("Tooltip_AddToPlaylist"));
        _addBtn.Click += OnAddCurrentToPlaylist;
        // Download for offline (premium-only): caches the current track for offline
        // playback. Enabled/disabled per-track in SetNowPlaying (premium + not an episode).
        _downloadBtn = new Button { Content = new FontIcon { Glyph = "", FontSize = 14 }, Padding = new Thickness(6, 2, 6, 2) }; // Download
        ToolTipService.SetToolTip(_downloadBtn, Loc.S("Tooltip_DownloadOffline"));
        AutomationProperties.SetName(_downloadBtn, Loc.S("Tooltip_DownloadOffline"));
        _downloadBtn.Click += OnDownloadCurrentOffline;
        leftBtns.Children.Add(_likeBtn); leftBtns.Children.Add(SpeedButton()); leftBtns.Children.Add(_addBtn); leftBtns.Children.Add(_downloadBtn);
        Grid.SetColumn(leftBtns, 2); left.Children.Add(leftBtns);
        var nowMenu = new MenuFlyout();
        AddNowPlayingItems(nowMenu, toArtist: true);
        left.ContextFlyout = nowMenu;
        Grid.SetColumn(left, 0); bar.Children.Add(left);

        // ---- CENTRE: transport row (shuffle - prev - play - next - repeat) + seek row ----
        var center = new StackPanel { Spacing = 4, VerticalAlignment = VerticalAlignment.Center };
        // Casting chip: a "Playing on <device>" pill with a "Play here" button,
        // shown only while a Connect device owns playback (UpdateConnectIndicator
        // toggles it). "Play here" disconnects, returning playback to this computer.
        _castChip = new Border
        {
            Style = Themed("SubtleChip"),
            CornerRadius = new CornerRadius(12),
            Padding = new Thickness(10, 2, 4, 2),
            Visibility = Visibility.Collapsed,
            HorizontalAlignment = HorizontalAlignment.Center,
        };
        var castRow = new Grid { ColumnSpacing = 8, VerticalAlignment = VerticalAlignment.Center };
        castRow.ColumnDefinitions.Add(ColAuto());
        castRow.ColumnDefinitions.Add(ColStar());
        castRow.ColumnDefinitions.Add(ColAuto());
        castRow.Children.Add(new FontIcon { Glyph = "", FontSize = 12, Style = Themed("AccentIcon"), VerticalAlignment = VerticalAlignment.Center }); // Cast
        _castChipText = new TextBlock { FontSize = 12, VerticalAlignment = VerticalAlignment.Center, TextWrapping = TextWrapping.NoWrap, TextTrimming = TextTrimming.CharacterEllipsis, MaxWidth = 220 };
        Grid.SetColumn(_castChipText, 1); castRow.Children.Add(_castChipText);
        var playHereBtn = new Button
        {
            Content = Loc.S("Connect_PlayHere"),
            FontSize = 12,
            Padding = new Thickness(8, 1, 8, 2),
        };
        ToolTipService.SetToolTip(playHereBtn, Loc.S("Connect_PlayHere"));
        AutomationProperties.SetName(playHereBtn, Loc.S("Connect_PlayHere"));
        playHereBtn.Click += (_, _) => { _connectFlyout?.Hide(); DispatchDisconnect(); }; // return playback here
        Grid.SetColumn(playHereBtn, 2); castRow.Children.Add(playHereBtn);
        _castChip.Child = castRow;
        center.Children.Add(_castChip);
        // The controls and the timeline run left to right in every language: their
        // glyphs are not mirrored, so in Arabic "next" would point back at Play.
        var tr = new StackPanel { FlowDirection = FlowDirection.LeftToRight, Orientation = Orientation.Horizontal, Spacing = 6, HorizontalAlignment = HorizontalAlignment.Center, VerticalAlignment = VerticalAlignment.Center };
        _shuffleBtn = new ToggleButton { Content = new FontIcon { Glyph = "", FontSize = 14 } }; // Shuffle
        ToolTipService.SetToolTip(_shuffleBtn, Loc.S("Tooltip_Shuffle"));
        AutomationProperties.SetName(_shuffleBtn, Loc.S("Tooltip_Shuffle"));
        _shuffleBtn.Click += OnShuffle;
        var prevBtn = new Button { Content = new FontIcon { Glyph = "", FontSize = 14 } }; // Previous
        SetHint(prevBtn, Loc.S("Tooltip_Previous"), "Ctrl+←");
        prevBtn.Click += (_, _) => GoPrevious();
        _podcastPrev = prevBtn;
        // Play/pause as a filled accent circle - the Groove signature.
        _playIcon = new FontIcon { Glyph = "", FontSize = 16 }; // Play
        _playBtn = new Button
        {
            Content = _playIcon,
            Width = 44, Height = 44, Padding = new Thickness(0),
            CornerRadius = new CornerRadius(22),
            Style = (Style)Application.Current.Resources["AccentButtonStyle"],
            HorizontalContentAlignment = HorizontalAlignment.Center,
            VerticalContentAlignment = VerticalAlignment.Center,
        };
        SetHint(_playBtn, Loc.S("Tooltip_PlayPause"), Loc.S("Key_Space"));
        // Off-thread: when routed over Connect this forwards over HTTP (15 s timeout).
        // State 4 replays the current queue row instead of toggling a dead stream.
        _playBtn.Click += (_, _) => OnPlayPause();
        var nextBtn = new Button { Content = new FontIcon { Glyph = "", FontSize = 14 } }; // Next
        SetHint(nextBtn, Loc.S("Tooltip_Next"), "Ctrl+→");
        nextBtn.Click += (_, _) => GoNext();
        _podcastNext = nextBtn;
        _repeatIcon = new FontIcon { Glyph = "", FontSize = 14 }; // RepeatAll
        _repeatBtn = new Button { Content = _repeatIcon };
        ToolTipService.SetToolTip(_repeatBtn, Loc.S("Tooltip_RepeatOff"));
        AutomationProperties.SetName(_repeatBtn, Loc.S("Tooltip_RepeatOff")); // kept in sync in ApplyRepeatDisplay
        _repeatBtn.Click += OnRepeat;
        tr.Children.Add(_shuffleBtn); tr.Children.Add(prevBtn); tr.Children.Add(_playBtn); tr.Children.Add(nextBtn); tr.Children.Add(_repeatBtn);
        center.Children.Add(tr);

        var seekRow = new Grid { FlowDirection = FlowDirection.LeftToRight, ColumnSpacing = 8 };
        seekRow.ColumnDefinitions.Add(ColAuto());
        seekRow.ColumnDefinitions.Add(ColStar());
        seekRow.ColumnDefinitions.Add(ColAuto());
        _posText = new TextBlock { Text = "0:00", Style = Themed("SecondaryText"), FontSize = 12, VerticalAlignment = VerticalAlignment.Center, MinWidth = 36, TextAlignment = TextAlignment.Right };
        _seek = new Slider { Minimum = 0, Maximum = 1000, Value = 0, VerticalAlignment = VerticalAlignment.Center };
        AutomationProperties.SetName(_seek, Loc.S("Tooltip_Seek"));
        _seek.ThumbToolTipValueConverter = new TimeTextConverter(); // 3:05, not 185000
        _seek.ValueChanged += OnSeekChanged;
        _seek.SmallChange = 5000; // arrow keys, in milliseconds
        _seek.LargeChange = 30000; // Page Up and Down
        _durText = new TextBlock { Text = "0:00", Style = Themed("SecondaryText"), FontSize = 12, VerticalAlignment = VerticalAlignment.Center, MinWidth = 36 };
        Grid.SetColumn(_seek, 1); Grid.SetColumn(_durText, 2);
        seekRow.Children.Add(_posText); seekRow.Children.Add(_seek); seekRow.Children.Add(_durText);
        center.Children.Add(seekRow);
        Grid.SetColumn(center, 1); bar.Children.Add(center);

        // ---- RIGHT: lyrics - artist - connect (cast) - volume ----
        var right = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 6, VerticalAlignment = VerticalAlignment.Center, HorizontalAlignment = HorizontalAlignment.Right };
        _lyricsBtn = new Button { Content = new FontIcon { Glyph = "", FontSize = 14 }, Padding = new Thickness(6, 2, 6, 2) }; // ClosedCaption
        SetHint(_lyricsBtn, Loc.S("Tooltip_Lyrics"), "Ctrl+L");
        _lyricsBtn.Click += (_, _) => ShowLyrics();
        _artistBtn = new Button { Content = new FontIcon { Glyph = "", FontSize = 14 }, Padding = new Thickness(6, 2, 6, 2) }; // Contact
        ToolTipService.SetToolTip(_artistBtn, Loc.S("Tooltip_Artist"));
        AutomationProperties.SetName(_artistBtn, Loc.S("Tooltip_Artist"));
        _artistBtn.Click += OnArtist;
        // OpenDeezer Connect: a discreet cast button whose flyout lists LAN devices.
        _connectIcon = new FontIcon { Glyph = "", FontSize = 14 };
        _connectBtn = new Button { Content = _connectIcon, Padding = new Thickness(6, 2, 6, 2) }; // Cast
        ToolTipService.SetToolTip(_connectBtn, Loc.S("Tooltip_Connect"));
        AutomationProperties.SetName(_connectBtn, Loc.S("Tooltip_Connect"));
        _connectFlyout = new Flyout();
        var cp = new StackPanel { Spacing = 8, MinWidth = 280, Padding = new Thickness(4), FlowDirection = Loc.FlowDirection };
        cp.Children.Add(new TextBlock { Text = Loc.S("Connect_Title"), FontWeight = FontWeights.SemiBold });
        _connectStatus = new TextBlock { Style = Themed("SecondaryText"), TextWrapping = TextWrapping.Wrap };
        _connectList = new ListView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true, MaxHeight = 320 };
        _connectList.ItemClick += OnConnectItemClick;
        cp.Children.Add(_connectStatus); cp.Children.Add(_connectList);
        _connectFlyout.Content = cp;
        _connectFlyout.Opened += OnConnectOpened;
        _connectFlyout.Closed += (_, _) => CancelDeviceScan();
        _connectBtn.Flyout = _connectFlyout;
        // Up-Next queue: a flyout listing the current queue (jump / reorder / remove /
        // clear). Rebuilt on open and after each edit (RefreshQueuePanel).
        _queueBtn = new Button { Content = new FontIcon { Glyph = "", FontSize = 14 }, Padding = new Thickness(6, 2, 6, 2) }; // List
        ToolTipService.SetToolTip(_queueBtn, Loc.S("Tooltip_Queue"));
        AutomationProperties.SetName(_queueBtn, Loc.S("Tooltip_Queue"));
        _queueFlyout = new Flyout();
        var qp = new StackPanel { Spacing = 8, MinWidth = 320, Padding = new Thickness(4), FlowDirection = Loc.FlowDirection };
        _queueSaveBtn = new Button { Content = Loc.S("Playlist_SaveQueue"), IsEnabled = false };
        _queueSaveBtn.Click += (_, _) =>
        {
            if (_queueSnapshot == null || _queueProfile != _profileVersion) return;
            var selection = new JsonObject { ["tracks"] = _queueSnapshot.DeepClone() };
            _queueFlyout.Hide();
            PickPlaylist(selection);
        };
        var qHeader = new Grid();
        qHeader.ColumnDefinitions.Add(ColStar());
        qHeader.ColumnDefinitions.Add(ColAuto());
        var qTitle = new TextBlock { Text = Loc.S("Queue_Title"), FontWeight = FontWeights.SemiBold, VerticalAlignment = VerticalAlignment.Center };
        Grid.SetColumn(qTitle, 0); qHeader.Children.Add(qTitle);
        _queueClearBtn = new Button { Content = Loc.S("Queue_Clear"), FontSize = 12, Padding = new Thickness(8, 2, 8, 2) };
        _queueClearBtn.Click += OnQueueClear;
        Grid.SetColumn(_queueClearBtn, 1); qHeader.Children.Add(_queueClearBtn);
        qp.Children.Add(qHeader);
        _queueStatus = new TextBlock { Style = Themed("SecondaryText"), TextWrapping = TextWrapping.Wrap, Visibility = Visibility.Collapsed };
        _queueList = new ListView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true, MaxHeight = 380 };
        _queueList.ItemClick += OnQueueRowClick;
        _queueList.PreviewKeyDown += OnQueueKey;
        qp.PreviewKeyDown += OnPlaybackKey; // a flyout is not inside RootGrid
        qp.Children.Add(_queueStatus); qp.Children.Add(_queueList);
        qp.Children.Add(_queueSaveBtn);
        _queueFlyout.Content = qp;
        _queueFlyout.Opened += OnQueueFlyoutOpened;
        _queueFlyout.Closed += OnQueueFlyoutClosed;
        _queueBtn.Flyout = _queueFlyout;
        _volume = new Slider { Minimum = 0, Maximum = 100, Value = 100, Width = 100, VerticalAlignment = VerticalAlignment.Center };
        SetHint(_volume, Loc.S("Tooltip_Volume"), "Ctrl+↑, Ctrl+↓, Ctrl+M");
        _volume.SmallChange = 5;
        _volume.ValueChanged += OnVolumeChanged;
        right.Children.Add(_queueBtn); right.Children.Add(_lyricsBtn); right.Children.Add(_artistBtn); right.Children.Add(_connectBtn);
        AddVolumeAndMore(right);
        Grid.SetColumn(right, 2); bar.Children.Add(right);
        bar.SizeChanged += (_, e) => FitBar(e.NewSize.Width);
        FitBar(1180); // the width the window opens at

        return bar;
    }

    // A style from App.xaml whose colors follow the light, dark or high contrast theme.
    internal static Style Themed(string key) => (Style)Application.Current.Resources[key];

    // ---- item factories ------------------------------------------------------
    // What a screen reader says for a list item built from several text blocks.
    private static string SpokenName(params string[] parts) =>
        string.Join(", ", parts.Where(p => !string.IsNullOrWhiteSpace(p)));

    private FrameworkElement MakeExplicitBadge()
    {
        var b = new Border
        {
            Style = Themed("OutlineBadge"),
            CornerRadius = new CornerRadius(3),
            Padding = new Thickness(4, 0, 4, 1),
            VerticalAlignment = VerticalAlignment.Center,
        };
        var letter = new TextBlock
        {
            Text = "E",
            FontSize = 10,
            FontWeight = FontWeights.Bold,
            LineHeight = 12,
            VerticalAlignment = VerticalAlignment.Center,
            Style = Themed("SecondaryText"),
        };
        AutomationProperties.SetName(letter, Loc.S("Tooltip_Explicit"));
        b.Child = letter;
        ToolTipService.SetToolTip(b, Loc.S("Tooltip_Explicit"));
        return b;
    }

    private UIElement MakeTrackRow(ListView list, Track t, int index, FlowMix? flow = null)
    {
        var g = new Grid { Tag = index, Height = 56, Padding = new Thickness(6, 4, 6, 4), ColumnSpacing = 12 };
        g.ColumnDefinitions.Add(ColAuto()); // 0 artwork
        g.ColumnDefinitions.Add(ColStar()); // 1 title/artist
        g.ColumnDefinitions.Add(ColAuto()); // 2 glyphs: downloaded, playing, liked
        g.ColumnDefinitions.Add(ColAuto()); // 3 duration
        var img = new Image { Width = 44, Height = 44, VerticalAlignment = VerticalAlignment.Center };
        Grid.SetColumn(img, 0); g.Children.Add(img);
        var sp = new StackPanel { VerticalAlignment = VerticalAlignment.Center };
        var title = new TextBlock { Text = t.Name, FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.NoWrap, TextTrimming = TextTrimming.CharacterEllipsis };
        var artist = new TextBlock { Text = t.ArtistLine, Style = Themed("SecondaryText"), FontSize = 12, TextWrapping = TextWrapping.NoWrap, TextTrimming = TextTrimming.CharacterEllipsis };
        if (t.IsExplicit)
        {
            var titleRow = new Grid { ColumnSpacing = 6 };
            titleRow.ColumnDefinitions.Add(ColAuto());
            titleRow.ColumnDefinitions.Add(ColStar());
            var badge = MakeExplicitBadge();
            Grid.SetColumn(badge, 0); titleRow.Children.Add(badge);
            Grid.SetColumn(title, 1); titleRow.Children.Add(title);
            sp.Children.Add(titleRow);
        }
        else
        {
            sp.Children.Add(title);
        }
        sp.Children.Add(artist);
        Grid.SetColumn(sp, 1); g.Children.Add(sp);
        var glyphs = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8 };
        Grid.SetColumn(glyphs, 2); g.Children.Add(glyphs);
        string length = t.DurationMs > 0 ? Wire.TimeText(t.DurationMs) : ""; // the history does not know it
        var dur = new TextBlock { Text = length, Style = Themed("SecondaryText"), VerticalAlignment = VerticalAlignment.Center };
        Grid.SetColumn(dur, 3); g.Children.Add(dur);
        AddRowMarks(list, t, g, SpokenName(t.Name, t.IsExplicit ? Loc.S("Tooltip_Explicit") : "", t.ArtistLine,
            length), title, glyphs);
        if (!string.IsNullOrEmpty(t.ArtworkUrl)) _ = LoadArt(img, t.ArtworkUrl, _artGen, false);
        // Right-click actions. An episode is not a library track, so its menu is
        // only Copy link. A row with no link gets no menu.
        if (!string.IsNullOrEmpty(t.Id))
        {
            var mf = new MenuFlyout();
            if (t.IsEpisode)
            {
                AddCopyItem(mf, "episode", t.Id);
                if (mf.Items.Count > 0) g.ContextFlyout = mf;
                return g;
            }
            var like = new MenuFlyoutItem { Tag = t.Id };
            int version = _profileVersion;
            mf.Opening += (_, _) => like.Text = Loc.S(_likedIds.Contains(t.Id) ? "Menu_Unlike" : "Menu_Like");
            like.Click += (sender, e) => { if (version == _profileVersion) OnRowLike(sender, e); };
            var add = new MenuFlyoutItem { Text = Loc.S("Menu_AddToPlaylist"), Tag = t.Id };
            add.Click += (sender, e) => { if (version == _profileVersion) OnRowAddToPlaylist(sender, e); };
            // Up-Next queue: insert right after the playing track, or append to the end.
            // Capture the Track (full metadata is needed to build the queue row / engine
            // insert payload), not just its id.
            var tCap = t;
            var playNext = new MenuFlyoutItem { Text = Loc.S("Menu_PlayNext") };
            playNext.Click += (_, _) => OnRowPlayNext(tCap);
            var addQueue = new MenuFlyoutItem { Text = Loc.S("Menu_AddToQueue") };
            addQueue.Click += (_, _) => OnRowAddToQueue(tCap);
            // Start radio: a "song radio" mix seeded from this track (loads + plays
            // through the same path as Flow).
            var radio = new MenuFlyoutItem { Text = Loc.S("Menu_StartRadio"), Tag = t.Id };
            radio.Click += OnRowStartRadio;
            mf.Items.Add(like); mf.Items.Add(add); mf.Items.Add(playNext); mf.Items.Add(addQueue); mf.Items.Add(radio);
            AddDetailItems(mf, t, !(ReferenceEquals(list, _trackList) && _collectionKind == CollectionKind.Album));
            if (ReferenceEquals(list, _trackList) && CanRemoveFromOpenPlaylist())
            {
                var rm = new MenuFlyoutItem { Text = Loc.S("Menu_RemoveFromPlaylist"), Tag = t.Id };
                AutomationProperties.SetName(rm, Loc.S("Menu_RemoveFromPlaylist"));
                string playlist = _collectionId;
                rm.Click += (sender, e) =>
                {
                    if (version == _profileVersion && playlist == _collectionId) OnRowRemoveFromPlaylist(sender, e);
                };
                AddMoveAction(mf, index, t);
                mf.Items.Add(rm);
            }
            // Download (premium-only offline export to a folder). Disabled with an
            // explanatory tooltip for Free accounts, which the engine refuses anyway.
            var dl = new MenuFlyoutItem { Text = Loc.S("Menu_Download"), Tag = t.Id };
            if (_account.Premium)
                dl.Click += (_, _) => { if (version == _profileVersion) ShowFileExports("track", t.Id, t.Name); };
            else
            {
                dl.IsEnabled = false;
                ToolTipService.SetToolTip(dl, Loc.S("Menu_DownloadRequiresPremium"));
            }
            mf.Items.Add(dl);
            // Download for offline (premium-only): cache for offline playback (stamps
            // the row's "downloaded" glyph on success).
            var dlOff = new MenuFlyoutItem { Text = Loc.S("Menu_DownloadOffline") };
            if (_account.Premium)
            {
                string offId = t.Id;
                dlOff.Click += (_, _) => DownloadForOffline(offId);
            }
            else
            {
                dlOff.IsEnabled = false;
                ToolTipService.SetToolTip(dlOff, Loc.S("Menu_DownloadRequiresPremium"));
            }
            mf.Items.Add(dlOff);
            if (flow != null)
            {
                foreach (bool ban in new[] { true, false })
                {
                    var feedback = new MenuFlyoutItem { Text = Loc.S(ban ? "Mix_Ban" : "Mix_Allow") };
                    feedback.Click += (_, _) => MixFeedback(flow, t, ban);
                    mf.Items.Add(feedback);
                }
            }
            AddCopyItem(mf, "track", t.Id);
            if (mf.Items.Count > 0) g.ContextFlyout = mf;
        }
        return g;
    }

    private UIElement MakeTile(string title, string subtitle, string art, int index)
    {
        var sp = new StackPanel { Width = 164, Margin = new Thickness(6), Tag = index };
        var img = new Image { Width = 152, Height = 152 };
        var t1 = new TextBlock { Text = title, FontWeight = FontWeights.SemiBold, Margin = new Thickness(0, 6, 0, 0), TextWrapping = TextWrapping.NoWrap, TextTrimming = TextTrimming.CharacterEllipsis };
        var t2 = new TextBlock { Text = subtitle, Style = Themed("SecondaryText"), FontSize = 12, TextWrapping = TextWrapping.NoWrap, TextTrimming = TextTrimming.CharacterEllipsis };
        sp.Children.Add(img); sp.Children.Add(t1); sp.Children.Add(t2);
        AutomationProperties.SetName(sp, SpokenName(title, subtitle));
        if (!string.IsNullOrEmpty(art)) _ = LoadArt(img, art, _artGen, false);
        return sp;
    }

    // One Connect picker row: name + "type · version" subtitle, accent check when
    // active. Tag carries the _connectDevices index, or -1 for "This computer".
    private UIElement MakeConnectRow(string name, string subtitle, bool active, int index)
    {
        var g = new Grid { Tag = index, Padding = new Thickness(6), ColumnSpacing = 10, MinWidth = 260 };
        g.ColumnDefinitions.Add(ColStar());
        g.ColumnDefinitions.Add(ColAuto());
        var sp = new StackPanel { VerticalAlignment = VerticalAlignment.Center };
        sp.Children.Add(new TextBlock { Text = name, FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.NoWrap, TextTrimming = TextTrimming.CharacterEllipsis });
        sp.Children.Add(new TextBlock { Text = subtitle, Style = Themed("SecondaryText"), FontSize = 12, TextWrapping = TextWrapping.NoWrap, TextTrimming = TextTrimming.CharacterEllipsis });
        Grid.SetColumn(sp, 0); g.Children.Add(sp);
        if (active)
        {
            var chk = new FontIcon { Glyph = "\uE73E", Style = Themed("AccentIcon"), VerticalAlignment = VerticalAlignment.Center }; // CheckMark
            Grid.SetColumn(chk, 1); g.Children.Add(chk);
        }
        AutomationProperties.SetName(g, SpokenName(name, subtitle));
        return g;
    }

    private void FillTrackList(ListView lv, List<Track> tracks)
    {
        if (ReferenceEquals(lv, _trackList))
        {
            _moveApproval?.Cancel();
            _moveRows++;
            if (!ReferenceEquals(_movePage?.Rows, tracks)) _movePage = null;
        }
        lv.Items.Clear();
        MarksOf(lv).Clear();
        for (int i = 0; i < tracks.Count; i++) lv.Items.Add(MakeTrackRow(lv, tracks[i], i));
        if (ReferenceEquals(lv, _trackList)) TracksArrived();
    }

    private string _listener = "";
    private int _profileVersion; // raised when another listener takes over: drops what was asked for the one before
    private int _libraryRequest, _likesRequest, _homeRequest;
    private bool _saving, _likesLoading;
    private LibraryShelves? _library;
    private ComboBox _shelfPicker = null!;
    private Button _retryLibrary = null!;
    private TextBlock _libraryLoading = null!;

    // The engine has another listener now. Whatever was asked for the one before is dropped
    // when it answers, and nothing of theirs stays on a page, behind Back, in a menu or in a
    // dialog. Playback is ClearListenerQueue's.
    private void ResetListenerState()
    {
        _dismissFilter?.Invoke();
        _dismissRecommendations?.Invoke();
        LeaveFileExports();
        LeaveSavedLists();
        if (_flowPage != null)
        {
            _flowList.Items.Clear();
            _flowPicker.Flyout = null;
            _flowReview.Flyout = null;
            _flowPage.Children.Clear();
        }
        LeaveFlow();
        ResetPodcasts();
        _moveApproval?.Cancel();
        ResetSettings();
        var pendingPlaylist = _playlistDialog;
        _playlistDialog = null;
        pendingPlaylist?.Hide();
        _readingDestinations = _saving = _likesLoading = false;
        _libraryRequest++;
        _homeRequest++;
        _likesRequest++;
        _browseGen++;
        _artGen++;
        _lyricsGen++;

        _library = null;
        _libraryLoading.Visibility = Visibility.Collapsed;
        _playlists = new();
        _playlistGrid.Items.Clear();
        _likedIds = new();
        _pendingLikes.Clear();
        RefreshLikeForCurrent();
        _offlineInfoTimer?.Stop();
        _offlineInfoBar.IsOpen = false;

        _queueSnapshot = null;
        _queueFlyout?.Hide();

        foreach (var (list, marks) in _rowMarks) { list.Items.Clear(); marks.Clear(); }
        _back.Clear();
        _nav.IsBackEnabled = false;
        ClearPage(_tracksPage);
        SetCollectionContext(CollectionKind.None, "");

        _homeTracks = new();
        _homePlaylists = new();
        _homePlaylistPanel.Children.Clear();
        _homeResume.Visibility = _homeFreeHint.Visibility = _homeFailed.Visibility = Visibility.Collapsed;
        ClearHomePicks();
        ClearSearch();
        ClearExplore();

        _artistId = "";
        _artistHeader.Text = _artistFans.Text = "";
        _artistFailed.Visibility = Visibility.Collapsed;
        _artistTop = new();
        _artistRelated = new();
        ShowReleases(new(), "album");
        _artistRelatedGrid.Items.Clear();

        _recentTracks = new();
        _recentTopTracks = new();
        _recentTotalText.Text = "";
        _recentEmpty.Visibility = Visibility.Collapsed;
        _recentTopArtistsList.Items.Clear();

        _lyrics = new Lyrics();
        _lyricsTrackId = "";
        _lyricsCache.Clear();
        ShowLyricsMessage(Loc.S("Lyrics_PlayPrompt"));
    }

    private bool Owns(Playlist p) => _listener != "" && p.OwnedBy(_account.UserId);

    private UIElement LibraryTile(UIElement tile, string kind, string id, Playlist? playlist = null)
    {
        var menu = new MenuFlyout();
        int version = _profileVersion;
        string listener = _listener;
        menu.Opening += (_, _) =>
        {
            menu.Items.Clear();
            if (version != _profileVersion) return;
            AddLinkItems(menu, kind, id);
            if (listener == "" || _saving) return;
            if (playlist != null && Owns(playlist))
            {
                var edit = new MenuFlyoutItem { Text = Loc.S("Playlist_Edit") };
                edit.Click += async (_, _) => { if (version == _profileVersion) await ShowPlaylistForm(playlist); };
                var delete = new MenuFlyoutItem { Text = Loc.S("Menu_Delete"), Tag = playlist };
                delete.Click += (sender, e) => { if (version == _profileVersion) OnPlaylistDelete(sender, e); };
                menu.Items.Add(edit);
                menu.Items.Add(delete);
                return;
            }
            var snapshot = _library;
            bool? saved = snapshot?.Saved(kind, id, _account.UserId, playlist?.OwnerId ?? "");
            if (saved == null)
            {
                if (kind == "playlist" && snapshot?.Playlists != null) return;
                var retry = new MenuFlyoutItem { Text = Loc.S("Action_Retry") };
                retry.Click += (_, _) => { if (version == _profileVersion) LoadPlaylists(); };
                menu.Items.Add(retry);
                return;
            }
            string key = kind switch
            {
                "album" => saved.Value ? "UnsaveAlbum" : "SaveAlbum",
                "artist" => saved.Value ? "UnfollowArtist" : "FollowArtist",
                _ => saved.Value ? "UnfollowPlaylist" : "FollowPlaylist",
            };
            var action = new MenuFlyoutItem { Text = Loc.S(key) };
            action.Click += async (_, _) =>
            {
                if (_saving || version != _profileVersion || snapshot != _library) return;
                _saving = true;
                ++_libraryRequest;
                bool ok = await Task.Run(() => DeezerCore.DZSetLibraryFavorite(listener, kind, id, saved.Value ? 0 : 1) != 0);
                if (version != _profileVersion) return;
                _saving = false;
                ApplyLibrary(null);
                LoadPlaylists();
                if (!ok) await ShowMessage(Loc.S("Nav_Library"), Loc.S("Library_Unconfirmed"));
            };
            menu.Items.Add(action);
        };
        ((FrameworkElement)tile).ContextFlyout = menu;
        return tile;
    }

    private void FillPlaylistGrid()
    {
        _playlistGrid.Items.Clear();
        bool available;
        switch (_shelfPicker.SelectedIndex)
        {
            case 1:
                available = _library?.Albums != null;
                FillTileGrid(_playlistGrid, _library?.Albums ?? new());
                break;
            case 2:
                available = _library?.Artists != null;
                FillArtistTiles(_playlistGrid, _library?.Artists ?? new());
                break;
            default:
                available = _library?.Playlists != null;
                FillPlaylistTiles(_playlistGrid, _playlists);
                break;
        }
        _retryLibrary.Visibility = available || _libraryLoading.Visibility == Visibility.Visible ? Visibility.Collapsed : Visibility.Visible;
    }

    private void FillTileGrid(GridView grid, List<Album> albums)
    {
        grid.Items.Clear();
        for (int i = 0; i < albums.Count; i++) grid.Items.Add(LibraryTile(MakeTile(albums[i].Name, albums[i].ArtistLine, albums[i].ArtworkUrl, i), "album", albums[i].Id));
    }
    private void FillArtistTiles(GridView grid, List<ArtistInfo> artists)
    {
        grid.Items.Clear();
        for (int i = 0; i < artists.Count; i++) grid.Items.Add(LibraryTile(MakeTile(artists[i].Name, Wire.FansText(artists[i].NbFans), artists[i].ArtworkUrl, i), "artist", artists[i].Id));
    }
    private void FillPlaylistTiles(GridView grid, List<Playlist> plists)
    {
        grid.Items.Clear();
        for (int i = 0; i < plists.Count; i++) grid.Items.Add(LibraryTile(MakeTile(plists[i].Name, plists[i].Owner, plists[i].ArtworkUrl, i), "playlist", plists[i].Id, plists[i]));
    }

    // ---- cover art: fetch bytes off-thread, decode on the UI thread ----------
    private async Task LoadArt(Image img, string url, int token, bool isCover)
    {
        var bytes = await Task.Run(() => DeezerCore.Fetch(url));
        if (bytes.Length == 0) return;
        // List reloaded -> drop stale results (matches the C++ generation check).
        if (isCover) { if (token != _playGen) return; }
        else { if (token != _artGen) return; }
        try
        {
            var stream = new InMemoryRandomAccessStream();
            var writer = new DataWriter(stream);
            writer.WriteBytes(bytes);
            await writer.StoreAsync();
            writer.DetachStream();
            stream.Seek(0);
            var bmp = new BitmapImage();
            img.Source = bmp;
            await bmp.SetSourceAsync(stream);
        }
        catch { }
    }

    // ---- login ---------------------------------------------------------------
    private string? _unsavedArl; // a login that found no internet: Retry takes it

    private async Task StartLogin()
    {
        if (_unsavedArl is { } typed) { await TryLogin(typed, persist: true); return; }
        bool before = _loggedIn; // true for Retry after another account found no internet
        string arl = await Task.Run(Config.LoadArl);
        if (_loggedIn != before) return; // someone was faster
        if (string.IsNullOrEmpty(arl)) { await ShowLoginChoice(); return; }
        await TryLogin(arl, persist: false);
    }

    // A login or a profile switch is under way. The engine may have another listener before
    // the window knows, so nothing starts to play meanwhile, and a play or a queue edit that
    // still waits its turn waits for the result (StillAsked).
    private int _authInFlight;
    private readonly ManualResetEventSlim _authIdle = new(true);
    private readonly SemaphoreSlim _authGate = new(1, 1); // one after the other, so that the window ends with the engine's listener

    // call logs in and returns the account, or null when that was refused: then the engine
    // still has the listener of before, and so has the window.
    private async Task<bool> Authenticate(string status, Func<Account?> call)
    {
        _authInFlight++;
        _authIdle.Reset();
        _afterQueueEdit.Clear();
        await _authGate.WaitAsync();
        try
        {
            SetNowStatus(Loc.S(status));
            var account = await Task.Run(call);
            if (account != null) FinishLogin(account);
            return account != null;
        }
        finally
        {
            _authGate.Release();
            if (--_authInFlight == 0) _authIdle.Set();
        }
    }

    // Reads what depends on who is logged in. A switch reaches the engine before it reaches
    // the window: what already is the next listener's waits until they are on screen, and is
    // dropped then by what the caller checks for every answer.
    private async Task<T> ReadOwn<T>(Func<T> read)
    {
        string shown = _listener;
        var (answer, now) = await Task.Run(() => (read(), DeezerCore.TakeJson(DeezerCore.DZListenerKey())));
        if (shown != "" && now != shown) await Task.Run(() => _authIdle.Wait());
        return answer;
    }

    // For work that acts on the engine's listener and runs later, off the UI thread. False
    // when it was asked for somebody else.
    private bool StillAsked(int profile)
    {
        _authIdle.Wait();
        return profile == Volatile.Read(ref _profileVersion);
    }

    private async Task TryLogin(string arl, bool persist)
    {
        _unsavedArl = null;
        bool ok = await Authenticate("Status_LoggingIn", () =>
        {
            // Identify this instance to OpenDeezer Connect BEFORE DZInit.
            DeezerCore.DZSetClientInfo("windows", Wire.ThisDeviceName());
            if (DeezerCore.DZInit(arl) == 0) return null;
            if (persist) Config.SaveArl(arl); // remember for next launch
            else Config.TightenPrivate();
            try { DeezerCore.TightenConfig(); } catch { }
            return DeezerCore.Account();
        });
        if (ok || _authInFlight > 0) return; // or another login was asked for meanwhile
        SetNowStatus(Loc.S("Status_LoginFailed"));
        // No internet is a transient, retryable failure -> a dedicated Retry
        // screen instead of the expired-ARL "sign in again" chooser. Any other
        // kind (1 expired/invalid ARL, 3 other) keeps the existing behavior.
        if (DeezerCore.DZLoginErrorKind() == 2)
        {
            if (persist) _unsavedArl = arl;
            ShowNoInternet();
            return;
        }
        await ShowMessage(Loc.S("Dialog_LoginFailedTitle"), Loc.S("Dialog_LoginFailedBody"));
        await ShowLoginChoice();
    }

    // Shared success path: apply persisted prefs, empty the window when the engine has
    // another listener, seed likes and badges, and open Home.
    private void FinishLogin(Account account)
    {
        string listener = DeezerCore.TakeJson(DeezerCore.DZListenerKey());
        bool changed = listener != _listener, switched = changed && _loggedIn;
        _loggedIn = true;
        _account = account;
        _listener = listener;
        EndFlow(); // the engine drops its Flow at every login
        if (switched) // and the playback of the listener before. What was started without a login goes on.
        {
            _profileVersion++;
            ClearListenerQueue();
        }
        if (changed) ResetListenerState();
        if (switched) _dialog?.Hide();

        DeezerCore.DZSetQuality(_settings.Quality);
        DeezerCore.DZSetReplayGain(_settings.ReplayGain ? 1 : 0);
        DeezerCore.DZSetGapless(_settings.Gapless ? 1 : 0);
        DeezerCore.DZSetCrossfadeMS(_settings.CrossfadeMs);
        if (!string.IsNullOrEmpty(_settings.AudioDevice)) DeezerCore.DZSetAudioDevice(_settings.AudioDevice);

        SeedLikedIds(); // populate the liked-ids cache so the heart is truthful from the first track
        SeedOfflineIds(); // populate offline badges from the engine media cache so marks survive restarts
        // A Deezer Free account streams FULL tracks at 128 kbps through the engine
        // (not 30-second previews), so it uses the app exactly like Premium. Premium
        // is still tracked to gate the Download menu item; LoadHome surfaces a subtle
        // "standard quality" hint for Free accounts.

        // Restore the app UI if a takeover screen (the no-internet retry page)
        // replaced the window content during login. In the normal login flow Content
        // is already RootGrid, so this is a no-op; the nav manipulation below needs
        // RootGrid to be the live window content.
        if (!ReferenceEquals(Content, RootGrid)) Content = RootGrid;

        if (_nowId == "") _lastFinished = DeezerCore.DZFinishedCount(); // else a song may have ended meanwhile
        _updatingVol = true; _volume.Value = DeezerCore.DZVolume() * 100.0; _updatingVol = false;
        _timer.Start();
        // A song started from the no-internet screen keeps playing through the
        // login: forget what the bar believes is on, so the next poll repaints it
        // from the engine. That screen is gone, so drop its controls too.
        if (_offlinePlayback) { _offlinePlayback = false; _nowId = _engineNowId = ""; _nowIsEpisode = false; RefreshNowCopy(); }
        EndNowStatus();
        _offlinePlayIcon = null;
        _offlinePlayBtn = null;
        _offlineNowText = null;
        _suppressNav = false;
        // Force a SelectionChanged even when Home is ALREADY selected (the switch-
        // account path reverts the nav to _homeItem before login): null it first so
        // reselecting fires OnNav -> LoadHome and Home shows the new account's data.
        _nav.SelectedItem = null;
        _nav.SelectedItem = _homeItem; // -> OnNav -> LoadHome
    }

    // Drop the previous listener's queue and now-playing track from the window, so
    // Next and Up Next cannot reach them, and the device it played on. Does not push
    // anything to the engine, which has let go of them.
    private void ClearListenerQueue()
    {
        CancelDeviceScan();
        _connectFlyout?.Hide();
        _connectDevices = new();
        _connectList?.Items.Clear();
        UpdateConnectIndicator("", "");
        _queue = new List<Track>();
        _queueIndex = -1;
        _castQueue = new List<Track>();
        _castQueueIndex = -1;
        _queueSynced = false;
        _queueSyncIndexGen++; // supersede a queue edit still in flight
        _seenQueueVersion = -1;
        _nowId = _engineNowId = _engineNowArtistId = "";
        ShowRowMarks();
        _nowIsEpisode = false;
        RefreshNowCopy();
        _curArtist = "";
        _playGen++; // drop a cover still loading
        _cover.Source = null;
        EndPlayError();
        _updatingSeek = true;
        _seek.Maximum = 1;
        _seek.Value = 0;
        _updatingSeek = false;
        _posText.Text = _durText.Text = Wire.TimeText(0);
        _lastPreview = false;
        _previewBadge.Visibility = Visibility.Collapsed;
        if (_smtc != null)
        {
            try
            {
                _smtc.PlaybackStatus = _lastSmtcStatus = MediaPlaybackStatus.Stopped;
                _smtc.DisplayUpdater.ClearAll();
                _smtc.DisplayUpdater.Update();
            }
            catch { }
        }
        RefreshQueuePanel();
    }

    // No-internet screen: DZInit failed because the network is unreachable (kind 2),
    // as opposed to an expired ARL. Replace the ENTIRE window content with a
    // retryable page; Retry re-runs the saved-ARL login flow. A full-window takeover
    // that is recoverable -- no engine stop, and Retry restores the app UI.
    private void ShowNoInternet()
    {
        _offlinePlayIcon = null; // a rebuilt page gets fresh controls (AddOfflineSongs)
        _offlineNowText = null;
        var page = new Grid { FlowDirection = Loc.FlowDirection };
        var sp = new StackPanel
        {
            Spacing = 14,
            MaxWidth = 560,
            Padding = new Thickness(24),
            HorizontalAlignment = HorizontalAlignment.Center,
            VerticalAlignment = VerticalAlignment.Center,
        };
        sp.Children.Add(new TextBlock
        {
            Text = "OpenDeezer",
            FontSize = 22,
            FontWeight = FontWeights.SemiBold,
            Style = Themed("AccentText"),
            HorizontalAlignment = HorizontalAlignment.Center,
        });
        sp.Children.Add(new TextBlock
        {
            Text = Loc.S("NoInternet_Title"),
            FontSize = 26,
            FontWeight = FontWeights.SemiBold,
            TextWrapping = TextWrapping.Wrap,
            TextAlignment = TextAlignment.Center,
            HorizontalAlignment = HorizontalAlignment.Center,
        });
        sp.Children.Add(new TextBlock
        {
            TextWrapping = TextWrapping.Wrap,
            TextAlignment = TextAlignment.Center,
            HorizontalAlignment = HorizontalAlignment.Center,
            Text = Loc.S("NoInternet_Body"),
        });
        var retry = new Button { Content = Loc.S("Action_Retry"), HorizontalAlignment = HorizontalAlignment.Center };
        retry.Click += async (_, _) =>
        {
            // Busy state while the login retries: StartLogin replaces the window
            // content on success, or rebuilds this page on a repeat no-internet
            // failure. Otherwise this page stays, under the login dialog.
            foreach (var child in sp.Children) if (child is Control control) control.IsEnabled = false;
            retry.Content = Loc.S("Status_LoggingIn");
            await StartLogin();
            // The login was given up, or needs another account: the buttons again.
            if (ReferenceEquals(Content, page)) ShowNoInternet();
        };
        sp.Children.Add(retry);
        page.Children.Add(new ScrollViewer { Content = sp });
        Content = page; // wholesale replace, same takeover as the block screen
        AddOfflineSongs(page, sp);
    }

    // The engine started without a network and without a session, yet it can play
    // the songs kept on this device: list them under Retry, with one play/pause
    // button (the transport bar is not on this screen). When the engine is not in
    // that state, or nothing is cached, the page stays exactly as built above.
    private async void AddOfflineSongs(Grid page, StackPanel sp)
    {
        bool offline;
        string cacheJson;
        string owner;
        long cacheStamp;
        try
        {
            (offline, owner, cacheStamp, cacheJson) = await Task.Run(() =>
                (DeezerCore.OfflineMode(), DeezerCore.SavedOwner(), DeezerCore.DZCacheVersion(), DeezerCore.CacheJSON()));
        }
        catch { return; }
        // During a login the engine may list nothing. A page that stays after it is built again.
        if (!offline || !ReferenceEquals(Content, page) || _authInFlight > 0) return;
        var saved = new Button { Content = Loc.S("Saved_Title"), HorizontalAlignment = HorizontalAlignment.Center };
        saved.Click += (_, _) =>
        {
            if (ReferenceEquals(Content, page)) ShowSavedLists(cold: true);
        };
        if (owner != "") sp.Children.Add(saved);
        var tracks = new List<Track>();
        foreach (var ct in Wire.ParseCache(cacheJson).Tracks)
        {
            // Same fallback as the Settings cache list: songs cached before 4.0 have no title.
            tracks.Add(new Track
            {
                Id = ct.Id,
                Name = string.IsNullOrEmpty(ct.Title) ? ct.Id : ct.Title,
                ArtistLine = ct.Artist,
                DurationMs = ct.DurationMs,
            });
        }
        if (tracks.Count == 0 && !_offlinePlayback) return;
        if (tracks.Count > 0) sp.Children.Add(new TextBlock
        {
            Text = Loc.S("Settings_CacheContents"),
            FontWeight = FontWeights.SemiBold,
            HorizontalAlignment = HorizontalAlignment.Center,
            Margin = new Thickness(0, 10, 0, 0),
        });
        if (tracks.Count > 0) sp.Children.Add(new TextBlock
        {
            Text = Loc.S("NoInternet_CachedCaption"),
            TextWrapping = TextWrapping.Wrap,
            TextAlignment = TextAlignment.Center,
            Style = Themed("SecondaryText"),
            HorizontalAlignment = HorizontalAlignment.Center,
        });

        var list = new ListView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true, MaxHeight = 240 };
        for (int i = 0; i < tracks.Count; i++)
        {
            var row = new StackPanel { Tag = i, Padding = new Thickness(6, 4, 6, 4) };
            row.Children.Add(new TextBlock { Text = tracks[i].Name, FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.NoWrap, TextTrimming = TextTrimming.CharacterEllipsis });
            if (!string.IsNullOrEmpty(tracks[i].ArtistLine))
                row.Children.Add(new TextBlock { Text = tracks[i].ArtistLine, Style = Themed("SecondaryText"), FontSize = 12, TextWrapping = TextWrapping.NoWrap, TextTrimming = TextTrimming.CharacterEllipsis });
            list.Items.Add(row);
        }
        if (tracks.Count > 0) sp.Children.Add(list);

        // Play/pause plus the playing title; OnTick keeps both current.
        var icon = new FontIcon { Glyph = "\uE768", FontSize = 14 }; // Play
        var playBtn = new Button { Content = icon, IsEnabled = _offlinePlayback, VerticalAlignment = VerticalAlignment.Center };
        ToolTipService.SetToolTip(playBtn, Loc.S("Tooltip_PlayPause"));
        AutomationProperties.SetName(playBtn, Loc.S("Tooltip_PlayPause"));
        playBtn.Click += (_, _) => OnPlayPause();
        _offlinePlayBtn = playBtn;
        var now = new TextBlock { VerticalAlignment = VerticalAlignment.Center, MaxWidth = 420, TextWrapping = TextWrapping.NoWrap, TextTrimming = TextTrimming.CharacterEllipsis };
        var playRow = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 10, HorizontalAlignment = HorizontalAlignment.Center };
        playRow.Children.Add(playBtn);
        playRow.Children.Add(now);
        sp.Children.Add(playRow);
        _offlinePlayIcon = icon;
        _offlineNowText = now;

        list.ItemClick += (_, e) =>
        {
            int i = TagIndex(e.ClickedItem);
            if (i < 0 || i >= tracks.Count || !ReferenceEquals(Content, page)) return;
            if (cacheStamp != DeezerCore.DZCacheVersion()) { ShowNoInternet(); return; }
            playBtn.IsEnabled = true;
            PlayOffline(tracks, i);
        };
    }

    // Play a cached song and continue with the ones after it, through the normal
    // queue path (PlayFrom), so the media keys and the OS overlay work as usual.
    // Nobody is logged in, so FinishLogin never ran: the first time, apply the
    // saved audio settings and start the poll it would have started.
    private void PlayOffline(List<Track> tracks, int index)
    {
        if (!_offlinePlayback)
        {
            _offlinePlayback = true;
            DeezerCore.DZSetReplayGain(_settings.ReplayGain ? 1 : 0);
            DeezerCore.DZSetGapless(_settings.Gapless ? 1 : 0);
            DeezerCore.DZSetCrossfadeMS(_settings.CrossfadeMs);
            if (!string.IsNullOrEmpty(_settings.AudioDevice)) DeezerCore.DZSetAudioDevice(_settings.AudioDevice);
            _lastFinished = DeezerCore.DZFinishedCount();
            _timer.Start();
        }
        PlayFrom(tracks, index);
    }

    // Account entry: on a Deezer Family plan, offer the members' profiles first
    // ("Who's listening?", like deezer.com's picker); otherwise -- or via "Use
    // another account…" -- fall through to the existing login chooser.
    private async void ShowAccount()
    {
        if (!_loggedIn) { await ShowLoginChoice(); return; }
        int profile = _profileVersion;
        var profiles = await ReadOwn(DeezerCore.Profiles);
        if (profile != _profileVersion) return;
        if (profiles.Count < 2) { await ShowLoginChoice(); return; }

        string picked = "";
        var dlg = new ContentDialog
        {
            XamlRoot = Content.XamlRoot,
            Title = Loc.S("Dialog_ProfilesTitle"),
            SecondaryButtonText = Loc.S("Btn_OtherAccount"),
            CloseButtonText = Loc.S("Btn_Cancel"),
        };
        var list = new StackPanel { Spacing = 4, MinWidth = 320 };
        foreach (var p in profiles)
        {
            var row = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 12 };
            var pic = new PersonPicture { Width = 40, Height = 40, DisplayName = p.Name };
            if (!string.IsNullOrEmpty(p.PictureUrl)) pic.ProfilePicture = new BitmapImage(new Uri(p.PictureUrl));
            row.Children.Add(pic);
            var text = new StackPanel { VerticalAlignment = VerticalAlignment.Center };
            text.Children.Add(new TextBlock { Text = p.Name, FontWeight = Microsoft.UI.Text.FontWeights.SemiBold });
            var bits = new List<string>();
            if (p.Current) bits.Add(Loc.S("Profile_Current"));
            if (p.IsKid) bits.Add(Loc.S("Profile_Kids"));
            else if (p.IsAdmin) bits.Add(Loc.S("Profile_Admin"));
            string caption = string.Join(" · ", bits);
            if (caption != "") text.Children.Add(new TextBlock { Text = caption, Style = Themed("SecondaryText"), FontSize = 12 });
            row.Children.Add(text);
            var btn = new Button
            {
                Content = row,
                HorizontalAlignment = HorizontalAlignment.Stretch,
                HorizontalContentAlignment = HorizontalAlignment.Left,
                Padding = new Thickness(10, 6, 10, 6),
                IsEnabled = !p.Current,
            };
            string id = p.UserId;
            btn.Click += (_, _) => { picked = id; dlg.Hide(); };
            list.Children.Add(btn);
        }
        dlg.Content = list;
        var res = await ShowDialog(dlg);
        if (res == ContentDialogResult.Secondary) { await ShowLoginChoice(); return; }
        if (picked != "") await SwitchProfile(picked);
    }

    private async Task SwitchProfile(string userId)
    {
        int profile = _profileVersion;
        int res = 0; // 0 = failed (old profile kept), 1 = switched, 2 = switched but not saved
        bool ok = await Authenticate("Status_SwitchingProfile", () =>
        {
            if (profile != Volatile.Read(ref _profileVersion)) return null; // a login before it was for another account
            res = DeezerCore.DZSwitchProfile(userId);
            return res == 0 ? null : DeezerCore.Account();
        });
        if (ok)
        {
            if (res == 2) await ShowMessage(Loc.S("Dialog_ProfileNotSavedTitle"), Loc.S("Dialog_ProfileNotSavedBody"));
            return;
        }
        if (_authInFlight > 0 || profile != _profileVersion) return;
        EndNowStatus();
        await ShowMessage(Loc.S("Dialog_SwitchProfileFailedTitle"), Loc.S("Dialog_SwitchProfileFailedBody"));
    }

    // Login chooser: "Log in with Deezer" opens the embedded webview, "Enter ARL"
    // is the manual fallback. Cancel leaves the app idle (relaunch to retry). Ends with
    // the login that was typed, so that Retry stays disabled until then.
    private async Task ShowLoginChoice()
    {
        int profile = _profileVersion; // a dialog that closes for another listener does not come back
        if (_loggedIn) EndNowStatus();
        else SetNowStatus(Loc.S("Status_NotSignedIn"));
        var dlg = new ContentDialog
        {
            XamlRoot = Content.XamlRoot,
            Title = Loc.S("Dialog_SignInTitle"),
            Content = new TextBlock
            {
                TextWrapping = TextWrapping.Wrap,
                Text = Loc.S("Dialog_SignInBody"),
            },
            PrimaryButtonText = Loc.S("Btn_LogInWithDeezer"),
            SecondaryButtonText = Loc.S("Btn_EnterArlManually"),
            CloseButtonText = Loc.S("Btn_Cancel"),
            DefaultButton = ContentDialogButton.Primary,
        };
        var res = await ShowDialog(dlg);
        if (res == ContentDialogResult.Primary)
        {
            string arl = await ShowWebLogin();
            if (!string.IsNullOrEmpty(arl)) await TryLogin(arl, persist: true);
            else if (profile == _profileVersion) await ShowLoginChoice();
        }
        else if (res == ContentDialogResult.Secondary)
        {
            string entered = await PromptText(Loc.S("Dialog_LogInWithArlTitle"), Loc.S("Dialog_PasteArlPlaceholder"), "");
            entered = (entered ?? "").Trim();
            if (!string.IsNullOrEmpty(entered)) await TryLogin(entered, persist: true);
            else if (profile == _profileVersion) await ShowLoginChoice();
        }
        // Cancel: stay idle; nav stays empty until the user re-triggers login.
    }

    // Embedded Deezer login: host a WebView2 in a modal dialog, then poll the
    // CoreWebView2 cookie store until a non-empty "arl" cookie appears (HttpOnly,
    // so only readable via CookieManager, not document.cookie).
    private async Task<string> ShowWebLogin()
    {
        _capturedArl = "";
        _loginDialog = new ContentDialog
        {
            XamlRoot = Content.XamlRoot,
            Title = Loc.S("Dialog_WebLoginTitle"),
            CloseButtonText = Loc.S("Btn_Cancel"),
        };
        // Let the dialog grow to fit the web page (defaults cap ~548 px).
        _loginDialog.Resources["ContentDialogMaxWidth"] = 620.0;
        _loginDialog.Resources["ContentDialogMaxHeight"] = 740.0;
        _loginWebView = new WebView2 { Width = 560, Height = 640 };
        _loginDialog.Content = _loginWebView;
        try
        {
            // Do NOT await EnsureCoreWebView2Async here: it only completes after the
            // control loads, which is after ShowAsync -> deadlock. Setting Source kicks
            // off implicit init; the poll waits for CoreWebView2() to become non-null.
            _loginWebView.Source = new Uri("https://www.deezer.com/login");

            _arlPollTimer = DispatcherQueue.CreateTimer();
            _arlPollTimer.Interval = TimeSpan.FromMilliseconds(700);
            _arlPollTimer.Tick += OnArlPoll;
            _arlPollTimer.Start();

            await ShowDialog(_loginDialog); // returns when arl captured (Hide) or Cancel
            return _capturedArl;
        }
        catch { return ""; }
        finally
        {
            // Always tear down -- runs on the Source-set exception path too. Detach +
            // stop the poll timer and Close() the WebView2 so its out-of-process
            // msedgewebview2.exe host exits now instead of leaking until GC.
            if (_arlPollTimer != null) { _arlPollTimer.Stop(); _arlPollTimer.Tick -= OnArlPoll; _arlPollTimer = null; }
            _loginWebView?.Close();
            _loginWebView = null;
            _loginDialog = null;
        }
    }

    // Cookie poll (UI thread): once CoreWebView2 is up, read the deezer.com cookie
    // jar and, when a non-empty "arl" appears, stash it and close the dialog.
    private async void OnArlPoll(DispatcherQueueTimer sender, object args)
    {
        if (_arlPollBusy || _loginWebView == null) return;
        var core = _loginWebView.CoreWebView2;
        if (core == null) return; // CoreWebView2 not initialized yet
        _arlPollBusy = true;
        try
        {
            var cookies = await core.CookieManager.GetCookiesAsync("https://www.deezer.com");
            if (_loginWebView != null) // dialog still open after the await
            {
                foreach (var c in cookies)
                {
                    if (c.Name == "arl")
                    {
                        string v = c.Value;
                        if (!string.IsNullOrEmpty(v))
                        {
                            _capturedArl = v;
                            _arlPollTimer?.Stop();
                            _loginDialog?.Hide();
                        }
                        break;
                    }
                }
            }
        }
        catch { }
        _arlPollBusy = false;
    }

    // ---- navigation ----------------------------------------------------------
    private void OnNav(NavigationView nav, NavigationViewSelectionChangedEventArgs args)
    {
        if (_suppressNav) return;
        if (args.SelectedItem is not NavigationViewItem item) return;
        string tag = item.Tag as string ?? "";
        // About / Account / Phone Remote / Saved lists / Saved files are modal actions, not
        // pages: open then revert.
        if (tag is "about" or "account" or "phoneremote" or "saved" or "downloads")
        {
            if (tag == "about") ShowAbout();
            else if (tag == "phoneremote") ShowPhoneRemote();
            else if (tag == "saved") ShowSavedLists();
            else if (tag == "downloads") ShowFileExports();
            else ShowAccount();
            _suppressNav = true;
            nav.SelectedItem = _lastContentItem ?? _homeItem;
            _suppressNav = false;
            return;
        }
        _lastContentItem = item;
        _lyricsShown = false; // leaving the lyrics/artist page for a menu page
        StartSection(tag);
        switch (tag)
        {
            case "home": nav.Header = Loc.S("Nav_Home"); nav.Content = _homePage; LoadHome(); break;
            case "liked": nav.Header = Loc.S("Nav_LikedSongs"); nav.Content = _tracksPage; LoadFavorites(); break;
            case "flow": nav.Header = Loc.S("Nav_Flow"); LoadFlow(); break;
            case "charts": nav.Header = Loc.S("Nav_Charts"); nav.Content = _chartsPage; LoadCharts(); break;
            case "explore": nav.Header = Loc.S("Nav_Explore"); nav.Content = _explorePage; LoadExplore(); break;
            case "playlists": nav.Header = Loc.S("Nav_Library"); nav.Content = _playlistsPage; LoadPlaylists(); break;
            case "podcasts": nav.Header = Loc.S("Nav_Podcasts"); nav.Content = _podcastPage; BrowsePodcasts(); break;
            case "recent": nav.Header = Loc.S("Nav_Recent"); nav.Content = _recentPage; LoadRecent(); break;
            case "settings": nav.Header = Loc.S("Nav_Settings"); nav.Content = _settingsPage; LoadSettings(); break;
            case "search": nav.Header = Loc.S("Nav_Search"); nav.Content = _searchPage; _searchBox.Focus(FocusState.Programmatic); ShowSearch(); break;
        }
    }

    // ---- browse (heavy work off the UI thread) -------------------------------
    private async void LoadFavorites()
    {
        if (!_loggedIn) return;
        SetCollectionContext(CollectionKind.None, "");
        int gen = ++_browseGen;
        string json = await ReadOwn(() => DeezerCore.TakeJson(DeezerCore.DZFavoritesJSON()));
        if (gen != _browseGen) return; // a newer navigation superseded this one
        if (Wire.LoadFailed(json)) { ListFailed(); return; }
        _tracks = Wire.ParseTracks(json);
        _artGen++;
        SetSaveTarget(new SavedSource("liked", "", Loc.S("Nav_LikedSongs")));
        FillTrackList(_trackList, _tracks);
        SeedLikedIds(); // refresh the liked-ids cache from the just-loaded favorites
    }

    // A view can browse a preview while the player owns an independent session.
    private sealed class FlowMix
    {
        public required string Listener, Handle, Title;
        public required int Profile;
        public required List<Track> Rows;
        public long Version;
        public bool Fetching, Ended;
        public int Requested = -1;
        public readonly List<(string Id, string Title)> Choices = new();
    }

    private FlowMix? _preview, _playingFlow;
    private ContentDialog? _mixDialog;
    private readonly SemaphoreSlim _previewGate = new(1, 1);
    private Grid? _flowPage;
    private ListView _flowList = null!;
    private Button _flowPicker = null!, _flowReview = null!;
    private TextBlock _flowNotice = null!;
    private bool _flowBusy;
    private int _flowView, _queueReplacement;

    private static JsonElement FlowCall(string listener, string action, string handle = "", JsonObject? args = null)
    {
        var request = args ?? new JsonObject();
        request["action"] = action;
        if (handle != "") request["handle"] = handle;
        try
        {
            string json = DeezerCore.TakeJson(DeezerCore.DZFlowSessionJSON(listener, request.ToJsonString()));
            using var doc = JsonDocument.Parse(json);
            var result = doc.RootElement;
            if (result.ValueKind != JsonValueKind.Object) return default;
            // A successful tune creates a different preview. Other receipts
            // belong to the exact session used to issue the command.
            if (handle != "" && action != "tune" && (result.Str("status") is "ok" or "partial") &&
                result.Str("handle") != handle) return default;
            return result.Clone();
        }
        catch (JsonException) { }
        return default;
    }

    private bool CurrentMix(FlowMix mix) => mix.Profile == _profileVersion && mix.Listener == _listener;
    private bool ShowingMix(FlowMix mix) => CurrentMix(mix) && mix == _preview && _flowPage != null; // also with a page opened over it

    private static void CloseMix(FlowMix mix) =>
        _ = Task.Run(() => FlowCall(mix.Listener, "close", mix.Handle));

    private void LeaveFlow()
    {
        if (_flowPage == null) return;
        ++_flowView;
        _mixDialog?.Hide();
        if (_preview != null && _preview != _playingFlow) CloseMix(_preview);
        _preview = null;
        _flowPage = null;
        _rowMarks.Remove(_flowList);
    }

    private void EndFlow()
    {
        var old = _playingFlow;
        _playingFlow = null;
        if (old == null) return;
        CloseMix(old);
        if (_preview == old)
        {
            RetryMixPage();
        }
    }

    private void RetryMixPage()
    {
        ++_flowView;
        _mixDialog?.Hide();
        _flowBusy = false;
        _preview = null;
        _flowList.Items.Clear();
        MarksOf(_flowList).Clear();
        _flowNotice.Text = Loc.S("Mix_Refresh");
        _flowPicker.Content = Loc.S("Mix_New");
        AutomationProperties.SetName(_flowPicker, Loc.S("Mix_New"));
        _flowPicker.Flyout = null;
        _flowReview.Flyout = null;
        _flowPicker.Click -= RetryFlow;
        _flowPicker.Click += RetryFlow;
        UpdateMixButtons();
    }

    private void LoadFlow()
    {
        LeaveFlow();
        ++_browseGen;
        SetCollectionContext(CollectionKind.None, "");
        var page = new Grid { RowSpacing = 8, Padding = new Thickness(4) };
        page.RowDefinitions.Add(RowAuto());
        page.RowDefinitions.Add(RowAuto());
        page.RowDefinitions.Add(RowStar());
        var tools = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8 };
        _flowPicker = new Button { Content = Loc.S("Nav_Flow"), MaxWidth = 210 };
        _flowReview = new Button { Content = Loc.S("Mix_Review") };
        tools.Children.Add(_flowPicker);
        tools.Children.Add(_flowReview);
        var actions = new StackPanel { Spacing = 6 };
        actions.Children.Add(tools);
        var recommendations = RecommendationButton("Tune_Title");
        recommendations.Click += async (_, _) =>
        {
            if (ReferenceEquals(_nav.Content, page) && ReferenceEquals(_flowPage, page)) await ShowRecommendationsAsync();
        };
        actions.Children.Add(recommendations);
        page.Children.Add(actions);
        _flowNotice = new TextBlock { TextWrapping = TextWrapping.Wrap };
        Grid.SetRow(_flowNotice, 1);
        page.Children.Add(_flowNotice);
        _flowList = new ListView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _flowList.ItemClick += (_, e) =>
        {
            if (_flowPage == page && _preview is FlowMix mix) PlayMix(mix, TagIndex(e.ClickedItem));
        };
        Grid.SetRow(_flowList, 2);
        page.Children.Add(_flowList);
        _flowPage = page;
        _nav.Content = page;
        _flowBusy = false;
        if (_playingFlow is FlowMix active && CurrentMix(active)) DisplayMix(active);
        else BrowseMix();
    }

    private void UpdateMixButtons()
    {
        _flowPicker.IsEnabled = !_flowBusy;
        _flowReview.Visibility = _preview?.Choices.Count > 0 ? Visibility.Visible : Visibility.Collapsed;
        _flowReview.IsEnabled = !_flowBusy;
        _flowList.IsEnabled = !_flowBusy;
    }

    private void DisplayMix(FlowMix mix)
    {
        _preview = mix;
        _flowNotice.Text = mix == _playingFlow ? "" : Loc.S("Mix_Preview");
        _flowPicker.Content = new TextBlock { Text = mix.Title, TextTrimming = TextTrimming.CharacterEllipsis };
        AutomationProperties.SetName(_flowPicker, mix.Title);
        var menu = new MenuFlyout();
        var fresh = new MenuFlyoutItem { Text = Loc.S("Mix_New") };
        fresh.Click += (_, _) => { if (ShowingMix(mix)) BrowseMix(); };
        menu.Items.Add(fresh);
        var reviews = new MenuFlyout();
        foreach (var choice in mix.Choices)
        {
            var play = new MenuFlyoutItem { Text = choice.Title };
            play.Click += (_, _) => { if (ShowingMix(mix)) BrowseMix(mix, choice.Id, choice.Title); };
            menu.Items.Add(play);
            var review = new MenuFlyoutItem { Text = choice.Title };
            review.Click += (_, _) => ReviewMix(mix, choice.Id, choice.Title);
            reviews.Items.Add(review);
        }
        _flowPicker.Flyout = menu;
        _flowReview.Flyout = reviews;
        UpdateMixButtons();
        _flowList.Items.Clear();
        MarksOf(_flowList).Clear();
        for (int i = 0; i < mix.Rows.Count; i++) _flowList.Items.Add(MakeTrackRow(_flowList, mix.Rows[i], i, mix));
    }

    private async void BrowseMix(FlowMix? source = null, string tuner = "", string title = "")
    {
        if (_flowBusy) return;
        if (_listener == "") { RetryMixPage(); return; }
        int view = ++_flowView, profile = _profileVersion;
        string listener = _listener;
        bool Current() => view == _flowView && profile == _profileVersion && listener == _listener && _flowPage != null;
        _flowBusy = true;
        _flowNotice.Text = Loc.S("Mix_Loading");
        UpdateMixButtons();
        await _previewGate.WaitAsync();
        try
        {
            if (!Current()) return;
            var reply = await Task.Run(() => source == null ? FlowCall(listener, "start") :
                FlowCall(listener, "tune", source.Handle, new JsonObject { ["tuner"] = tuner }));
            string handle = reply.Str("handle");
            var rows = Wire.ParseTracks(reply.ToString());
            if (reply.Str("status") != "ok" || handle == "" || rows.Count == 0)
            {
                if (!Current()) return;
                if (_preview != _playingFlow && _preview != null) CloseMix(_preview);
                RetryMixPage();
                _flowNotice.Text = Loc.S("Mix_Failed");
                return;
            }
            var mix = new FlowMix { Listener = listener, Profile = profile, Handle = handle, Rows = rows,
                Title = title == "" ? Loc.S("Nav_Flow") : title };
            if (!Current()) { CloseMix(mix); return; }
            if (source != null) mix.Choices.AddRange(source.Choices);
            else
            {
                var choices = await Task.Run(() => FlowCall(listener, "tuners", handle));
                if (!Current()) { CloseMix(mix); return; }
                if (choices.Str("status") is "ok" or "partial" && choices.Arr("tuners") is { ValueKind: JsonValueKind.Array } list)
                    foreach (var item in list.EnumerateArray())
                        if (item.Str("id") != "" && item.Str("title") != "")
                            mix.Choices.Add((item.Str("id"), item.Str("title")));
            }
            _flowPicker.Click -= RetryFlow;
            DisplayMix(mix);
        }
        finally
        {
            _previewGate.Release();
            if (Current()) { _flowBusy = false; UpdateMixButtons(); }
        }
    }

    private void RetryFlow(object sender, RoutedEventArgs args) => BrowseMix();

    // Activation is a local compare-and-set. Queue writes scheduled later must
    // run behind it. The network fetch for an extension never holds this chain.
    private async void PlayMix(FlowMix mix, int index)
    {
        if (_authInFlight > 0 || !ShowingMix(mix) || _flowBusy || index < 0 || index >= mix.Rows.Count) return;
        if (_queueSyncPending != 0 || _connectedAddr != "" || !_playChain.IsCompleted)
        {
            _flowNotice.Text = Loc.S("Mix_Local");
            return;
        }
        _mixAsked++;
        if (mix == _playingFlow)
        {
            if (mix.Version != DeezerCore.DZQueueVersion()) { EndFlow(); return; }
            _queueIndex = index;
            PlayCurrent();
            SyncEngineQueueIndex();
            RefreshQueuePanel();
            return;
        }
        int replacement = _queueReplacement;
        int view = _flowView, play = _playDispatchGen, sync = _queueSyncIndexGen;
        long expected = DeezerCore.DZQueueVersion();
        _flowBusy = true;
        UpdateMixButtons();
        _queueSyncPending++;
        var work = _queueChain.ContinueWith(_ => FlowCall(mix.Listener, "activate", mix.Handle,
            new JsonObject { ["version"] = expected, ["index"] = index }), TaskScheduler.Default);
        _queueChain = work;
        var reply = await work;
        _queueSyncPending--;
        bool visible = view == _flowView && ShowingMix(mix);
        if (visible) { _flowBusy = false; UpdateMixButtons(); }
        long version = reply.Num("version", -1);
        if (reply.Str("status") != "ok" || version <= expected || version != DeezerCore.DZQueueVersion())
        {
            if (visible) { CloseMix(mix); RetryMixPage(); }
            return;
        }
        if (!visible || _authInFlight > 0 || play != _playDispatchGen || sync != _queueSyncIndexGen || _connectedAddr != "")
        {
            if (CurrentMix(mix) && replacement == _queueReplacement && _connectedAddr == "") SyncEngineQueueSet();
            if (visible) RetryMixPage();
            CloseMix(mix);
            return;
        }
        EndFlow();
        ++_queueReplacement;
        _playingFlow = mix;
        _flowNotice.Text = "";
        mix.Version = version;
        _seenQueueVersion = version;
        _queue = new List<Track>(mix.Rows);
        _queueSynced = true;
        _queueIndex = index;
        PlayCurrent();
        RefreshQueuePanel();
    }

    private async void ContinueFlow(int state)
    {
        if (_playingFlow is not FlowMix mix || mix.Fetching || _queueSyncPending != 0) return;
        if (!CurrentMix(mix) || !_queueSynced || _connectedAddr != "" || DeezerCore.DZQueueVersion() != mix.Version)
        {
            EndFlow();
            return;
        }
        if (_shuffle || _repeat != 0 || _queueIndex < 0 || _queue.Count - _queueIndex > 3)
        {
            mix.Requested = -1;
            return;
        }
        if (state != 2 || mix.Ended || mix.Requested == _queueIndex || !_playChain.IsCompleted) return;
        mix.Requested = _queueIndex;
        mix.Fetching = true;
        long version = mix.Version;
        var reply = await Task.Run(() => FlowCall(mix.Listener, "next", mix.Handle,
            new JsonObject { ["version"] = version }));
        if (mix != _playingFlow || !CurrentMix(mix)) return;
        long current = DeezerCore.DZQueueVersion();
        string status = reply.Str("status");
        if (current == version)
        {
            mix.Fetching = false;
            if (status is "changed" or "listener") EndFlow();
            else if (status is not ("paused" or "busy")) mix.Ended = true;
            return;
        }

        // Even a lost receipt can follow a committed append. Accept exactly
        // one extension of the rows we displayed. Never play or echo the list.
        var snap = await Task.Run(() => DeezerCore.QueueSnapshot());
        if (mix != _playingFlow || !CurrentMix(mix)) return;
        if (!_queueSynced || _connectedAddr != "" || current != version + 1 || !snap.Valid || snap.Version != current ||
            DeezerCore.DZQueueVersion() != current || snap.Tracks.Count <= _queue.Count ||
            (status != "" && (status != "ok" || reply.Num("version") != current)))
        {
            EndFlow();
            return;
        }
        for (int i = 0; i < _queue.Count; i++)
            if (_queue[i].Id != snap.Tracks[i].Id) { EndFlow(); return; }
        mix.Fetching = false;
        mix.Ended = status != "ok";
        mix.Version = current;
        _seenQueueVersion = current;
        _queue = snap.Tracks;
        int cursor = DeezerCore.DZQueueIndex();
        if (_queueSyncPending == 0 && cursor >= 0 && cursor < _queue.Count)
            _queueIndex = cursor;
        int first = mix.Rows.Count;
        mix.Rows = new List<Track>(_queue);
        if (ShowingMix(mix))
            for (int i = first; i < mix.Rows.Count; i++) _flowList.Items.Add(MakeTrackRow(_flowList, mix.Rows[i], i, mix));
        if (DeezerCore.DZState() == 2) RearmPreloadAfterQueueEdit();
        RefreshQueuePanel();
    }

    private async Task<ContentDialogResult> ShowMixDialog(ContentDialog dialog)
    {
        _mixDialog = dialog;
        try { return await ShowDialog(dialog); }
        finally { if (_mixDialog == dialog) _mixDialog = null; }
    }

    private async void ReviewMix(FlowMix mix, string tuner, string title)
    {
        if (_flowBusy || !ShowingMix(mix)) return;
        int view = _flowView;
        bool Current() => view == _flowView && ShowingMix(mix);
        _flowBusy = true;
        UpdateMixButtons();
        try
        {
            while (Current())
            {
                var reply = await Task.Run(() => FlowCall(mix.Listener, "settings", mix.Handle, new JsonObject { ["tuner"] = tuner }));
                if (!Current()) return;
                if (reply.Str("status") != "ok" || !reply.TryGetProperty("settings", out var settings))
                {
                    _flowNotice.Text = Loc.S("Mix_Failed");
                    return;
                }
                var body = new StackPanel { Spacing = 6 };
                bool edited = false;
                foreach (string key in new[] { "Considered", "Excluded" })
                {
                    body.Children.Add(new TextBlock { Text = Loc.S("Mix_" + key), FontWeight = FontWeights.SemiBold });
                    var groups = settings.Arr(key);
                    if (groups.ValueKind != JsonValueKind.Array || groups.GetArrayLength() == 0)
                        body.Children.Add(new TextBlock { Text = "—" });
                    else foreach (var group in groups.EnumerateArray())
                    {
                        edited |= group.Bool("Edited");
                        body.Children.Add(new TextBlock { Text = group.Str("Title") + (group.Bool("Edited") ? "  ·  " + Loc.S("Mix_Edited") : ""), TextWrapping = TextWrapping.Wrap });
                    }
                }
                bool canReset = settings.Bool("Customizable") && edited;
                var dlg = new ContentDialog { XamlRoot = Content.XamlRoot, Title = title,
                    Content = new ScrollViewer { Content = body, MaxHeight = 340 },
                    PrimaryButtonText = canReset ? Loc.S("Mix_Reset") : "", CloseButtonText = Loc.S("Btn_Close"),
                    DefaultButton = ContentDialogButton.Close };
                if (await ShowMixDialog(dlg) != ContentDialogResult.Primary || !canReset || !Current()) return;
                if (!await Confirm(title, Loc.S("Mix_ConfirmReset"), Loc.S("Mix_Reset"), true) || !Current()) return;
                var reset = await Task.Run(() => FlowCall(mix.Listener, "reset", mix.Handle,
                    new JsonObject { ["tuner"] = tuner, ["confirmed"] = true }));
                if (!Current()) return;
                if (reset.Str("status") != "ok") { _flowNotice.Text = Loc.S("Mix_Uncertain"); return; }
            }
        }
        finally
        {
            if (Current()) { _flowBusy = false; UpdateMixButtons(); }
        }
    }

    private async void MixFeedback(FlowMix mix, Track song, bool ban)
    {
        if (!ShowingMix(mix) || _flowBusy) return;
        int view = _flowView;
        bool Current() => view == _flowView && ShowingMix(mix);
        _flowBusy = true;
        UpdateMixButtons();
        try
        {
            string label = Loc.S(ban ? "Mix_Ban" : "Mix_Allow");
            if (!await Confirm(label, song.Name + " — " + song.ArtistLine, label, true) || !Current()) return;
            var result = await Task.Run(() => FlowCall(mix.Listener, ban ? "ban" : "allow", mix.Handle,
                new JsonObject { ["track"] = song.Id, ["confirmed"] = true }));
            if (Current()) _flowNotice.Text = Loc.S(result.Str("status") == "ok" ? "Mix_Saved" : "Mix_Uncertain");
        }
        finally
        {
            if (Current()) { _flowBusy = false; UpdateMixButtons(); }
        }
    }


    private void EnsureLibrary()
    {
        if (_libraryLoading.Visibility != Visibility.Visible) LoadPlaylists();
    }

    private async void LoadPlaylists()
    {
        string listener = _listener;
        if (listener == "" || _saving) return;
        int request = ++_libraryRequest;
        _retryLibrary.Visibility = Visibility.Collapsed;
        _libraryLoading.Visibility = Visibility.Visible;
        var shelves = await ReadOwn(() => Wire.ParseLibrary(DeezerCore.TakeJson(DeezerCore.DZLibraryJSON()), listener));
        if (listener != _listener || request != _libraryRequest) return;
        _libraryLoading.Visibility = Visibility.Collapsed;
        ApplyLibrary(shelves);
    }

    private void ApplyLibrary(LibraryShelves? shelves)
    {
        int? oldCount = MoveTarget()?.TrackCount;
        bool hadEdit = CanRemoveFromOpenPlaylist();
        _library = shelves;
        _playlists = shelves?.Playlists ?? new();
        FillPlaylistGrid();
        if ((hadEdit != CanRemoveFromOpenPlaylist() || oldCount != MoveTarget()?.TrackCount)
            && ReferenceEquals(_nav.Content, _tracksPage) && !_tracksPending)
            FillTrackList(_trackList, _tracks);
    }

    // Home: fetch top tracks + playlists off-thread, update the greeting, then fill.
    // A payload with nothing in any rail is a failed charts load, not an empty page.
    private async void LoadHome()
    {
        if (_listener == "") return;
        LoadHomePicks();
        int hour = DateTime.Now.Hour;
        _homeGreeting.Text = hour < 12 ? Loc.S("Greeting_Morning") : hour < 18 ? Loc.S("Greeting_Afternoon") : Loc.S("Greeting_Evening");
        _homeFreeHint.Visibility = _account.Premium ? Visibility.Collapsed : Visibility.Visible;
        int request = ++_homeRequest;
        string json = await ReadOwn(() => DeezerCore.TakeJson(DeezerCore.DZHomeJSON()));
        if (request != _homeRequest) return; // asked again meanwhile, or for another listener
        bool failed = Wire.LoadFailed(json) || Wire.HomeEmpty(json);
        _homeFailed.Visibility = Shown(failed);
        if (failed) // what is there stays
        {
            await RefreshResumeAction();
            return;
        }
        var home = Wire.ParseHome(json);
        _homeTracks = home.TopTracks;
        _homePlaylists = home.Playlists;
        _artGen++;
        FillTrackList(_homeTrackList, _homeTracks);
        FillHomePlaylistRail();
        await RefreshResumeAction();
        if (request != _homeRequest) return;
        try { _homeScroll.ChangeView(null, 0.0, null); } catch { }
    }

    private void FillHomePlaylistRail()
    {
        _homePlaylistPanel.Children.Clear();
        for (int i = 0; i < _homePlaylists.Count; i++)
        {
            var p = _homePlaylists[i];
            var tile = TileButton(MakeTile(p.Name, p.Owner, p.ArtworkUrl, i), () => OpenPlaylist(p));
            AttachCopy(tile, "playlist", p.Id);
            _homePlaylistPanel.Children.Add(tile);
        }
    }

    private void OpenPlaylist(Playlist p) => OpenPage(p.Name, _tracksPage, () => LoadPlaylist(p));
    private async void LoadPlaylist(Playlist p)
    {
        SetCollectionContext(CollectionKind.Playlist, p.Id);
        if (_library?.Playlists == null) EnsureLibrary(); // says whether it can be edited
        int gen = ++_browseGen;
        string json = await ReadOwn(() => DeezerCore.TakeJson(DeezerCore.DZPlaylistTracksJSON(p.Id)));
        if (gen != _browseGen) return; // a newer navigation superseded this one
        if (Wire.LoadFailed(json)) { ListFailed(); return; }
        _tracks = Wire.ParseTracks(json);
        _movePage = PlaylistMove.Read(p.Id, json, _tracks);
        _artGen++;
        SetSaveTarget(new SavedSource("playlist", p.Id, p.Name));
        FillTrackList(_trackList, _tracks);
    }

    private void OpenAlbum(Album a) => OpenPage(a.Name, _tracksPage, () => LoadAlbum(a));
    private async void LoadAlbum(Album a)
    {
        SetCollectionContext(CollectionKind.Album, a.Id);
        int gen = ++_browseGen;
        string json = await Task.Run(() => DeezerCore.TakeJson(DeezerCore.DZAlbumTracksJSON(a.Id)));
        if (gen != _browseGen) return; // a newer navigation superseded this one
        if (Wire.LoadFailed(json)) { ListFailed(); return; }
        _tracks = Wire.ParseTracks(json);
        _artGen++;
        SetSaveTarget(new SavedSource("album", a.Id, a.Name));
        FillTrackList(_trackList, _tracks);
    }

    private void OnHomeTrackClick(object s, ItemClickEventArgs e) { int i = TagIndex(e.ClickedItem); if (i >= 0) PlayFrom(_homeTracks, i); }

    // ---- charts activation ---------------------------------------------------
    private void OnChartsTrackClick(object s, ItemClickEventArgs e) { int i = TagIndex(e.ClickedItem); if (i >= 0) PlayFrom(_chartsTracks, i); }
    private void OnChartsAlbumClick(object s, ItemClickEventArgs e) { int i = TagIndex(e.ClickedItem); if (i >= 0 && i < _chartsAlbums.Count) OpenAlbum(_chartsAlbums[i]); }
    private void OnChartsArtistClick(object s, ItemClickEventArgs e) { int i = TagIndex(e.ClickedItem); if (i >= 0 && i < _chartsArtists.Count) OpenArtist(_chartsArtists[i].Id); }
    private void OnChartsPlaylistClick(object s, ItemClickEventArgs e) { int i = TagIndex(e.ClickedItem); if (i >= 0 && i < _chartsPlaylists.Count) OpenPlaylist(_chartsPlaylists[i]); }

    // ---- podcasts ------------------------------------------------------------
    private void OnPodcastKey(object s, KeyRoutedEventArgs e) { if (e.Key == VirtualKey.Enter) RunPodcastSearch(); }

    // ---- artist view ---------------------------------------------------------
    private void OpenArtist(string artistId)
    {
        if (!_loggedIn || string.IsNullOrEmpty(artistId)) return;
        if (ReferenceEquals(_nav.Content, _artistPage) && _artistId == artistId) return; // already there
        OpenPage(Loc.S("Nav_Artist"), _artistPage, () => LoadArtist(artistId));
    }
    private async void LoadArtist(string artistId)
    {
        _artistId = artistId; // seed for the artist-radio button
        _artistHeader.Text = Loc.S("Status_Loading"); _artistFans.Text = "";
        _artistTopList.Items.Clear();
        ShowReleases(new(), "album");
        _artistRelatedGrid.Items.Clear();
        _artistFailed.Visibility = Visibility.Collapsed;
        int profile = _profileVersion;
        string json = await Task.Run(() => DeezerCore.TakeJson(DeezerCore.DZArtistProfileJSON(artistId)));
        if (_artistId != artistId || profile != _profileVersion) return; // another artist is shown by now
        if (Wire.LoadFailed(json)) // still pending: Retry and Back ask again
        {
            _artistHeader.Text = "";
            _artistFailed.Visibility = Visibility.Visible;
            return;
        }
        _artistPending = false;
        var prof = Wire.ParseArtistProfile(json);
        _artistTop = prof.Top;
        _artistRelated = prof.Related;
        _artistHeader.Text = string.IsNullOrEmpty(prof.Artist.Name) ? Loc.S("Nav_Artist") : prof.Artist.Name;
        _artistFans.Text = Wire.FansText(prof.Artist.NbFans);
        _artGen++;
        FillTrackList(_artistTopList, _artistTop); // reuses MakeTrackRow rows
        ShowReleases(prof.Albums, "album");
        LoadReleases(artistId);
        FillArtistRelated();
        try { _artistScroll.ChangeView(null, 0.0, null); } catch { } // back to top
    }

    private void FillArtistRelated()
    {
        _artistRelatedGrid.Items.Clear();
        for (int i = 0; i < _artistRelated.Count; i++)
        {
            var tile = MakeTile(_artistRelated[i].Name, Wire.FansText(_artistRelated[i].NbFans), _artistRelated[i].ArtworkUrl, i);
            AttachCopy(tile, "artist", _artistRelated[i].Id);
            _artistRelatedGrid.Items.Add(tile);
        }
    }
    private void OnArtistTopClick(object s, ItemClickEventArgs e) { int i = TagIndex(e.ClickedItem); if (i >= 0) PlayFrom(_artistTop, i); }
    private void OnArtistAlbumClick(object s, ItemClickEventArgs e) { int i = TagIndex(e.ClickedItem); if (i >= 0 && i < _artistAlbums.Count) OpenAlbum(_artistAlbums[i]); }
    private void OnArtistRelatedClick(object s, ItemClickEventArgs e) { int i = TagIndex(e.ClickedItem); if (i >= 0 && i < _artistRelated.Count) OpenArtist(_artistRelated[i].Id); }
    private void OnArtist(object s, RoutedEventArgs e)
    {
        string aid = CurrentArtistId();
        if (string.IsNullOrEmpty(aid)) { _ = ShowMessage(Loc.S("Dialog_NoArtistTitle"), Loc.S("Dialog_NoArtistBody")); return; }
        OpenArtist(aid);
    }

    // ---- lyrics view ---------------------------------------------------------
    private void ShowLyrics()
    {
        if (_loggedIn && !_lyricsShown) OpenPage(Loc.S("Nav_Lyrics"), _lyricsPage, LoadCurrentLyrics);
    }
    private void LoadCurrentLyrics()
    {
        string id = CurrentTrackId();
        if (string.IsNullOrEmpty(id)) { ShowLyricsMessage(Loc.S("Lyrics_PlayPrompt")); return; }
        LoadLyrics(id);
    }

    private async void LoadLyrics(string trackId)
    {
        if (string.IsNullOrEmpty(trackId)) return;
        if (_lyricsCache.TryGetValue(trackId, out var cached))
        {
            _lyricsTrackId = trackId;
            _lyrics = cached;
            RenderLyrics();
            return;
        }
        int gen = ++_lyricsGen, profile = _profileVersion;
        _lyricsTrackId = trackId; // optimistic: stops the tick re-triggering
        ShowLyricsMessage(Loc.S("Lyrics_Loading"));
        var ly = await Task.Run(() => DeezerCore.Lyrics(trackId));
        if (profile != _profileVersion) return;
        _lyricsCache[trackId] = ly; // also when another song's are shown by now
        if (gen != _lyricsGen) return; // a newer request superseded this one
        _lyrics = ly;
        if (_lyricsShown) RenderLyrics();
    }

    private void RenderLyrics()
    {
        _lyricsPanel.Children.Clear();
        _lyricLineBlocks.Clear();
        _lyricActive = -1;
        if (_lyrics.IsSynced && _lyrics.Synced.Count > 0)
        {
            foreach (var l in _lyrics.Synced)
            {
                var tb = new TextBlock
                {
                    Text = string.IsNullOrEmpty(l.Text) ? "♪" : l.Text, // musical note for blank lines
                    TextWrapping = TextWrapping.Wrap,
                    FontSize = 18,
                    Style = Themed("SecondaryText"),
                };
                _lyricsPanel.Children.Add(LyricLine(tb, l.TimeMs));
                _lyricLineBlocks.Add(tb);
            }
            UpdateLyricsHighlight(DeezerCore.DZPositionMS());
        }
        else if (!string.IsNullOrEmpty(_lyrics.Plain))
        {
            _lyricsPanel.Children.Add(new TextBlock { Text = _lyrics.Plain, TextWrapping = TextWrapping.Wrap, FontSize = 16 });
        }
        else
        {
            ShowLyricsMessage(Loc.S("Lyrics_None"));
        }
    }

    private void ShowLyricsMessage(string msg)
    {
        _lyricsPanel.Children.Clear();
        _lyricLineBlocks.Clear();
        _lyricActive = -1;
        _lyricsPanel.Children.Add(new TextBlock { Text = msg, Style = Themed("SecondaryText"), TextWrapping = TextWrapping.Wrap });
    }

    // Active line = last synced line whose timeMs <= pos. Restyle on change only.
    private void UpdateLyricsHighlight(long pos)
    {
        if (_lyricLineBlocks.Count == 0) return;
        int active = -1;
        for (int i = 0; i < _lyrics.Synced.Count; i++)
        {
            if (_lyrics.Synced[i].TimeMs <= pos) active = i; else break;
        }
        if (active == _lyricActive) return;
        if (_lyricActive >= 0 && _lyricActive < _lyricLineBlocks.Count)
        {
            var prev = _lyricLineBlocks[_lyricActive];
            prev.Style = Themed("SecondaryText");
            prev.FontWeight = FontWeights.Normal;
        }
        _lyricActive = active;
        if (active >= 0 && active < _lyricLineBlocks.Count)
        {
            var cur = _lyricLineBlocks[active];
            cur.Style = Themed("AccentText");
            cur.FontWeight = FontWeights.SemiBold;
            ScrollLyricToActive();
        }
    }

    private void ScrollLyricToActive()
    {
        if (_lyricActive < 0 || _lyricActive >= _lyricLineBlocks.Count) return;
        var block = _lyricLineBlocks[_lyricActive];
        try
        {
            var gt = block.TransformToVisual(_lyricsPanel); // panel == scroll content
            var pt = gt.TransformPoint(new Point(0, 0));
            double target = pt.Y - _lyricsScroll.ViewportHeight / 2.0 + block.ActualHeight / 2.0; // center the active line
            if (target < 0.0) target = 0.0;
            _lyricsScroll.ChangeView(null, target, null);
        }
        catch { }
    }

    // The now-playing track (head of the active queue), used by both views.
    // When routed over Connect the engine's DZNowPlayingJSON is the authoritative
    // source; the local queue may be on a different track entirely.
    private string CurrentTrackId() =>
        !string.IsNullOrEmpty(_connectedAddr)
            ? _engineNowId
            : (_queueIndex >= 0 && _queueIndex < _queue.Count) ? _queue[_queueIndex].Id : "";
    private string CurrentArtistId() =>
        !string.IsNullOrEmpty(_connectedAddr)
            ? _engineNowArtistId
            : (_queueIndex >= 0 && _queueIndex < _queue.Count) ? _queue[_queueIndex].ArtistId : "";

    // ---- Deezer links --------------------------------------------------------
    // An empty share URL is not a menu item, so a row with no link gets no menu.
    private static string ShareUrl(string kind, string id)
    {
        if (string.IsNullOrEmpty(kind) || string.IsNullOrEmpty(id)) return "";
        return DeezerCore.ShareURL(kind, id).Trim();
    }

    private void CopyLink(string kind, string id)
    {
        string url = ShareUrl(kind, id);
        if (string.IsNullOrEmpty(url)) return;
        try
        {
            var pack = new DataPackage();
            pack.SetText(url);
            Clipboard.SetContent(pack);
            Clipboard.Flush();
        }
        catch
        {
            return; // the clipboard was not set
        }
        ShowOfflineInfo(true, Loc.S("Link_Copied"), "");
    }

    private MenuFlyoutItem? CopyMenuItem(string kind, string id)
    {
        if (string.IsNullOrEmpty(ShareUrl(kind, id))) return null;
        var item = new MenuFlyoutItem { Text = Loc.S("Link_Copy") };
        item.Click += (_, _) => CopyLink(kind, id);
        return item;
    }

    private void AddCopyItem(MenuFlyout menu, string kind, string id)
    {
        var item = CopyMenuItem(kind, id);
        if (item != null) menu.Items.Add(item);
    }

    // Of an album also "Add album to playlist".
    private void AddLinkItems(MenuFlyout menu, string kind, string id)
    {
        if (kind == "album" && _listener != "")
        {
            int version = _profileVersion;
            var add = new MenuFlyoutItem { Text = Loc.S("Playlist_Album") };
            add.Click += (_, _) => { if (version == _profileVersion) PickPlaylist(new JsonObject { ["album"] = id }); };
            menu.Items.Add(add);
        }
        AddCopyItem(menu, kind, id);
    }

    // The menu of a tile or row that has no other one.
    private void AttachCopy(UIElement el, string kind, string id)
    {
        if (el is not FrameworkElement fe) return;
        var mf = new MenuFlyout();
        AddLinkItems(mf, kind, id);
        if (mf.Items.Count > 0) fe.ContextFlyout = mf;
    }

    private void RefreshNowCopy()
    {
        if (_nowPanel == null) return;
        string kind = _nowIsEpisode ? "episode" : "track";
        if (string.IsNullOrEmpty(ShareUrl(kind, _nowId)))
        {
            _nowPanel.ContextFlyout = null;
            return;
        }
        var mf = new MenuFlyout();
        if (!_nowIsEpisode) AddNowPlayingItems(mf, toArtist: true);
        AddCopyItem(mf, kind, _nowId);
        _nowPanel.ContextFlyout = mf;
    }

    private void SetPageLink(string kind, string id)
    {
        _pageLinkKind = kind ?? "";
        _pageLinkId = id ?? "";
        ApplyTracksActionBar();
    }

    // Download stays on an album or a playlist, and so does Copy link. Liked songs,
    // Flow, and radio are not shared as screens.
    private void ApplyTracksActionBar()
    {
        if (_tracksActionBar == null || _tracksDownloadBtn == null || _tracksCopyBtn == null) return;
        bool download = (_collectionKind == CollectionKind.Album || _collectionKind == CollectionKind.Playlist)
            && !string.IsNullOrEmpty(_collectionId);
        bool copy = !string.IsNullOrEmpty(ShareUrl(_pageLinkKind, _pageLinkId));
        _tracksDownloadBtn.Visibility = download ? Visibility.Visible : Visibility.Collapsed;
        if (download)
        {
            _tracksDownloadLabel.Text = _collectionKind == CollectionKind.Album ? Loc.S("Btn_DownloadAlbum") : Loc.S("Btn_DownloadPlaylist");
            _tracksDownloadBtn.IsEnabled = _account.Premium;
            ToolTipService.SetToolTip(_tracksDownloadBtn, _account.Premium ? null : Loc.S("Menu_DownloadRequiresPremium"));
        }
        _tracksCopyBtn.Visibility = copy ? Visibility.Visible : Visibility.Collapsed;
        _tracksActionBar.Visibility = (download || copy || _saveList.Visibility == Visibility.Visible)
            ? Visibility.Visible : Visibility.Collapsed;
    }

    // ---- item activation -----------------------------------------------------
    private static int TagIndex(object clicked) => clicked is FrameworkElement fe && fe.Tag is int i ? i : -1;
    private void OnTrackClick(object s, ItemClickEventArgs e) { int i = TagIndex(e.ClickedItem); if (i >= 0) PlayFrom(_tracks, i); }
    private void OnPlaylistClick(object s, ItemClickEventArgs e)
    {
        int i = TagIndex(e.ClickedItem);
        if (i < 0) return;
        if (_shelfPicker.SelectedIndex == 1 && _library?.Albums is { } albums && i < albums.Count) OpenAlbum(albums[i]);
        else if (_shelfPicker.SelectedIndex == 2 && _library?.Artists is { } artists && i < artists.Count) OpenArtist(artists[i].Id);
        else if (_shelfPicker.SelectedIndex == 0 && i < _playlists.Count) OpenPlaylist(_playlists[i]);
    }

    // ---- OpenDeezer Connect (LAN device picker) ------------------------------
    private async void OnConnectOpened(object sender, object args)
    {
        CancelDeviceScan();
        _connectList.Items.Clear();
        _connectStatus.Visibility = Visibility.Visible;
        if (!_loggedIn) { _connectStatus.Text = Loc.S("Connect_SignIn"); return; }
        _connectStatus.Text = Loc.S("Connect_Searching");
        int scan = _connectScan = DeezerCore.DZNewDeviceScan();
        var (devs, connAddr, tailnet) = await Task.Run(() =>
        {
            bool t = DeezerCore.Tailnet().On;
            var d = Wire.ParseConnectDevices(DeezerCore.TakeJson(DeezerCore.DZRunDeviceScan(scan, 700)));
            return (d, DeezerCore.ConnectedDevice(), t);
        });
        if (scan != _connectScan) return;
        _connectScan = 0;
        _connectDevices = devs;
        string connName = "";
        foreach (var d in _connectDevices) if (d.Addr == connAddr) connName = d.Name;
        UpdateConnectIndicator(connAddr, connName);

        _connectList.Items.Clear();
        // "This computer" (local) -> disconnect. Active when no device is connected.
        _connectList.Items.Add(MakeConnectRow(Loc.S("Connect_ThisComputer"), Loc.S("Connect_LocalPlayback"), string.IsNullOrEmpty(connAddr), -1));
        for (int i = 0; i < _connectDevices.Count; i++)
        {
            var d = _connectDevices[i];
            string sub = Wire.ConnectTypeLabel(d.Client);
            if (!string.IsNullOrEmpty(d.Version)) sub = Loc.Format("Connect_VersionFormat", sub, d.Version);
            if (d.Tailnet) sub = Loc.S(!d.Reachable ? "Connect_NotReachable" : d.Paired ? "Connect_Paired" : "Connect_AsksForCode");
            var row = MakeConnectRow(string.IsNullOrEmpty(d.Name) ? d.Addr : d.Name, sub, d.Addr == connAddr, i);
            if (d.Tailnet && !d.Reachable)
            {
                var off = new ListViewItem { Content = row, IsEnabled = false };
                AutomationProperties.SetName(off, AutomationProperties.GetName(row));
                row = off;
            }
            _connectList.Items.Add(row);
        }
        if (tailnet) _connectStatus.Text = Loc.S(_connectDevices.Count == 0 ? "Connect_NoPlayers" : "Connect_TailnetNote");
        else if (_connectDevices.Count == 0) _connectStatus.Text = Loc.S("Connect_NoDevices");
        else _connectStatus.Visibility = Visibility.Collapsed;
    }

    private void OnConnectItemClick(object s, ItemClickEventArgs e)
    {
        int i = TagIndex(e.ClickedItem);
        _connectFlyout?.Hide();
        if (i < 0) { DispatchDisconnect(); return; } // -1 = "This computer"
        if (i < _connectDevices.Count)
        {
            var d = _connectDevices[i];
            DispatchConnect(d.Addr, string.IsNullOrEmpty(d.Name) ? d.Addr : d.Name);
        }
    }

    private async void DispatchConnect(string addr, string name)
    {
        if (string.IsNullOrEmpty(addr)) return;
        int profile = _profileVersion;
        var (ok, connAddr) = await Task.Run(() =>
        {
            if (!StillAsked(profile)) return (false, "");
            int r = DeezerCore.DZConnectDevice(addr);
            return (r != 0, DeezerCore.ConnectedDevice());
        });
        if (profile != _profileVersion) return;
        if (!ok)
        {
            bool needsPair = await Task.Run(() => DeezerCore.ConnectNeedsPairing());
            if (profile != _profileVersion) return;
            if (needsPair)
            {
                // The device only accepts paired controllers: ask for the 6-digit code
                // its phone remote shows, trade it for a session, then connect to the
                // same address again. A refused code brings the prompt back until the
                // user cancels (the engine does not say why it was refused). A player of
                // the tailnet shows its code once pairing is opened on it.
                bool player = addr.StartsWith("https://", StringComparison.Ordinal);
                string rejected = Loc.S(player ? "Dialog_ConnectPlayerRejected" : "Dialog_ConnectPairingRejected");
                string message = Loc.S(player ? "Dialog_ConnectPlayerBody" : "Dialog_ConnectNeedsPairingBody");
                while (!ok)
                {
                    string code = (await PromptText(Loc.S("Dialog_ConnectNeedsPairingTitle"), "", "", message)).Trim();
                    if (profile != _profileVersion) return;
                    if (string.IsNullOrEmpty(code)) break; // cancelled
                    bool paired = await Task.Run(() => StillAsked(profile) && DeezerCore.PairDevice(addr, code));
                    if (profile != _profileVersion) return;
                    if (!paired) { message = rejected; continue; }
                    bool stillNeedsPair = false;
                    (ok, connAddr) = await Task.Run(() =>
                    {
                        if (!StillAsked(profile)) return (false, "");
                        int r = DeezerCore.DZConnectDevice(addr);
                        stillNeedsPair = r == 0 && DeezerCore.ConnectNeedsPairing();
                        return (r != 0, DeezerCore.ConnectedDevice());
                    });
                    if (profile != _profileVersion) return;
                    if (ok) break;
                    // Paired, and the device still wants a code: ask again. Any
                    // other failure is the generic connect error.
                    if (stillNeedsPair) { message = rejected; continue; }
                    _ = ShowMessage(Loc.S("Dialog_ConnectFailTitle"), Loc.S("Dialog_ConnectFailBody"));
                    break;
                }
            }
            else _ = ShowMessage(Loc.S("Dialog_ConnectFailTitle"), Loc.S("Dialog_ConnectFailBody"));
        }
        UpdateConnectIndicator(connAddr, ok ? name : "");
    }

    private async void DispatchDisconnect()
    {
        int profile = _profileVersion;
        await Task.Run(() => DeezerCore.DZDisconnectDevice()); // playback returns to this computer
        if (profile != _profileVersion) return;
        UpdateConnectIndicator("", "");
    }

    private void UpdateConnectIndicator(string addr, string name)
    {
        if (addr != "") EndFlow();
        _connectedAddr = addr;
        // Casting chip: visible with "Playing on <device>" while a Connect device
        // owns playback; collapsed (zero footprint) otherwise.
        if (_castChip != null)
        {
            if (!string.IsNullOrEmpty(addr))
            {
                _castChipText.Text = Loc.Format("Connect_PlayingOnFormat", string.IsNullOrEmpty(name) ? addr : name);
                _castChip.Visibility = Visibility.Visible;
            }
            else _castChip.Visibility = Visibility.Collapsed;
        }
        if (_connectBtn == null) return;
        if (!string.IsNullOrEmpty(addr))
        {
            _connectIcon.Style = Themed("AccentIcon");
            string who = string.IsNullOrEmpty(name) ? addr : name;
            ToolTipService.SetToolTip(_connectBtn, Loc.Format("Connect_PlayingOnFormat", who));
        }
        else
        {
            _connectIcon.Style = null;
            ToolTipService.SetToolTip(_connectBtn, Loc.S("Tooltip_Connect"));
        }
    }

    // ---- library mutations: like / add-to-playlist / playlist CRUD -----------
    private void OnLike(object s, RoutedEventArgs e)
    {
        if (_suppressLike) return; // programmatic reset, not a user click
        string id = CurrentTrackId();
        bool want = _likeBtn.IsChecked == true;
        if (string.IsNullOrEmpty(id)) { _suppressLike = true; _likeBtn.IsChecked = false; _suppressLike = false; return; }
        DispatchLike(id, want);
    }
    // Seed the liked-ids cache from the engine's favorite-id list (off-thread), then
    // refresh the now-playing heart to match. Called at login and on favorites load.
    private async void SeedLikedIds()
    {
        if (!_loggedIn) return;
        if (_listener == "") return;
        int request = ++_likesRequest;
        _likesLoading = true;
        var ids = await ReadOwn(DeezerCore.FavoriteIDs);
        if (request != _likesRequest) return;
        _likesLoading = false;
        _likedIds = new HashSet<string>(ids);
        RefreshLikeForCurrent();
    }
    // Set the now-playing heart from the liked-ids cache for the current track, and
    // the hearts in the lists.
    private void RefreshLikeForCurrent()
    {
        if (_likeBtn == null) return;
        string id = CurrentTrackId();
        bool liked = !string.IsNullOrEmpty(id) && _likedIds.Contains(id);
        _suppressLike = true; _likeBtn.IsChecked = liked; _suppressLike = false;
        ShowRowMarks();
    }
    private void OnRowLike(object sender, RoutedEventArgs e)
    {
        if ((sender as FrameworkElement)?.Tag is string id && !string.IsNullOrEmpty(id)) DispatchLike(id, !_likedIds.Contains(id));
    }
    private void OnRowAddToPlaylist(object sender, RoutedEventArgs e)
    {
        if ((sender as FrameworkElement)?.Tag is string id && !string.IsNullOrEmpty(id)) ShowAddToPlaylist(id);
    }

    private bool CanRemoveFromOpenPlaylist()
    {
        if (_collectionKind != CollectionKind.Playlist || string.IsNullOrEmpty(_collectionId)) return false;
        return _listener != "" && _playlists.Exists(p => p.Id == _collectionId && p.CanEdit);
    }

    private async void OnRowRemoveFromPlaylist(object sender, RoutedEventArgs e)
    {
        if (!CanRemoveFromOpenPlaylist()) return;
        if ((sender as FrameworkElement)?.Tag is not string id || string.IsNullOrEmpty(id)) return;
        string playlistId = _collectionId;
        string listener = _listener;
        int version = _profileVersion;
        bool ok = await Task.Run(() => DeezerCore.DZEditPlaylist(listener, "remove", playlistId, id) != 0);
        if (version != _profileVersion) return;
        if (!ok)
        {
            _ = ShowMessage(Loc.S("Dialog_RemoveFailTitle"), Loc.S("Dialog_RemoveFailBody"));
            return;
        }
        if (_collectionId != playlistId) { ReadAgain(playlistId); return; }
        _movePage = null;
        _tracks.RemoveAll(t => t.Id == id);
        FillTrackList(_trackList, _tracks);
    }

    private async Task RefreshResumeAction()
    {
        if (_homeResumeBtn == null) return;
        int profile = _profileVersion;
        var saved = await ReadOwn(() => Wire.ParseSession(DeezerCore.SessionJSON()));
        if (profile != _profileVersion) return;
        if (saved.Tracks.Count == 0 || _nowId != "") // or something was played since
        {
            _homeResume.Visibility = Visibility.Collapsed;
            return;
        }
        int i = saved.Index;
        if (i < 0 || i >= saved.Tracks.Count) i = 0;
        string title = saved.Tracks[i].Name;
        _homeResumeBtn.Content = string.IsNullOrEmpty(title) ? Loc.S("Home_Resume") : Loc.Format("Home_ResumeFormat", title);
        AutomationProperties.SetName(_homeResumeBtn, Loc.S("Home_Resume"));
        _homeResume.Visibility = Visibility.Visible;
    }

    private async void ResumeSavedSession()
    {
        if (_authInFlight > 0) return;
        _mixAsked++;
        int profile = _profileVersion;
        string listener = _listener;
        bool ok = await Task.Run(() => DeezerCore.SessionResume(listener));
        if (profile != _profileVersion) return;
        if (!ok)
        {
            _ = ShowMessage(Loc.S("Dialog_ResumeFailTitle"), Loc.S("Dialog_ResumeFailBody"));
            await RefreshResumeAction();
            return;
        }
        var tracks = await Task.Run(() => DeezerCore.Queue());
        int idx = await Task.Run(() => DeezerCore.DZQueueIndex());
        if (tracks.Count == 0) return;
        if (profile != _profileVersion) return;
        ++_queueReplacement;
        EndFlow();
        _queue = tracks;
        _queueIndex = idx >= 0 && idx < tracks.Count ? idx : 0;
        // This queue came from the engine, so both already match. Without the flag
        // the cursor is never pushed or adopted again as playback moves on.
        _queueSynced = true;
        _queueSyncIndexGen++;
        SetNowPlaying(_queue[_queueIndex]);
        RearmPreloadAfterQueueEdit();
        RefreshQueuePanel();
        _homeResume.Visibility = Visibility.Collapsed;
    }

    private static void SaveSessionQuiet()
    {
        try { DeezerCore.SessionSave(); } catch { }
    }

    private async void SeedOfflineIds()
    {
        if (_readingBadges || _listener == "") return;
        _readingBadges = true;
        int profile = _profileVersion;
        try
        {
            var snapshot = await ReadOwn(() =>
            {
                long stamp = DeezerCore.DZCacheVersion();
                return (stamp, cache: Wire.ParseCache(DeezerCore.CacheJSON()));
            });
            if (profile != _profileVersion || _listener == "" || snapshot.stamp != DeezerCore.DZCacheVersion()) return;
            _badgeVersion = snapshot.stamp;
            ApplyOfflineCache(snapshot.cache);
        }
        finally { _readingBadges = false; }
    }

    private void ApplyOfflineCache(CacheInfo cache)
    {
        var next = new HashSet<string>();
        foreach (var ct in cache.Tracks)
            if (!string.IsNullOrEmpty(ct.Id)) next.Add(ct.Id);
        if (_offlineIds.SetEquals(next)) return;
        _offlineIds = next;
        ShowRowMarks();
    }

    // ---- radio (song / artist mixes) -----------------------------------------
    private void OnRowStartRadio(object sender, RoutedEventArgs e)
    {
        if ((sender as FrameworkElement)?.Tag is string id && !string.IsNullOrEmpty(id)) StartTrackRadio(id);
    }
    private void StartTrackRadio(string id)
    {
        if (!string.IsNullOrEmpty(id)) StartMix(Loc.S("Radio_SongHeader"), () => DeezerCore.DZTrackMixJSON(id));
    }
    private void StartArtistRadio(string artistId)
    {
        if (!string.IsNullOrEmpty(artistId)) StartMix(Loc.S("Radio_ArtistHeader"), () => DeezerCore.DZArtistMixJSON(artistId));
    }
    // The last one asked for plays, unless the listener has gone elsewhere or asked for
    // something else to play. The page they asked on goes on loading.
    private int _mixAsked;
    private async void StartMix(string title, Func<IntPtr> call)
    {
        if (!_loggedIn || _authInFlight > 0) return;
        var from = (++_mixAsked, _browseGen, _back.Count);
        var tracks = await Task.Run(() => Wire.ParseTracks(DeezerCore.TakeJson(call())));
        if (_authInFlight == 0 && from == (_mixAsked, _browseGen, _back.Count)) LoadRadioResult(title, tracks);
    }
    // Shared: show the mix in the track list and auto-play its head.
    private void LoadRadioResult(string header, List<Track> tracks)
    {
        if (tracks.Count == 0) { _ = ShowMessage(Loc.S("Dialog_RadioFailTitle"), Loc.S("Dialog_RadioFailBody")); return; }
        OpenPage(header, _tracksPage, () =>
        {
            SetCollectionContext(CollectionKind.None, ""); // a mix isn't a downloadable collection
            _tracks = tracks;
            _artGen++;
            FillTrackList(_trackList, _tracks);
        });
        PlayFrom(_tracks, 0);
    }

    // ---- recently played + listening stats (machine-local history) -----------
    private async void LoadRecent()
    {
        if (!_loggedIn) return;
        int gen = ++_browseGen;
        int days = _historyDays;
        var (recent, stats) = await ReadOwn(() => (DeezerCore.HistoryRecent(100), DeezerCore.HistoryStats(days)));
        if (gen != _browseGen) return; // superseded by a newer navigation
        _recentTracks = recent;
        _recentTopTracks = stats.TopTracks;
        _artGen++; // recent/stat rows carry no artwork, but keep the token monotonic

        // Total listening time over the period (hours + minutes).
        long sec = stats.TotalSeconds < 0 ? 0 : stats.TotalSeconds;
        _recentTotalText.Text = Loc.Format("Recent_ListenTimeFormat", sec / 3600, (sec % 3600) / 60);

        FillTrackList(_recentList, _recentTracks);

        // Top tracks: reuse the track-row factory (id-playable). The play count is
        // folded into the artist line since the row has no dedicated stat column.
        _recentTopTracksList.Items.Clear();
        MarksOf(_recentTopTracksList).Clear();
        for (int i = 0; i < _recentTopTracks.Count; i++)
        {
            var ts = _recentTopTracks[i];
            string playsText = Loc.Plural("Plays", ts.Plays);
            _recentTopTracksList.Items.Add(MakeTrackRow(_recentTopTracksList, new Track
            {
                Id = ts.TrackId,
                Name = ts.Title,
                ArtistLine = string.IsNullOrEmpty(ts.Artist) ? playsText : ts.Artist + "  ·  " + playsText,
            }, i));
        }

        // Top artists: a simple non-playable label row (artist + play count).
        _recentTopArtistsList.Items.Clear();
        foreach (var a in stats.TopArtists)
        {
            var g = new Grid { Padding = new Thickness(6, 4, 6, 4), ColumnSpacing = 12 };
            g.ColumnDefinitions.Add(ColStar());
            g.ColumnDefinitions.Add(ColAuto());
            var name = new TextBlock { Text = a.Artist, FontWeight = FontWeights.SemiBold, VerticalAlignment = VerticalAlignment.Center, TextWrapping = TextWrapping.NoWrap, TextTrimming = TextTrimming.CharacterEllipsis };
            Grid.SetColumn(name, 0); g.Children.Add(name);
            var plays = new TextBlock { Text = Loc.Plural("Plays", a.Plays), Style = Themed("SecondaryText"), VerticalAlignment = VerticalAlignment.Center };
            Grid.SetColumn(plays, 1); g.Children.Add(plays);
            _recentTopArtistsList.Items.Add(g);
        }

        _recentEmpty.Visibility = (_recentTracks.Count == 0 && _recentTopTracks.Count == 0 && stats.TopArtists.Count == 0)
            ? Visibility.Visible : Visibility.Collapsed;
        try { _recentScroll.ChangeView(null, 0.0, null); } catch { }
    }
    private void OnRecentTrackClick(object s, ItemClickEventArgs e) { int i = TagIndex(e.ClickedItem); if (i >= 0 && i < _recentTracks.Count) PlayFrom(_recentTracks, i); }
    private void OnRecentTopTrackClick(object s, ItemClickEventArgs e)
    {
        int i = TagIndex(e.ClickedItem);
        if (i < 0 || i >= _recentTopTracks.Count) return;
        var ts = _recentTopTracks[i];
        PlayFrom(new List<Track> { new Track { Id = ts.TrackId, Name = ts.Title, ArtistLine = ts.Artist } }, 0);
    }

    // ---- download an album / playlist (PREMIUM-only batch export) ------------
    // The action bar over the shared track list carries the current collection
    // context so "Download album/playlist" knows what to fetch.
    private enum CollectionKind { None, Album, Playlist }
    private void SetCollectionContext(CollectionKind kind, string id)
    {
        _collectionKind = kind;
        _collectionId = id;
        _saveTarget = null;
        _saveList.Visibility = Visibility.Collapsed;
        if (_tracksActionBar == null) return;
        ShowAlbumLine(kind == CollectionKind.Album ? id : "");
        _addAlbum.Visibility = Visibility.Collapsed;
        SetPageLink(kind switch { CollectionKind.Album => "album", CollectionKind.Playlist => "playlist", _ => "" }, id);
    }
    private void OnDownloadCollection(object sender, RoutedEventArgs e)
    {
        if (_collectionKind == CollectionKind.None || _collectionId == "") return;
        ShowFileExports(_collectionKind == CollectionKind.Album ? "album" : "playlist",
                        _collectionId, _nav.Header as string ?? _collectionId);
    }

    private void OnAddCurrentToPlaylist(object s, RoutedEventArgs e)
    {
        string id = CurrentTrackId();
        if (string.IsNullOrEmpty(id)) { _ = ShowMessage(Loc.S("Dialog_NoTrackTitle"), Loc.S("Dialog_NoTrackBody")); return; }
        ShowAddToPlaylist(id);
    }

    private static string SendPlaylist(string owner, string request) =>
        DeezerCore.TakeJson(DeezerCore.DZPlaylistFormJSON(owner, request));

    private static string AdditionMessage(PlaylistForm form) => form.State switch
    {
        Phase.Writing => Loc.S("Playlist_Saving"),
        Phase.Review => Loc.Format("Playlist_Repeats", form.Repeats),
        Phase.Added => Loc.S("Playlist_Added"),
        Phase.Partial => Loc.S("Playlist_Partial"),
        Phase.SelectionChanged => Loc.S("Playlist_SelectionChanged"),
        Phase.ReadOnly => Loc.S("Playlist_CannotAdd"),
        _ => Loc.S("Library_Unconfirmed"),
    };

    private void ShowAddToPlaylist(string trackId)
    {
        if (!string.IsNullOrEmpty(trackId))
            PickPlaylist(new JsonObject { ["tracks"] = new JsonArray(trackId) });
    }

    private async void PickPlaylist(JsonObject selection)
    {
        if (!_loggedIn || _saving) return;
        string listener = _listener;
        int version = _profileVersion;
        if (listener == "" || _playlistDialog != null) return;
        if (_readingDestinations) return;
        _readingDestinations = true;
        List<Playlist>? plists;
        try
        {
            var shelves = await ReadOwn(() => Wire.ParseLibrary(DeezerCore.TakeJson(DeezerCore.DZLibraryJSON()), listener));
            plists = shelves?.Playlists?.FindAll(p => p.CanEdit);
        }
        catch (Exception) { plists = null; }
        finally { if (version == _profileVersion) _readingDestinations = false; }
        if (version != _profileVersion || listener != _listener || _playlistDialog != null) return;
        if (plists == null)
        {
            await ShowMessage(Loc.S("Dialog_AddFailTitle"), Loc.S("Playlist_Destinations"));
            return;
        }

        var list = new ListView { SelectionMode = ListViewSelectionMode.Single, MaxHeight = 360, MinWidth = 320 };
        list.Items.Add(new TextBlock { Text = Loc.S("Dialog_NewPlaylistItem") }); // index 0
        foreach (var p in plists) list.Items.Add(new TextBlock { Text = p.Name });
        list.SelectedIndex = plists.Count == 0 ? 0 : 1;

        var dlg = new ContentDialog
        {
            XamlRoot = Content.XamlRoot,
            Title = Loc.S("Dialog_AddToPlaylistTitle"),
            Content = list,
            PrimaryButtonText = Loc.S("Btn_Add"),
            CloseButtonText = Loc.S("Btn_Cancel"),
            DefaultButton = ContentDialogButton.Primary,
        };
        _playlistDialog = dlg;
        bool create = false;
        var form = new PlaylistForm(listener, _account.UserId, "", selection, SendPlaylist);
        var message = new TextBlock { TextWrapping = TextWrapping.Wrap, IsTextSelectionEnabled = true };
        bool Current() => version == _profileVersion && listener == _listener && _playlistDialog == dlg;
        void Render()
        {
            bool writing = form.State == Phase.Writing;
            bool review = form.State == Phase.Review;
            dlg.DefaultButton = ContentDialogButton.Close;
            dlg.IsPrimaryButtonEnabled = false;
            dlg.PrimaryButtonText = writing ? Loc.S("Playlist_Saving") : "";
            dlg.SecondaryButtonText = review ? Loc.S("Playlist_Keep") : "";
            dlg.CloseButtonText = writing ? "" : Loc.S(review ? "Btn_Cancel" : "Btn_Close");
            if (!ReferenceEquals(dlg.Content, message)) dlg.Content = message;
            message.Text = AdditionMessage(form);
        }
        async Task Write(Task operation)
        {
            Render();
            await operation;
            if (!Current()) return;
            if (form.State == Phase.Closed) { dlg.Hide(); return; }
            Render();
        }
        dlg.PrimaryButtonClick += async (_, args) =>
        {
            if (!Current() || form.State != Phase.Ready) { args.Cancel = true; return; }
            int index = list.SelectedIndex;
            if (index == 0) { create = true; form.Close(); return; }
            args.Cancel = true;
            if (index < 0 || index > plists.Count) return;
            dlg.Title = plists[index - 1].Name;
            await Write(form.Append(plists[index - 1].Id));
        };
        dlg.SecondaryButtonClick += async (_, args) =>
        {
            args.Cancel = true;
            if (Current() && form.State == Phase.Review) await Write(form.Confirm());
        };
        dlg.Closing += (_, args) => { if (Current() && form.State == Phase.Writing) args.Cancel = true; };
        try { await ShowDialog(dlg); }
        finally
        {
            form.Close();
            if (_playlistDialog == dlg) _playlistDialog = null;
        }
        if (version != _profileVersion || listener != _listener) return;
        if (create) await ShowPlaylistForm(null, selection);
        else if (form.Refresh) LoadPlaylists();
    }

    private bool _readingDestinations;
    private ContentDialog? _playlistDialog;

    private async Task ShowPlaylistForm(Playlist? playlist, JsonObject? selection = null)
    {
        if (!_loggedIn || _saving || _listener == "" || _playlistDialog != null) return;
        if (playlist != null && (!Owns(playlist) || string.IsNullOrEmpty(playlist.Id) || selection != null)) return;
        int version = _profileVersion;
        string listener = _listener;
        var form = new PlaylistForm(listener, _account.UserId, playlist?.Id ?? "", selection, SendPlaylist);

        var name = new TextBox { Header = Loc.S("Dialog_PlaylistNamePlaceholder"), AcceptsReturn = false };
        var description = new TextBox
        {
            Header = Loc.S("Playlist_Description"), AcceptsReturn = true, TextWrapping = TextWrapping.Wrap,
            MinHeight = 88, MaxHeight = 156,
        };
        ScrollViewer.SetVerticalScrollBarVisibility(description, ScrollBarVisibility.Auto);
        var visibility = new ComboBox
        {
            Header = Loc.S("Playlist_Visibility"), HorizontalAlignment = HorizontalAlignment.Stretch,
        };
        string[] modes = { "private", "public", "collaborative" };
        visibility.Items.Add(Loc.S("Playlist_Private"));
        visibility.Items.Add(Loc.S("Playlist_Public"));
        visibility.Items.Add(Loc.S("Playlist_Collaborative"));
        visibility.SelectedIndex = 0;

        var fields = new StackPanel { Spacing = 12 };
        fields.Children.Add(name);
        fields.Children.Add(description);
        fields.Children.Add(visibility);
        var message = new TextBlock { TextWrapping = TextWrapping.Wrap, IsTextSelectionEnabled = true };
        var body = new StackPanel { Spacing = 12 };
        body.Children.Add(message);
        body.Children.Add(fields);
        var dlg = new ContentDialog
        {
            XamlRoot = Content.XamlRoot,
            Title = Loc.S(form.Creating ? "Dialog_NewPlaylistTitle" : "Playlist_Edit"),
            Content = new ScrollViewer { Content = body, VerticalScrollBarVisibility = ScrollBarVisibility.Auto },
            CloseButtonText = Loc.S("Btn_Cancel"),
        };
        _playlistDialog = dlg;
        bool Current() => version == _profileVersion && listener == _listener && _playlistDialog == dlg;
        string loadedDescription = "";

        void EnableSave()
        {
            dlg.IsPrimaryButtonEnabled = form.CanRead ||
                (form.State == Phase.Ready && !string.IsNullOrWhiteSpace(name.Text) &&
                 visibility.SelectedIndex >= 0 && visibility.SelectedIndex < modes.Length);
        }

        void Render()
        {
            var state = form.State;
            bool editable = state == Phase.Ready;
            bool writing = state == Phase.Writing;
            bool terminal = state is Phase.ReadOnly or Phase.Unconfirmed or Phase.Added or Phase.Partial or Phase.SelectionChanged;
            dlg.SecondaryButtonText = state == Phase.Review ? Loc.S("Playlist_Keep") : "";
            if (state == Phase.Review)
            {
                dlg.Title = name.Text;
                dlg.DefaultButton = ContentDialogButton.Close;
            }
            fields.Visibility = (form.Creating || form.HasSnapshot) && (selection == null || editable) ? Visibility.Visible : Visibility.Collapsed;
            // Keep a conflicted draft selectable until an explicit reload succeeds.
            name.IsReadOnly = description.IsReadOnly = !editable;
            visibility.IsEnabled = editable;
            dlg.CloseButtonText = writing ? "" : Loc.S(terminal ? "Btn_Close" : "Btn_Cancel");
            dlg.PrimaryButtonText = state switch
            {
                Phase.Conflict => Loc.S("Playlist_Reload"),
                Phase.Unavailable => Loc.S("Action_Retry"),
                Phase.Ready or Phase.Writing => Loc.S("Btn_Save"),
                _ => "",
            };
            message.Text = state switch
            {
                Phase.Reading => Loc.S("Status_Loading"),
                Phase.Writing => Loc.S("Playlist_Saving"),
                Phase.Conflict => Loc.S("Playlist_Conflict"),
                Phase.Unavailable => Loc.S("Playlist_LoadFailed"),
                Phase.ReadOnly => Loc.S(selection == null ? "Playlist_ReadOnly" : "Playlist_CannotAdd"),
                Phase.Unconfirmed => Loc.S("Library_Unconfirmed"),
                Phase.Review or Phase.Added or Phase.Partial or Phase.SelectionChanged => AdditionMessage(form),
                _ => "",
            };
            message.Visibility = message.Text == "" ? Visibility.Collapsed : Visibility.Visible;
            EnableSave();
        }

        async Task Submit()
        {
            if (!Current()) return;
            bool read = form.CanRead;
            if (!read && (!dlg.IsPrimaryButtonEnabled || form.State != Phase.Ready)) return;
            // WinUI normalizes line endings. Preserve the exact service value on title-only edits.
            string text = form.HasSnapshot && description.Text == loadedDescription ? form.Description : description.Text;
            var operation = read ? form.Read() : form.Save(name.Text, text, modes[visibility.SelectedIndex]);
            Render(); // the state changes synchronously before dispatch
            await operation;
            if (!Current()) return;
            if (form.State == Phase.Closed) { dlg.Hide(); return; }
            if (read && form.State == Phase.Ready)
            {
                name.Text = form.Title;
                description.Text = form.Description;
                loadedDescription = description.Text;
                visibility.SelectedIndex = Array.IndexOf(modes, form.Visibility);
            }
            Render();
        }

        name.TextChanged += (_, _) => EnableSave();
        visibility.SelectionChanged += (_, _) => EnableSave();
        dlg.PrimaryButtonClick += async (_, args) =>
        {
            args.Cancel = true; // one dialog retains the draft across conflict and retry
            await Submit();
        };
        dlg.Closing += (_, args) => { if (Current() && form.State == Phase.Writing) args.Cancel = true; };
        dlg.SecondaryButtonClick += async (_, args) =>
        {
            args.Cancel = true;
            if (!Current() || form.State != Phase.Review) return;
            var operation = form.Confirm();
            Render();
            await operation;
            if (!Current()) return;
            if (form.State == Phase.Closed) { dlg.Hide(); return; }
            Render();
        };
        dlg.Opened += async (_, _) => { if (!form.Creating) await Submit(); };
        Render();
        try { await ShowDialog(dlg); }
        finally
        {
            form.Close();
            if (_playlistDialog == dlg) _playlistDialog = null;
        }
        if (version != _profileVersion || listener != _listener || !form.Refresh) return;
        if (playlist != null && _collectionKind == CollectionKind.Playlist && _collectionId == playlist.Id &&
            ReferenceEquals(_nav.Content, _tracksPage) && form.ConfirmedTitle != "")
            _nav.Header = form.ConfirmedTitle;
        LoadPlaylists();
    }

    private async void OnNewPlaylist(object s, RoutedEventArgs e) => await ShowPlaylistForm(null);

    private async void OnPlaylistDelete(object sender, RoutedEventArgs e)
    {
        if ((sender as FrameworkElement)?.Tag is not Playlist p || !Owns(p)) return;
        string listener = _listener;
        int version = _profileVersion;
        bool yes = await Confirm(Loc.S("Dialog_DeletePlaylistTitle"), Loc.Format("Dialog_DeletePlaylistBodyFormat", p.Name), Loc.S("Btn_Delete"));
        if (!yes) return;
        if (version != _profileVersion) return;
        bool ok = await Task.Run(() => DeezerCore.DZEditPlaylist(listener, "delete", p.Id, "") != 0);
        if (version != _profileVersion) return;
        LoadPlaylists();
        if (!ok) _ = ShowMessage(Loc.S("Dialog_DeleteFailTitle"), Loc.S("Dialog_DeleteFailBody"));
    }

    // Small reusable modal helpers (single-line text entry + yes/no confirm).
    // An optional message is shown above the field (the pairing-code prompt).
    private async Task<string> PromptText(string title, string placeholder, string initial, string message = "")
    {
        var tb = new TextBox { PlaceholderText = placeholder, Text = initial, AcceptsReturn = false };
        UIElement body = tb;
        if (!string.IsNullOrEmpty(message))
        {
            var col = new StackPanel { Spacing = 12 };
            col.Children.Add(new TextBlock { Text = message, TextWrapping = TextWrapping.Wrap });
            col.Children.Add(tb);
            body = col;
        }
        var dlg = new ContentDialog
        {
            XamlRoot = Content.XamlRoot,
            Title = title,
            Content = body,
            PrimaryButtonText = Loc.S("Btn_OK"),
            CloseButtonText = Loc.S("Btn_Cancel"),
            DefaultButton = ContentDialogButton.Primary,
        };
        return await ShowDialog(dlg) == ContentDialogResult.Primary ? tb.Text : "";
    }
    private async Task<bool> Confirm(string title, string body, string okText, bool flow = false)
    {
        var dlg = new ContentDialog
        {
            XamlRoot = Content.XamlRoot,
            Title = title,
            Content = new TextBlock { Text = body, TextWrapping = TextWrapping.Wrap },
            PrimaryButtonText = okText,
            CloseButtonText = Loc.S("Btn_Cancel"),
            DefaultButton = ContentDialogButton.Close,
        };
        return await (flow ? ShowMixDialog(dlg) : ShowDialog(dlg)) == ContentDialogResult.Primary;
    }

    // ---- playback ------------------------------------------------------------
    // State 4 is a dead stream. Replay the current row (episodes included: they
    // sit in this queue and PlayCurrent already sends them through DZPlayEpisode).
    // Anything else is the existing pause toggle, including a Connect forward.
    private void OnPlayPause()
    {
        if (DeezerCore.DZState() == 4)
        {
            PlayCurrent();
            return;
        }
        _ = Task.Run(DeezerCore.DZTogglePause);
    }

    // A connected player of the tailnet plays its own queue: Next and Previous move it
    // there, and it takes no songs from here.
    private bool RefusedByDevice()
    {
        if (!DeezerCore.ConnectedOwnMusic()) return false;
        _ = ShowMessage(Loc.S("Dialog_OwnMusicTitle"), Loc.S("Connect_OwnMusic"));
        return true;
    }

    private void PlayFrom(List<Track> list, int index)
    {
        if (_authInFlight > 0 || RefusedByDevice()) return;
        _mixAsked++;
        _queue = new List<Track>(list);
        _queueIndex = index;
        SyncEngineQueueSet(); // mirror the new queue + cursor into the engine
        PlayCurrent();
    }
    private void PlayCurrent()
    {
        if (_authInFlight > 0 || _queueIndex < 0 || _queueIndex >= _queue.Count || RefusedByDevice()) return;
        var t = _queue[_queueIndex];
        SetNowPlaying(t);
        _updatingSeek = true;
        _seek.Maximum = t.DurationMs > 0 ? t.DurationMs : 1;
        _seek.Value = 0;
        _updatingSeek = false;
        _posText.Text = Wire.TimeText(0);
        _durText.Text = Wire.TimeText(t.DurationMs);
        // Gapless: warm the deterministic next track (real tracks only, never
        // shuffle / repeat-one).
        string nextId = ""; long nextDur = 0;
        if (_settings.Gapless && !t.IsEpisode && HasDeterministicNext(out int n))
        {
            nextId = _queue[n].Id; nextDur = _queue[n].DurationMs;
        }
        DispatchPlay(t.Id, t.DurationMs, t.IsEpisode, nextId, nextDur);
    }
    // Blocking play (then optional preload) chained onto one serialized background
    // task so DZPlay calls reach the engine in click order, plus a generation
    // counter so a play superseded by a faster follow-up click is skipped entirely
    // (otherwise the slower network response wins and arms a stale gapless preload).
    private void DispatchPlay(string id, long dur, bool episode, string nextId, long nextDur)
    {
        int gen = ++_playDispatchGen, profile = _profileVersion;
        _playChain = _playChain.ContinueWith(_ =>
        {
            if (!StillAsked(profile) || gen != Volatile.Read(ref _playDispatchGen)) return; // superseded while queued
            if (episode) DeezerCore.DZPlayEpisode(id, dur); // plain, unencrypted stream
            else DeezerCore.DZPlay(id, dur);                // prepares the stream over the network -> blocks
            if (!StillAsked(profile) || gen != Volatile.Read(ref _playDispatchGen)) return; // superseded mid-play -> its preload is stale
            if (!string.IsNullOrEmpty(nextId)) DeezerCore.DZPreload(nextId, nextDur); // warm next for the gapless swap
        }, TaskScheduler.Default);
    }
    private void DispatchPreload(string id, long dur)
    {
        int gen = _playDispatchGen, profile = _profileVersion; // no new play: preload only while still current
        _playChain = _playChain.ContinueWith(_ =>
        {
            if (!StillAsked(profile) || gen != Volatile.Read(ref _playDispatchGen)) return;
            DeezerCore.DZPreload(id, dur);
        }, TaskScheduler.Default);
    }

    // ---- engine queue sync (GUI queue -> engine) -----------------------------
    // Mirror the GUI queue into the engine so remote controllers see it on /status
    // and the engine can own natural-finish auto-advance (its AdvanceAuto honors
    // DZSetRepeat / DZSetShuffle, which the transport already pushes). Once the
    // cursor is aligned the engine drives finishes itself and DZFinishedCount stops
    // bumping for them -- OnTick polls DZQueueIndex to keep _queueIndex aligned.
    // Podcast-episode queues are NOT mirrored: the engine's advance resolves
    // through the music-stream path, not DZPlayEpisode, so an episode queue clears
    // the engine queue and keeps the GUI's own DZFinishedCount-driven advance.
    private static bool IsEpisodeQueue(List<Track> q)
    {
        foreach (var t in q) if (t.IsEpisode) return true;
        return false;
    }
    // One Track -> the engine's queue-element JSON object (the shape DZQueueSet /
    // DZQueueInsertNext parse; only "id" is required, the rest keep remote /status
    // rows and a re-synced queue fully labelled).
    private static JsonObject TrackToJsonObject(Track t)
    {
        var artists = new JsonArray();
        if (!string.IsNullOrEmpty(t.ArtistId) || !string.IsNullOrEmpty(t.ArtistLine))
            artists.Add(new JsonObject { ["id"] = t.ArtistId, ["name"] = t.ArtistLine });
        return new JsonObject
        {
            ["id"] = t.Id,
            ["name"] = t.Name,
            ["durationMs"] = t.DurationMs,
            ["artistLine"] = t.ArtistLine,
            ["artistId"] = t.ArtistId,
            ["artists"] = artists,
            ["albumName"] = t.AlbumName,
            ["artworkUrl"] = t.ArtworkUrl,
            ["explicit"] = t.IsExplicit,
        };
    }
    private static string BuildQueueJson(List<Track> q)
    {
        var arr = new JsonArray();
        foreach (var t in q) arr.Add(TrackToJsonObject(t));
        return arr.ToJsonString();
    }
    // (Re)build: replace the engine queue + align the cursor. Chained onto
    // _queueChain so set, cursor and granular edits reach the engine in click order.
    private async void SyncEngineQueueSet()
    {
        ++_queueReplacement;
        EndFlow();
        bool episode = IsEpisodeQueue(_queue);
        _queueSynced = !episode && _queue.Count > 0;
        string json = episode ? "[]" : BuildQueueJson(_queue);
        int idx = _queueIndex, profile = _profileVersion;
        _queueSyncIndexGen++;
        _queueSyncPending++;
        Task work = _queueChain.ContinueWith(_ =>
        {
            if (!StillAsked(profile)) return;
            DeezerCore.DZQueueSet(json); // always: replace the engine queue content
            if (!episode && idx >= 0)
                DeezerCore.DZQueueSetIndex(idx);
        }, TaskScheduler.Default);
        _queueChain = work;
        try { await work; }
        catch { }
        finally
        {
            _queueSyncPending--;
            // While casting, DZQueueVersion is the peer's counter. A local mirror
            // must not mark that counter seen, or a peer edit is dropped.
            if (profile == _profileVersion && string.IsNullOrEmpty(DeezerCore.ConnectedDevice()))
                _seenQueueVersion = DeezerCore.DZQueueVersion();
        }
    }
    // Cursor-only: align the engine cursor to the GUI's playing row (music only).
    private async void SyncEngineQueueIndex()
    {
        if (!_queueSynced || _queueIndex < 0) return;
        int idx = _queueIndex, profile = _profileVersion;
        _queueSyncIndexGen++;
        _queueSyncPending++;
        Task work = _queueChain.ContinueWith(_ =>
        {
            if (!StillAsked(profile)) return;
            DeezerCore.DZQueueSetIndex(idx);
        }, TaskScheduler.Default);
        _queueChain = work;
        try { await work; }
        catch { }
        finally { _queueSyncPending--; }
    }
    // The next queue index when advance is deterministic (mirrors Next()'s ordering).
    private bool HasDeterministicNext(out int outIndex)
    {
        outIndex = -1;
        if (_shuffle || _repeat == 2 || _queue.Count == 0) return false;
        int n;
        if (_queueIndex + 1 < _queue.Count) n = _queueIndex + 1;
        else if (_repeat == 1) n = 0;
        else return false;
        if (n < 0 || n >= _queue.Count) return false;
        if (_queue[n].IsEpisode) return false; // episodes don't use the preload swap
        outIndex = n;
        return true;
    }
    // Engine already gaplessly swapped to the preloaded next: advance the UI's
    // queue pointer + now-playing WITHOUT re-issuing play, then warm the new next.
    private void AdvanceUiToPreloaded(int n)
    {
        _queueIndex = n;
        var t = _queue[_queueIndex];
        SetNowPlaying(t);
        _updatingSeek = true;
        _seek.Maximum = t.DurationMs > 0 ? t.DurationMs : 1;
        _seek.Value = 0;
        _updatingSeek = false;
        _posText.Text = Wire.TimeText(0);
        _durText.Text = Wire.TimeText(t.DurationMs);
        if (_settings.Gapless && !t.IsEpisode && HasDeterministicNext(out int n2))
            DispatchPreload(_queue[n2].Id, _queue[n2].DurationMs);
        SyncEngineQueueIndex(); // keep the engine cursor on the promoted row
    }
    // Shows a status such as "Not signed in" where the song title goes.
    private void SetNowStatus(string text)
    {
        _nowTitle.Text = text;
        _nowExplicit.Visibility = Visibility.Collapsed;
    }
    private Track _nowSong = new();
    // The status is over: the song again, or that there is none.
    private void EndNowStatus()
    {
        if (_nowId == "")
        {
            SetNowStatus(Loc.S("Status_NotPlaying"));
            _nowArtist.Text = "";
            return;
        }
        _nowTitle.Text = _nowSong.Name;
        _nowExplicit.Visibility = Shown(_nowSong.IsExplicit);
    }
    private void SetNowPlaying(Track t)
    {
        _nowSong = t;
        _nowId = t.Id; // anchor for the engine-truth poll in OnTick
        _nowIsEpisode = t.IsEpisode;
        RefreshNowCopy();
        ShowRowMarks();
        _nowTitle.Text = t.Name;
        _nowExplicit.Visibility = t.IsExplicit ? Visibility.Visible : Visibility.Collapsed;
        _curArtist = t.ArtistLine;
        _nowArtist.Text = t.ArtistLine;
        _cover.Source = null;
        int token = ++_playGen;
        if (!string.IsNullOrEmpty(t.ArtworkUrl)) _ = LoadArt(_cover, t.ArtworkUrl, token, true);
        // Seed the heart from the liked-ids cache (populated at login / favorites
        // load) so it reflects real library state per track, not a blanket off.
        // Like / add-to-playlist are library-track only, so disable them for episodes.
        if (_likeBtn != null)
        {
            bool liked = !t.IsEpisode && _likedIds.Contains(t.Id);
            _suppressLike = true; _likeBtn.IsChecked = liked; _suppressLike = false;
            _likeBtn.IsEnabled = !t.IsEpisode;
        }
        if (_addBtn != null) _addBtn.IsEnabled = !t.IsEpisode;
        // Download for offline: premium-only and never for podcast episodes. Point the
        // tooltip at the premium requirement when the account can't use it.
        if (_downloadBtn != null)
        {
            _downloadBtn.IsEnabled = _account.Premium && !t.IsEpisode;
            ToolTipService.SetToolTip(_downloadBtn, _account.Premium ? Loc.S("Tooltip_DownloadOffline") : Loc.S("Menu_DownloadRequiresPremium"));
        }
        UpdateSmtcMetadata(t); // push to the OS media overlay / lock screen
    }
    // A natural end whose Next did not move. Manual Next does not call this.
    private void ConsiderAutoplay()
    {
        if (_autoplayOfferOpen || _autoplayBusy) return;
        if (Casting() || DeezerCore.DZSleepTimerEndOfTrack() != 0) return;
        if (_queueIndex < 0 || _queueIndex >= _queue.Count) return;
        if (_queue[_queueIndex].IsEpisode) return;
        string offer = DeezerCore.TakeJson(DeezerCore.DZAutoplayOffer());
        bool engineOffer = !string.IsNullOrEmpty(offer);
        if (engineOffer || (DeezerCore.DZAutoplay() == 0 && DeezerCore.DZAutoplayOffered() == 0))
        {
            AskAutoplay(engineOffer);
            return;
        }
        if (DeezerCore.DZAutoplay() != 0) StartSimilar();
    }

    private async void AskAutoplay(bool engineOffer)
    {
        if (_autoplayOfferOpen) return;
        _autoplayOfferOpen = true;
        var dlg = new ContentDialog
        {
            XamlRoot = Content.XamlRoot,
            Title = Loc.S("Autoplay_Ended"),
            Content = new TextBlock { Text = Loc.S("Autoplay_Question"), TextWrapping = TextWrapping.Wrap },
            PrimaryButtonText = Loc.S("Autoplay_Play"),
            SecondaryButtonText = Loc.S("Autoplay_NotNow"),
            DefaultButton = ContentDialogButton.Primary,
        };
        var res = await ShowDialog(dlg);
        _autoplayOfferOpen = false;
        if (res == ContentDialogResult.None) return;
        if (res == ContentDialogResult.Primary)
        {
            if (engineOffer) DeezerCore.DZAnswerAutoplay(1);
            else
            {
                DeezerCore.DZSetAutoplay(1);
                StartSimilar();
            }
        }
        else DeezerCore.DZAnswerAutoplay(0);
    }

    private void StartSimilar()
    {
        if (_authInFlight > 0 || _autoplayBusy || _queueIndex < 0 || _queueIndex >= _queue.Count) return;
        var seed = _queue[_queueIndex];
        if (seed.IsEpisode || string.IsNullOrEmpty(seed.Id)) return;
        _autoplayBusy = true;
        string seedId = seed.Id;
        int profile = _profileVersion;
        _ = Task.Run(() =>
        {
            var mix = DeezerCore.TrackMix(seedId);
            DispatcherQueue.TryEnqueue(() =>
            {
                _autoplayBusy = false;
                if (_authInFlight > 0 || profile != _profileVersion) return;
                if (_queueIndex < 0 || _queueIndex >= _queue.Count || _queue[_queueIndex].Id != seedId) return;
                var have = new HashSet<string>();
                foreach (var t in _queue) if (!string.IsNullOrEmpty(t.Id)) have.Add(t.Id);
                int at = _queue.Count;
                foreach (var t in mix)
                {
                    if (t == null || string.IsNullOrEmpty(t.Id) || t.IsEpisode || have.Contains(t.Id)) continue;
                    have.Add(t.Id);
                    _queue.Add(t);
                }
                if (_queue.Count == at)
                {
                    _ = ShowMessage(Loc.S("Autoplay_Ended"), Loc.S("Autoplay_None"));
                    return;
                }
                _queueIndex = at;
                SyncEngineQueueSet();
                PlayCurrent();
                if (_queueOpen) RefreshQueuePanel();
            });
        });
    }

    private void Next()
    {
        if (_authInFlight > 0) return;
        if (DeezerCore.ConnectedOwnMusic()) { _ = Task.Run(DeezerCore.DZDeviceNext); return; }
        if (DeferUntilQueueAdopted(Next)) return;
        if (_queue.Count == 0) return;
        if (_shuffle && _queue.Count > 1)
        {
            int n = _queueIndex;
            while (n == _queueIndex) n = _rng.Next(_queue.Count);
            _queueIndex = n;
        }
        else if (_queueIndex + 1 < _queue.Count) { ++_queueIndex; }
        else if (_repeat == 1) { _queueIndex = 0; }
        else { return; }
        PlayCurrent();
        SyncEngineQueueIndex(); // realign the engine cursor to the new row
    }
    private void Prev()
    {
        if (_authInFlight > 0) return;
        if (DeezerCore.ConnectedOwnMusic()) { _ = Task.Run(DeezerCore.DZDevicePrev); return; }
        if (DeferUntilQueueAdopted(Prev)) return;
        if (_queue.Count == 0) return;
        if (_queueIndex > 0) --_queueIndex;
        PlayCurrent();
        SyncEngineQueueIndex();
    }

    // ---- Up-Next queue panel (transport flyout) ------------------------------
    // While _queueSynced (music queues), structural edits are sent to the engine
    // first and the window adopts the engine's resulting snapshot (tracks + cursor)
    // so both always agree -- including when the engine refuses an edit. Episode
    // queues are not mirrored in the engine and mutate _queue / _queueIndex locally.
    // The panel is rebuilt on open and after every edit; OnTick refreshes the
    // highlight live while it is open.
    private void OnQueueFlyoutOpened(object sender, object args) { _queueOpen = true; RefreshQueuePanel(); }
    private void OnQueueFlyoutClosed(object sender, object args) { _queueOpen = false; }

    private bool Casting()
    {
        string conn = DeezerCore.ConnectedDevice();
        if (conn != _castAddr)
        {
            _castAddr = conn;
            _seenQueueVersion = -1;
        }
        return conn.Length > 0;
    }

    private List<Track> ShownQueue => Casting() ? _castQueue : _queue;

    private int ShownQueueIndex => Casting() ? _castQueueIndex : _queueIndex;

    private static string QueueIdSeq(List<Track> rows)
    {
        var ids = new string[rows.Count];
        for (int i = 0; i < rows.Count; i++) ids[i] = rows[i].Id;
        return string.Join("\n", ids);
    }

    private void NoteQueueRefusal()
    {
        _ = ShowMessage(Loc.S("Queue_Title"), Loc.S("Queue_UpdateFailed"));
    }

    private void RefreshQueuePanel()
    {
        if (_queueList == null) return;
        var rows = ShownQueue;
        int cur = ShownQueueIndex;
        _queueRenderedIndex = cur;
        _queueSnapshot = null;
        _queueSaveBtn.IsEnabled = false;
        int focus = TakeQueueFocus();
        _queueList.Items.Clear();
        if (rows.Count == 0)
        {
            _queueStatus.Text = Loc.S("Queue_Empty");
            _queueStatus.Visibility = Visibility.Visible;
            if (_queueClearBtn != null) _queueClearBtn.IsEnabled = false;
            return;
        }
        _queueStatus.Visibility = Visibility.Collapsed;
        if (_queueClearBtn != null) _queueClearBtn.IsEnabled = !Casting() || rows.Count > 1;
        // The engine may have advanced since the last paint. Save the visible order.
        var ids = new JsonArray();
        for (int i = 0; i < rows.Count; i++)
        {
            var track = rows[i];
            _queueList.Items.Add(MakeQueueRow(track, i, rows.Count, cur));
            if (!track.IsEpisode) ids.Add(track.Id);
        }
        _queueProfile = _profileVersion;
        _queueSnapshot = ids;
        _queueSaveBtn.IsEnabled = !Casting() && ids.Count > 0 && _listener != "";
        GiveQueueFocus(focus);
    }

    // One Up-Next row: play-indicator (current) + title/artist + move up/down +
    // remove. Tag carries the queue index (row click jumps to it).
    private UIElement MakeQueueRow(Track t, int index, int count, int currentIndex)
    {
        bool current = index == currentIndex;
        var g = new Grid { Tag = index, Padding = new Thickness(4, 2, 2, 2), ColumnSpacing = 8, MinWidth = 300 };
        g.ColumnDefinitions.Add(ColAuto());   // 0 play indicator
        g.ColumnDefinitions.Add(ColStar());   // 1 title/artist
        g.ColumnDefinitions.Add(ColAuto());   // 2 move up
        g.ColumnDefinitions.Add(ColAuto());   // 3 move down
        g.ColumnDefinitions.Add(ColAuto());   // 4 remove
        if (current)
        {
            var nowIcon = new FontIcon { Glyph = "", FontSize = 12, Style = Themed("AccentIcon"), VerticalAlignment = VerticalAlignment.Center }; // Play
            Grid.SetColumn(nowIcon, 0); g.Children.Add(nowIcon);
        }
        var sp = new StackPanel { VerticalAlignment = VerticalAlignment.Center };
        sp.Children.Add(new TextBlock
        {
            Text = t.Name,
            FontWeight = current ? FontWeights.SemiBold : FontWeights.Normal,
            Style = current ? Themed("AccentText") : null,
            TextWrapping = TextWrapping.NoWrap,
            TextTrimming = TextTrimming.CharacterEllipsis,
        });
        sp.Children.Add(new TextBlock { Text = t.ArtistLine, Style = Themed("SecondaryText"), FontSize = 12, TextWrapping = TextWrapping.NoWrap, TextTrimming = TextTrimming.CharacterEllipsis });
        Grid.SetColumn(sp, 1); g.Children.Add(sp);
        AutomationProperties.SetName(g, SpokenName(t.Name, t.ArtistLine));
        var up = QueueIconButton("", Loc.S("Queue_MoveUp"), index);   // ChevronUp
        up.IsEnabled = index > 0;
        up.Click += OnQueueMoveUp;
        Grid.SetColumn(up, 2); g.Children.Add(up);
        var down = QueueIconButton("", Loc.S("Queue_MoveDown"), index); // ChevronDown
        down.IsEnabled = index < count - 1;
        down.Click += OnQueueMoveDown;
        Grid.SetColumn(down, 3); g.Children.Add(down);
        var rm = QueueIconButton("", Loc.S("Queue_Remove"), index);    // Delete
        rm.IsEnabled = !current;
        rm.Click += OnQueueRemove;
        Grid.SetColumn(rm, 4); g.Children.Add(rm);
        var menu = new MenuFlyout();
        if (!t.IsEpisode && t.Id != "") AddDetailItems(menu, t, true);
        AddCopyItem(menu, t.IsEpisode ? "episode" : "track", t.Id);
        if (menu.Items.Count > 0) g.ContextFlyout = menu;
        return g;
    }
    private static Button QueueIconButton(string glyph, string tip, int index)
    {
        var b = new Button
        {
            Content = new FontIcon { Glyph = glyph, FontSize = 12 },
            Tag = index,
            Padding = new Thickness(6, 2, 6, 2),
            Background = new SolidColorBrush(Microsoft.UI.Colors.Transparent),
            BorderThickness = new Thickness(0),
            VerticalAlignment = VerticalAlignment.Center,
        };
        ToolTipService.SetToolTip(b, tip);
        AutomationProperties.SetName(b, tip);
        return b;
    }

    private void OnQueueRowClick(object s, ItemClickEventArgs e)
    {
        if (_authInFlight > 0 || _queueEditPending > 0) return; // the rows are about to change under this index
        _mixAsked++;
        int i = TagIndex(e.ClickedItem);
        if (Casting())
        {
            if (i < 0 || i >= _castQueue.Count || i == _castQueueIndex) return;
            ApplyEngineQueueEdit(() => DeezerCore.DZQueueJump(i), indexOnly: true);
            return;
        }
        if (i < 0 || i >= _queue.Count || i == _queueIndex) return;
        _queueIndex = i;
        PlayCurrent();
        SyncEngineQueueIndex();  // realign the engine cursor to the jumped row
        RefreshQueuePanel();
    }
    private void OnQueueMoveUp(object s, RoutedEventArgs e)
    {
        int i = TagIndex(s); if (i > 0) MoveQueueItem(i, i - 1);
    }
    private void OnQueueMoveDown(object s, RoutedEventArgs e)
    {
        int i = TagIndex(s); if (i >= 0 && i < ShownQueue.Count - 1) MoveQueueItem(i, i + 1);
    }
    private void OnQueueRemove(object s, RoutedEventArgs e)
    {
        int i = TagIndex(s); if (i >= 0 && i != ShownQueueIndex) RemoveQueueItem(i);
    }

    // Row moves and removals run on the engine, and the window adopts its snapshot,
    // only while this computer plays. While a Connect device plays, the engine
    // forwards those two edits to the device, yet DZQueueJSON still describes the
    // queue kept here: adopting it would bring the row straight back. The window
    // then edits its own queue and pushes it whole, which is never forwarded.
    private bool EngineOwnsRowEdits => _playingFlow == null && _queueSynced && string.IsNullOrEmpty(_connectedAddr);

    // Relocate a queue row. For synced music queues the edit runs on the engine
    // first and the window adopts the engine's resulting snapshot (tracks + cursor).
    private void MoveQueueItem(int from, int to)
    {
        if (_authInFlight > 0) return;
        if (Casting())
        {
            if (_queueEditPending > 0) return;
            if (from < 0 || from >= _castQueue.Count || to < 0 || to >= _castQueue.Count || from == to) return;
            _queueFocus = to;
            ApplyEngineQueueEdit(() => DeezerCore.DZQueueMove(from, to), lockRowEdits: true);
            return;
        }
        if (from < 0 || from >= _queue.Count || to < 0 || to >= _queue.Count || from == to) return;
        if (_queueSynced && _queueEditPending > 0) return;
        if (EngineOwnsRowEdits)
        {
            _queueFocus = to;
            ApplyEngineQueueEdit(() => DeezerCore.DZQueueMove(from, to));
            return;
        }
        var t = _queue[from];
        _queue.RemoveAt(from);
        _queue.Insert(to, t);
        if (from == _queueIndex) _queueIndex = to;
        else if (from < _queueIndex && to >= _queueIndex) _queueIndex--;
        else if (from > _queueIndex && to <= _queueIndex) _queueIndex++;
        _queueFocus = to;
        if (_queueSynced) SyncEngineQueueSet(); // casting: keep the engine's copy in step
        RearmPreloadAfterQueueEdit();
        RefreshQueuePanel();
    }
    // Remove a queued row (never the playing row, which the engine also refuses).
    // For synced music queues the engine executes the removal and its returned
    // snapshot becomes _queue / _queueIndex, so even a race with auto-advance
    // cannot leave the window and engine out of sync.
    private void RemoveQueueItem(int i)
    {
        if (_authInFlight > 0) return;
        if (Casting())
        {
            if (_queueEditPending > 0) return;
            if (i < 0 || i >= _castQueue.Count || i == _castQueueIndex) return;
            _queueFocus = i;
            ApplyEngineQueueEdit(() => DeezerCore.DZQueueRemove(i), lockRowEdits: true);
            return;
        }
        if (i < 0 || i >= _queue.Count || i == _queueIndex) return;
        if (_queueSynced && _queueEditPending > 0) return;
        if (EngineOwnsRowEdits)
        {
            _queueFocus = i;
            ApplyEngineQueueEdit(() => DeezerCore.DZQueueRemove(i));
            return;
        }
        _queue.RemoveAt(i);
        if (i < _queueIndex) _queueIndex--; // cursor slid down under the removed row
        _queueFocus = i;
        if (_queueSynced) SyncEngineQueueSet(); // casting: keep the engine's copy in step
        RearmPreloadAfterQueueEdit();
        RefreshQueuePanel();
    }
    // "Clear queue": drop everything except the currently playing track (keeps
    // playback going), then re-push the trimmed queue to the engine.
    private void OnQueueClear(object s, RoutedEventArgs e)
    {
        if (_authInFlight > 0) return;
        if (DeferUntilQueueAdopted(() => OnQueueClear(s, e))) return;
        if (Casting())
        {
            int n = _castQueue.Count;
            int cur = _castQueueIndex;
            if (n <= 1 && cur >= 0) return;
            ApplyEngineQueueEdit(() =>
            {
                if (cur < 0)
                {
                    for (int i = n - 1; i >= 0; i--) DeezerCore.DZQueueRemove(i);
                }
                else
                {
                    for (int i = n - 1; i > cur; i--) DeezerCore.DZQueueRemove(i);
                }
            });
            return;
        }
        if (_queue.Count == 0) return;
        if (_queueIndex >= 0 && _queueIndex < _queue.Count)
        {
            _queue = new List<Track> { _queue[_queueIndex] };
            _queueIndex = 0;
        }
        else { _queue = new List<Track>(); _queueIndex = -1; }
        SyncEngineQueueSet();
        RearmPreloadAfterQueueEdit();
        RefreshQueuePanel();
    }

    // Track-menu "Play next": insert right after the current row (via the engine's
    // insert-next export); an empty/idle queue just starts the track.
    private void QueuePlayNext(Track t)
    {
        if (_authInFlight > 0 || string.IsNullOrEmpty(t.Id)) return;
        if (Casting())
        {
            if (_castQueue.Count == 0 || _castQueueIndex < 0) { PlayFrom(new List<Track> { t }, 0); return; }
            string js = TrackToJsonObject(t).ToJsonString();
            ApplyEngineQueueEdit(() => DeezerCore.DZQueueInsertNext(js));
            return;
        }
        if (_queue.Count == 0 || _queueIndex < 0) { PlayFrom(new List<Track> { t }, 0); return; }
        if (_queueSynced && _playingFlow == null)
        {
            string js = TrackToJsonObject(t).ToJsonString();
            ApplyEngineQueueEdit(() => DeezerCore.DZQueueInsertNext(js));
            return;
        }
        int at = Math.Min(_queueIndex + 1, _queue.Count);
        _queue.Insert(at, t);
        if (_queueSynced) SyncEngineQueueSet();
        RearmPreloadAfterQueueEdit();
        RefreshQueuePanel();
    }
    // Track-menu "Add to queue": append at the end (no dedicated engine export, so
    // re-push the whole queue); an empty/idle queue just starts the track.
    private void QueueAppend(Track t)
    {
        if (_authInFlight > 0 || string.IsNullOrEmpty(t.Id)) return;
        if (DeferUntilQueueAdopted(() => QueueAppend(t))) return;
        if (Casting())
        {
            if (_castQueue.Count == 0) { PlayFrom(new List<Track> { t }, 0); return; }
            string id = t.Id;
            ApplyEngineQueueEdit(() => DeezerCore.DZQueueAdd(id, 0));
            return;
        }
        if (_queue.Count == 0 || _queueIndex < 0) { PlayFrom(new List<Track> { t }, 0); return; }
        _queue.Add(t);
        SyncEngineQueueSet();
        RearmPreloadAfterQueueEdit();
        RefreshQueuePanel();
    }
    private void OnRowPlayNext(Track t) => QueuePlayNext(t);
    private void OnRowAddToQueue(Track t) => QueueAppend(t);

    // Apply a granular structural edit to the engine queue, then adopt the engine's
    // resulting snapshot (tracks + cursor) so the window never diverges from the
    // engine -- even if the engine refused the edit or shifted its cursor. Chained
    // onto _queueChain so edits run in order; stale completions are ignored if a
    // newer queue operation superseded them.
    //
    // Until the snapshot is adopted, _queue / _queueIndex are the queue from before
    // the edit. Anything that reads them (Next, Previous, a row click, a further row
    // edit, Add to queue, Clear, the auto-advance in OnTick) waits for the adoption:
    // acting on the old rows would start a track the engine no longer has there,
    // and the cursor push that follows would discard this snapshot, leaving window
    // and engine apart with nothing to bring them back together.
    private async void ApplyEngineQueueEdit(Action engineEdit, bool lockRowEdits = false, bool indexOnly = false)
    {
        bool casting = Casting();
        // A cast edit addresses the peer even when this PC's list was never mirrored.
        // A local edit still requires that mirror; otherwise the window mutates itself.
        if (!casting && !_queueSynced) return;
        string before = QueueIdSeq(casting ? _castQueue : _queue);
        int beforeIndex = casting ? _castQueueIndex : _queueIndex;
        int gen = ++_queueSyncIndexGen, profile = _profileVersion;
        _queueSyncPending++;
        // lockRowEdits is the same wait: a row move and every other edit hold
        // the next one until this snapshot is adopted.
        _queueEditPending++;
        if (casting) _castEditInFlight = true;
        Task<QueueSnapshot> work = _queueChain.ContinueWith(_ =>
        {
            if (!StillAsked(profile)) return new QueueSnapshot();
            engineEdit();
            return DeezerCore.QueueSnapshot();
        }, TaskScheduler.Default);
        _queueChain = work;
        try
        {
            var snap = await work;
            if (gen != _queueSyncIndexGen || !snap.Valid) return;
            if (!casting && !_queueSynced) return;
            string after = QueueIdSeq(snap.Tracks);
            bool refused = indexOnly ? (after == before && snap.Index == beforeIndex) : after == before;
            _seenQueueVersion = snap.Version;
            if (refused) _queueFocus = -1; // the song stayed where it was
            if (casting)
            {
                // The snapshot is the peer. Do not copy it over the list this PC sends.
                _castQueue = snap.Tracks;
                _castQueueIndex = snap.Index;
                if (refused) NoteQueueRefusal();
                RefreshQueuePanel();
                return;
            }
            if (refused)
            {
                NoteQueueRefusal();
                return;
            }
            _queue = snap.Tracks;
            if (_queue.Count == 0)
            {
                _queueIndex = -1;
                _queueSynced = false;
            }
            else
            {
                _queueIndex = snap.Index >= 0 && snap.Index < _queue.Count ? snap.Index : -1;
            }
            RearmPreloadAfterQueueEdit();
            RefreshQueuePanel();
        }
        catch
        {
            if (profile == _profileVersion && (casting || _queueSynced)) NoteQueueRefusal();
        }
        finally
        {
            _queueSyncPending--;
            _queueEditPending--;
            if (casting) _castEditInFlight = false;
            RunDeferredQueueActions();
        }
    }
    // Holds back an action that reads the queue while an engine edit awaits adoption
    // (see ApplyEngineQueueEdit). Returns true when the action was put aside; it
    // runs, in click order, as soon as the window has the edited queue.
    private bool DeferUntilQueueAdopted(Action action)
    {
        if (_queueEditPending == 0) return false;
        _afterQueueEdit.Add(action);
        return true;
    }
    private void RunDeferredQueueActions()
    {
        if (_queueEditPending > 0 || _afterQueueEdit.Count == 0) return;
        var run = _afterQueueEdit.ToArray();
        _afterQueueEdit.Clear();
        foreach (var action in run)
        {
            try { action(); }
            catch { }
        }
    }
    // A structural edit can change the deterministic next track: re-arm the gapless
    // preload onto the new next, or drop a now-stale one (DZClearPreload's case).
    private void RearmPreloadAfterQueueEdit()
    {
        if (!_settings.Gapless) return;
        if (HasDeterministicNext(out int n)) DispatchPreload(_queue[n].Id, _queue[n].DurationMs);
        else
        {
            int gen = _playDispatchGen, profile = _profileVersion;
            _playChain = _playChain.ContinueWith(_ =>
            {
                if (StillAsked(profile) && gen == Volatile.Read(ref _playDispatchGen)) DeezerCore.DZClearPreload();
            }, TaskScheduler.Default);
        }
    }

    // ---- offline caching (Download for offline; PREMIUM-ONLY) ----------------
    // A transfer can end after the account changes. Use the engine's next
    // scoped snapshot for the badge rather than trusting a returned track ID.
    private async void DownloadForOffline(string id)
    {
        if (string.IsNullOrEmpty(id)) return;
        if (!_account.Premium)
        {
            ShowOfflineInfo(false, Loc.S("Offline_FailTitle"), Loc.S("Menu_DownloadRequiresPremium"));
            return;
        }
        int profile = _profileVersion;
        string json = await Task.Run(() => StillAsked(profile) ? DeezerCore.DownloadForOffline(id) : "");
        string err = "";
        try
        {
            using var doc = JsonDocument.Parse(string.IsNullOrEmpty(json) ? "{}" : json);
            err = doc.RootElement.Str("error");
        }
        catch { }
        if (profile != _profileVersion) return;
        if (string.IsNullOrEmpty(err))
        {
            SeedOfflineIds();
            ShowOfflineInfo(true, Loc.S("Offline_DoneTitle"), Loc.S("Offline_DoneBody"));
        }
        else ShowOfflineInfo(false, Loc.S("Offline_FailTitle"), err);
    }
    private void ShowOfflineInfo(bool success, string title, string message)
    {
        if (_offlineInfoBar == null) return;
        _offlineInfoBar.Severity = success ? InfoBarSeverity.Success : InfoBarSeverity.Error;
        _offlineInfoBar.Title = title;
        _offlineInfoBar.Message = message;
        _offlineInfoBar.IsOpen = true;
        _offlineInfoTimer ??= CreateOfflineInfoTimer();
        _offlineInfoTimer.Stop();
        _offlineInfoTimer.Start();
    }
    private DispatcherQueueTimer CreateOfflineInfoTimer()
    {
        var t = DispatcherQueue.CreateTimer();
        t.Interval = TimeSpan.FromSeconds(5);
        t.IsRepeating = false;
        t.Tick += (s, _) => { s.Stop(); if (_offlineInfoBar != null) _offlineInfoBar.IsOpen = false; };
        return t;
    }
    private void OnDownloadCurrentOffline(object s, RoutedEventArgs e) => DownloadForOffline(CurrentTrackId());

    // Off-thread like every other blocking DZ* call: when routed over Connect these
    // forward over HTTP (15 s timeout), so they must never run on the dispatcher.
    private async void OnShuffle(object s, RoutedEventArgs e)
    {
        ApplyShuffleDisplay(_shuffleBtn.IsChecked == true);
        _lastTransportTick = Environment.TickCount64; // hold off the engine-truth reconcile briefly
        int on = _shuffle ? 1 : 0;
        // Next is no longer deterministic -> drop any armed gapless preload so a
        // stale next track can't be swapped in (DZClearPreload's documented case).
        bool clearPreload = !HasDeterministicNext(out _);
        await Task.Run(() =>
        {
            DeezerCore.DZSetShuffle(on);
            if (clearPreload) DeezerCore.DZClearPreload();
        });
    }
    private async void OnRepeat(object s, RoutedEventArgs e)
    {
        _repeat = (_repeat + 1) % 3;
        _repeatIcon.Glyph = _repeat == 2 ? "" : ""; // RepeatOne or RepeatAll
        _repeatIcon.Style = _repeat == 0 ? null : Themed("AccentIcon");
        ToolTipService.SetToolTip(_repeatBtn, _repeat == 0 ? Loc.S("Tooltip_RepeatOff") : _repeat == 1 ? Loc.S("Tooltip_RepeatAll") : Loc.S("Tooltip_RepeatOne"));
        AutomationProperties.SetName(_repeatBtn, _repeat == 0 ? Loc.S("Tooltip_RepeatOff") : _repeat == 1 ? Loc.S("Tooltip_RepeatAll") : Loc.S("Tooltip_RepeatOne"));
        _lastTransportTick = Environment.TickCount64; // hold off the engine-truth reconcile briefly
        int mode = _repeat;
        bool clearPreload = !HasDeterministicNext(out _); // repeat-one never preloads; drop a stale one
        await Task.Run(() =>
        {
            DeezerCore.DZSetRepeat(mode);
            if (clearPreload) DeezerCore.DZClearPreload();
        });
    }
    // Reflect a repeat mode (0 off / 1 all / 2 one) on the transport WITHOUT
    // sending a command -- used by the OnTick engine-truth reconcile (and casting).
    // Glyphs are the Segoe MDL2 RepeatOne / RepeatAll (as \u so the source stays
    // ASCII); they match the literal glyphs OnRepeat sets on a local toggle.
    private void ApplyRepeatDisplay(int mode)
    {
        _repeat = mode;
        _repeatIcon.Glyph = mode == 2 ? "" : ""; // RepeatOne / RepeatAll
        _repeatIcon.Style = mode == 0 ? null : Themed("AccentIcon");
        string name = mode == 0 ? Loc.S("Tooltip_RepeatOff") : mode == 1 ? Loc.S("Tooltip_RepeatAll") : Loc.S("Tooltip_RepeatOne");
        ToolTipService.SetToolTip(_repeatBtn, name);
        AutomationProperties.SetName(_repeatBtn, name);
    }
    // Reflect a shuffle state on the toggle without firing OnShuffle (Click is a
    // user-only event; a programmatic IsChecked change never re-invokes it).
    private void ApplyShuffleDisplay(bool on)
    {
        _shuffle = on;
        if (_shuffleBtn.IsChecked != on) _shuffleBtn.IsChecked = on;
    }
    private void OnSeekChanged(object s, RangeBaseValueChangedEventArgs e)
    {
        if (_updatingSeek) return; // programmatic update from the poll tick
        long ms = (long)Math.Round(e.NewValue);
        _posText.Text = Wire.TimeText(ms);
        _lastSeekTick = Environment.TickCount64;
        _pendingSeekMs = ms;
        PumpSeek();
    }
    // Coalescing pump (UI-thread state only): one DZSeek in flight at a time; drag
    // ticks arriving mid-flight collapse into a single trailing call with the
    // latest value, so a slider drag never queues blocking round-trips.
    private async void PumpSeek()
    {
        if (_seekInFlight) { _seekDirty = true; return; }
        _seekInFlight = true;
        do
        {
            _seekDirty = false;
            long ms = _pendingSeekMs;
            await Task.Run(() => DeezerCore.DZSeek(ms));
        } while (_seekDirty);
        _seekInFlight = false;
        _lastSeekTick = Environment.TickCount64; // hold the poll off until after the last commit
    }
    private void OnVolumeChanged(object s, RangeBaseValueChangedEventArgs e)
    {
        if (_updatingVol) return;
        _pendingVolume = e.NewValue / 100.0;
        PumpVolume();
    }
    private async void PumpVolume()
    {
        if (_volInFlight) { _volDirty = true; return; }
        _volInFlight = true;
        do
        {
            _volDirty = false;
            double v = _pendingVolume;
            await Task.Run(() => DeezerCore.DZSetVolume(v));
        } while (_volDirty);
        _volInFlight = false;
    }

    private void EndPlayError()
    {
        _playErrorShown = false;
        _playErrorBar.IsOpen = false;
        ToolTipService.SetToolTip(_playBtn, Loc.S("Tooltip_PlayPause"));
        AutomationProperties.SetName(_playBtn, Loc.S("Tooltip_PlayPause"));
        if (_offlinePlayBtn != null)
        {
            ToolTipService.SetToolTip(_offlinePlayBtn, Loc.S("Tooltip_PlayPause"));
            AutomationProperties.SetName(_offlinePlayBtn, Loc.S("Tooltip_PlayPause"));
        }
    }

    // ---- 300 ms poll: cheap state reads + auto-advance + SMTC push -----------
    private void OnTick(DispatcherQueueTimer sender, object args)
    {
        if ((!_loggedIn && !_offlinePlayback) || _authInFlight > 0) return; // cached songs play without a login
        if (_loggedIn && _listener != "" && !_readingBadges && _badgeVersion != DeezerCore.DZCacheVersion())
            SeedOfflineIds();
        int st = DeezerCore.DZState();
        EpisodeTransport(_nowIsEpisode && st is (1 or 2 or 3) && !Casting());
        ShowSpeed();
        if (ReferenceEquals(_nav.Content, _podcastPage)) _refreshProgress?.Invoke();
        long pos = DeezerCore.DZPositionMS(), dur = DeezerCore.DZDurationMS();
        if (dur > 0)
        {
            if (_seek.Maximum != dur) { _updatingSeek = true; _seek.Maximum = dur; _updatingSeek = false; }
            _durText.Text = Wire.TimeText(dur);
        }
        if (Environment.TickCount64 - _lastSeekTick > 400) // don't fight a live drag
        {
            _updatingSeek = true;
            double v = pos;
            if (dur > 0 && v > dur) v = dur;
            _seek.Value = v;
            _updatingSeek = false;
        }
        _posText.Text = Wire.TimeText(pos);
        if (ReferenceEquals(_nav.Content, _settingsPage)) _settingsTick();
        _playIcon.Glyph = st == 2 ? "\uE769" : "\uE768"; // pause glyph while playing
        // The no-internet screen has its own play/pause button and title line.
        if (_offlinePlayIcon != null) _offlinePlayIcon.Glyph = _playIcon.Glyph;
        // State 4 stays up until the stream is playing or paused again. Loading
        // (1) after Retry keeps the sentence so a slow start does not look fine.
        if (st == 4 && !_playErrorShown)
        {
            _playErrorShown = true;
            _playErrorBar.Message = Loc.S("Play_Failed");
            _playErrorBar.IsOpen = true;
            ToolTipService.SetToolTip(_playBtn, Loc.S("Action_Retry"));
            AutomationProperties.SetName(_playBtn, Loc.S("Action_Retry"));
            if (_offlinePlayBtn != null)
            {
                ToolTipService.SetToolTip(_offlinePlayBtn, Loc.S("Action_Retry"));
                AutomationProperties.SetName(_offlinePlayBtn, Loc.S("Action_Retry"));
            }
        }
        else if (_playErrorShown && (st == 2 || st == 3)) EndPlayError();
        if (_playErrorShown)
        {
            _nowArtist.Text = Loc.S("Play_Failed");
            if (_offlineNowText != null) _offlineNowText.Text = Loc.S("Play_Failed");
        }
        else
        {
            if (_offlineNowText != null)
                _offlineNowText.Text = (_queueIndex >= 0 && _queueIndex < _queue.Count) ? _queue[_queueIndex].Name : "";
            // Show the actual output format next to the artist.
            if (!string.IsNullOrEmpty(_curArtist))
            {
                string f = DeezerCore.Format();
                _nowArtist.Text = string.IsNullOrEmpty(f) ? _curArtist : _curArtist + "   ·   " + f;
            }
        }

        // Preview badge: visible while the current stream is a 30-second sample
        // (loading / playing / paused). Only touch the tree when it actually flips.
        if (_previewBadge != null)
        {
            bool prev = (st == 1 || st == 2 || st == 3) && DeezerCore.IsPreview();
            if (prev != _lastPreview)
            {
                _previewBadge.Visibility = prev ? Visibility.Visible : Visibility.Collapsed;
                _lastPreview = prev;
            }
        }

        // Lyrics page (when open): drive the synced highlight off the same tick,
        // and refetch when the track changes.
        if (_lyricsShown)
        {
            if (_lyrics.IsSynced && _lyricLineBlocks.Count > 0) UpdateLyricsHighlight(pos);
            string cur = CurrentTrackId();
            if (!string.IsNullOrEmpty(cur) && cur != _lyricsTrackId) LoadLyrics(cur);
        }

        // Mirror state to the OS overlay: status on change, timeline ~every 5 s.
        if (_smtc != null)
        {
            MediaPlaybackStatus ps =
                st == 2 ? MediaPlaybackStatus.Playing :
                st == 3 ? MediaPlaybackStatus.Paused :
                st == 1 ? MediaPlaybackStatus.Changing :
                          MediaPlaybackStatus.Stopped;
            if (ps != _lastSmtcStatus) { try { _smtc.PlaybackStatus = ps; } catch { } _lastSmtcStatus = ps; }
            if (++_smtcTimelineTick >= 16) { _smtcTimelineTick = 0; UpdateSmtcTimeline(pos, dur); }
        }

        // Not while an engine queue edit awaits adoption: the advance below would
        // pick its row from the queue as it was before the edit. The next tick
        // sees the same count again.
        int fin = DeezerCore.DZFinishedCount();
        if (fin != _lastFinished && _queueEditPending == 0)
        {
            _lastFinished = fin;
            if (_repeat == 2)
            {
                PlayCurrent(); // repeat-one
            }
            else if (_settings.Gapless && st == 2 && HasDeterministicNext(out int n))
            {
                // The engine kept playing -> it already swapped to the preloaded next.
                // Advance the UI pointer only (no second DZPlay).
                AdvanceUiToPreloaded(n);
            }
            else
            {
                int before = _queueIndex;
                int count = _queue.Count;
                Next(); // normal advance / restart
                // Repeat-all of a single row leaves the index put and already replayed.
                if (_queueIndex == before && _queue.Count == count && _repeat != 1)
                    ConsiderAutoplay();
            }
        }
        int miss = DeezerCore.DZAutoplayMissCount();
        if (miss != _lastAutoplayMiss)
        {
            _lastAutoplayMiss = miss;
            if (miss > 0) _ = ShowMessage(Loc.S("Autoplay_Ended"), Loc.S("Autoplay_None"));
        }

        // Keep the now-playing bar + queue cursor in sync with the engine's actual
        // track. (a) local control-API plays and, over Connect, the remote device's
        // track refresh the bar; (b) when the GUI synced its queue, the engine owns
        // natural-finish advance (DZFinishedCount does NOT bump for those) -> follow
        // its cursor so manual Next/Prev + gapless preload arming stay aligned.
        {
            string json = DeezerCore.NowPlaying();
            string npid = "";
            try
            {
                using var doc = JsonDocument.Parse(string.IsNullOrEmpty(json) ? "{}" : json);
                var obj = doc.RootElement;
                if (obj.ValueKind == JsonValueKind.Object)
                {
                    npid = obj.Str("id");
                    if (!string.IsNullOrEmpty(npid))
                    {
                        bool changed = npid != _engineNowId;
                        _engineNowId = npid;
                        _engineNowArtistId = obj.Str("artistId");
                        if (changed && npid != _nowId) SetNowPlaying(Wire.TrackFromObj(obj));
                    }
                }
            }
            catch { }

            // A content change replaces rows and cursor from one snapshot, even when
            // the cursor did not move. While casting the snapshot is the peer and
            // stays in _castQueue. Adopting it into _queue would stop the album
            // after the one track this PC just sent. Does not start playback.
            bool casting = Casting();
            // A committed Flow append may precede the reply that verifies its prefix.
            if (_queueSyncPending == 0 && !_castEditInFlight && (casting || _playingFlow?.Fetching != true))
            {
                long ver = DeezerCore.DZQueueVersion();
                if (ver != _seenQueueVersion)
                {
                    var snap = DeezerCore.QueueSnapshot();
                    if (snap.Valid)
                    {
                        if (casting)
                        {
                            _castQueue = snap.Tracks;
                            _castQueueIndex = snap.Index;
                        }
                        else
                        {
                            _queue = snap.Tracks;
                            if (_queue.Count == 0)
                            {
                                _queueIndex = -1;
                                _queueSynced = false;
                            }
                            else
                            {
                                _queueIndex = snap.Index >= 0 && snap.Index < _queue.Count ? snap.Index : 0;
                                _queueSynced = !IsEpisodeQueue(_queue);
                            }
                        }
                        _seenQueueVersion = snap.Version;
                        if (_queueOpen) RefreshQueuePanel();
                    }
                }
            }
            // Cursor-only follow. While casting, DZQueueIndex is the peer's row.
            if (!casting && _queueSynced && _queueSyncPending == 0 && !string.IsNullOrEmpty(npid))
            {
                int eidx = DeezerCore.DZQueueIndex();
                if (eidx >= 0 && eidx < _queue.Count && eidx != _queueIndex && _queue[eidx].Id == npid)
                {
                    _queueIndex = eidx;
                    if (_settings.Gapless && HasDeterministicNext(out int gn))
                        DispatchPreload(_queue[gn].Id, _queue[gn].DurationMs);
                }
            }
        }

        // Engine-truth transport reconcile: adopt the engine's repeat/shuffle so the
        // display never drifts and, when casting, mirrors the remote device. Held
        // off briefly after a local toggle so an in-flight (possibly HTTP) command
        // isn't fought by a stale read. OnShuffle/OnRepeat send the command; this
        // reconciles the displayed state.
        if (Environment.TickCount64 - _lastTransportTick > 1200)
        {
            int rep = DeezerCore.GetRepeat();
            if (rep != _repeat) ApplyRepeatDisplay(rep);
            bool shuf = DeezerCore.GetShuffle();
            if (shuf != _shuffle) ApplyShuffleDisplay(shuf);
        }

        ContinueFlow(st);
        // Keep the open Up-Next highlight live. Content changes repaint above;
        // this covers a cursor-only advance.
        if (_queueOpen && ShownQueueIndex != _queueRenderedIndex) RefreshQueuePanel();
    }

    // ---- SystemMediaTransportControls (OS media overlay / media keys) --------
    private void SetupSmtc()
    {
        try
        {
            _smtc = Smtc.GetForWindow(_appHwnd);
            if (_smtc == null) return;
            _smtc.IsEnabled = true;
            _smtc.IsPlayEnabled = true; _smtc.IsPauseEnabled = true;
            _smtc.IsNextEnabled = true; _smtc.IsPreviousEnabled = true;
            _smtc.DisplayUpdater.Type = MediaPlaybackType.Music;
            // Handlers run on a threadpool thread -> marshal to the UI thread, then
            // route into the EXISTING transport logic.
            _smtc.ButtonPressed += OnSmtcButton;
            _smtc.PlaybackPositionChangeRequested += OnSmtcSeek;
        }
        catch { _smtc = null; }
    }

    private void OnSmtcButton(SystemMediaTransportControls s, SystemMediaTransportControlsButtonPressedEventArgs a)
    {
        var btn = a.Button;
        DispatcherQueue.TryEnqueue(() =>
        {
            switch (btn)
            {
                case SystemMediaTransportControlsButton.Play: _ = Task.Run(DeezerCore.DZResume); break;
                case SystemMediaTransportControlsButton.Pause: _ = Task.Run(DeezerCore.DZPause); break;
                case SystemMediaTransportControlsButton.Next: Next(); break;
                case SystemMediaTransportControlsButton.Previous: Prev(); break;
            }
        });
    }

    private void OnSmtcSeek(SystemMediaTransportControls s, PlaybackPositionChangeRequestedEventArgs a)
    {
        long ms = (long)a.RequestedPlaybackPosition.TotalMilliseconds;
        DispatcherQueue.TryEnqueue(() =>
        {
            _lastSeekTick = Environment.TickCount64;
            _updatingSeek = true; _seek.Value = ms; _updatingSeek = false;
            _posText.Text = Wire.TimeText(ms);
            _pendingSeekMs = ms;
            PumpSeek(); // off-thread + coalesced with any slider drag
            UpdateSmtcTimeline(ms, (long)_seek.Maximum);
        });
    }

    private void UpdateSmtcMetadata(Track t)
    {
        if (_smtc == null) return;
        try
        {
            var du = _smtc.DisplayUpdater;
            du.Type = MediaPlaybackType.Music;
            var mp = du.MusicProperties;
            mp.Title = t.Name;
            mp.Artist = t.ArtistLine;
            mp.AlbumTitle = t.AlbumName;
            if (!string.IsNullOrEmpty(t.ArtworkUrl))
            {
                try { du.Thumbnail = RandomAccessStreamReference.CreateFromUri(new Uri(t.ArtworkUrl)); } catch { }
            }
            du.Update();
            _smtc.PlaybackStatus = MediaPlaybackStatus.Playing;
            _lastSmtcStatus = MediaPlaybackStatus.Playing;
            UpdateSmtcTimeline(0, t.DurationMs);
            _smtcTimelineTick = 0;
        }
        catch { }
    }

    private void UpdateSmtcTimeline(long posMs, long durMs)
    {
        if (_smtc == null) return;
        try
        {
            var tl = new SystemMediaTransportControlsTimelineProperties();
            var end = TimeSpan.FromMilliseconds(durMs > 0 ? durMs : 0);
            tl.StartTime = TimeSpan.Zero;
            tl.EndTime = end;
            tl.Position = TimeSpan.FromMilliseconds(posMs < 0 ? 0 : posMs);
            tl.MinSeekTime = TimeSpan.Zero;
            tl.MaxSeekTime = end;
            _smtc.UpdateTimelineProperties(tl);
        }
        catch { }
    }

    // ---- tray icon + close-to-tray (background playback) ---------------------
    // Creates the message-only callback window and registers the notification
    // icon, validating both calls. Returns true only when the tray icon is live
    // and can deliver Restore / Quit callbacks.
    private bool SetupTray()
    {
        RemoveTray();
        IntPtr msgHwnd = IntPtr.Zero;
        IntPtr hIcon = IntPtr.Zero;
        bool iconOwned = false;
        try
        {
            s_instance = this;
            s_trayProc ??= TrayWndProc; // keep the delegate alive for the lifetime of the window class
            IntPtr hInst = NativeMethods.GetModuleHandleW(null);
            var wc = new NativeMethods.WNDCLASSEXW
            {
                cbSize = (uint)System.Runtime.InteropServices.Marshal.SizeOf<NativeMethods.WNDCLASSEXW>(),
                lpfnWndProc = System.Runtime.InteropServices.Marshal.GetFunctionPointerForDelegate(s_trayProc),
                hInstance = hInst,
                lpszClassName = "OpenDeezerTrayWnd",
            };
            ushort atom = NativeMethods.RegisterClassExW(ref wc);
            if (atom == 0 && System.Runtime.InteropServices.Marshal.GetLastWin32Error() != NativeMethods.ERROR_CLASS_ALREADY_EXISTS)
                return false;

            msgHwnd = NativeMethods.CreateWindowExW(0, "OpenDeezerTrayWnd", "OpenDeezerTray", 0,
                0, 0, 0, 0, NativeMethods.HWND_MESSAGE, IntPtr.Zero, hInst, IntPtr.Zero);
            if (msgHwnd == IntPtr.Zero) return false;

            (hIcon, iconOwned) = LoadAppIcon();
            uint flags = NativeMethods.NIF_MESSAGE | NativeMethods.NIF_TIP;
            if (hIcon != IntPtr.Zero) flags |= NativeMethods.NIF_ICON;
            var nid = new NativeMethods.NOTIFYICONDATAW
            {
                cbSize = (uint)System.Runtime.InteropServices.Marshal.SizeOf<NativeMethods.NOTIFYICONDATAW>(),
                hWnd = msgHwnd,
                uID = NativeMethods.TRAY_UID,
                uFlags = flags,
                uCallbackMessage = NativeMethods.WM_TRAYCALLBACK,
                hIcon = hIcon,
                szTip = "OpenDeezer",
                szInfo = "",       // ByValTStr fields can't marshal null
                szInfoTitle = "",
            };
            if (!NativeMethods.Shell_NotifyIconW(NativeMethods.NIM_ADD, ref nid))
            {
                NativeMethods.DestroyWindow(msgHwnd);
                if (iconOwned && hIcon != IntPtr.Zero) NativeMethods.DestroyIcon(hIcon);
                return false;
            }
            _nid = nid;
            _msgHwnd = msgHwnd;
            _trayIcon = hIcon;
            _trayIconOwned = iconOwned;
            _trayAdded = true;
            return true;
        }
        catch
        {
            if (msgHwnd != IntPtr.Zero) { try { NativeMethods.DestroyWindow(msgHwnd); } catch { } }
            if (iconOwned && hIcon != IntPtr.Zero) { try { NativeMethods.DestroyIcon(hIcon); } catch { } }
            _msgHwnd = IntPtr.Zero;
            _trayIcon = IntPtr.Zero;
            _trayIconOwned = false;
            _trayAdded = false;
            return false;
        }
    }

    // Confirms that a live tray icon + message window exist right now (retrying
    // registration if startup failed or Explorer restarted). OnClosing only hides
    // the window when this returns true.
    private bool EnsureTrayReady()
    {
        if (_trayAdded && _msgHwnd != IntPtr.Zero && NativeMethods.IsWindow(_msgHwnd))
        {
            try
            {
                // NIM_MODIFY succeeds when the shell still holds this icon and
                // returns false after an Explorer restart.
                if (NativeMethods.Shell_NotifyIconW(NativeMethods.NIM_MODIFY, ref _nid))
                    return true;
                if (NativeMethods.Shell_NotifyIconW(NativeMethods.NIM_ADD, ref _nid))
                    return true;
            }
            catch { }
            RemoveTray();
            return false;
        }
        return SetupTray();
    }

    private static (IntPtr Icon, bool Owned) LoadAppIcon()
    {
        try
        {
            var exe = Environment.ProcessPath;
            if (!string.IsNullOrEmpty(exe))
            {
                IntPtr h = NativeMethods.ExtractIconW(NativeMethods.GetModuleHandleW(null), exe, 0);
                if (h != IntPtr.Zero && h.ToInt64() != 1) return (h, true); // 1 => file has no icons
            }
        }
        catch { }
        return (NativeMethods.LoadIconW(IntPtr.Zero, NativeMethods.IDI_APPLICATION), false);
    }

    private void RemoveTray()
    {
        if (_trayAdded)
        {
            try { NativeMethods.Shell_NotifyIconW(NativeMethods.NIM_DELETE, ref _nid); } catch { }
            _trayAdded = false;
        }
        if (_msgHwnd != IntPtr.Zero)
        {
            try { NativeMethods.DestroyWindow(_msgHwnd); } catch { }
            _msgHwnd = IntPtr.Zero;
        }
        if (_trayIconOwned && _trayIcon != IntPtr.Zero)
        {
            try { NativeMethods.DestroyIcon(_trayIcon); } catch { }
        }
        _nid = default;
        _trayIcon = IntPtr.Zero;
        _trayIconOwned = false;
    }

    private void RestoreWindow()
    {
        try { AppWindow.Show(); Activate(); NativeMethods.SetForegroundWindow(_appHwnd); } catch { }
    }

    private void ShowTrayMenu()
    {
        if (_msgHwnd == IntPtr.Zero) return;
        IntPtr menu = NativeMethods.CreatePopupMenu();
        if (menu == IntPtr.Zero) return;
        NativeMethods.AppendMenuW(menu, NativeMethods.MF_STRING, (IntPtr)NativeMethods.MENU_RESTORE, Loc.S("Tray_Open"));
        NativeMethods.AppendMenuW(menu, NativeMethods.MF_SEPARATOR, IntPtr.Zero, null);
        NativeMethods.AppendMenuW(menu, NativeMethods.MF_STRING, (IntPtr)NativeMethods.MENU_QUIT, Loc.S("Tray_Quit"));
        NativeMethods.GetCursorPos(out var p);
        NativeMethods.SetForegroundWindow(_msgHwnd); // so the menu dismisses on focus loss
        NativeMethods.TrackPopupMenu(menu, NativeMethods.TPM_RIGHTBUTTON, p.X, p.Y, 0, _msgHwnd, IntPtr.Zero);
        NativeMethods.DestroyMenu(menu);
    }

    private void QuitApp()
    {
        SaveSessionQuiet();
        _quitting = true;
        LeaveFileExports();
        RemoveTray();
        if (_smtc != null) { try { _smtc.IsEnabled = false; } catch { } }
        try { Application.Current.Exit(); } catch { }
    }

    // Close button: honor close-to-tray only when a working tray icon exists to
    // restore or quit the app; otherwise fall through to a normal close.
    private void OnClosing(AppWindow sender, AppWindowClosingEventArgs args)
    {
        SaveSessionQuiet();
        LeaveFileExports();
        if (_quitting) { LeaveSavedLists(); return; }
        if (_settings.CloseToTray && EnsureTrayReady())
        {
            args.Cancel = true;
            try { AppWindow.Hide(); } catch { }
        }
        else
        {
            LeaveSavedLists();
            RemoveTray(); // real close -> let the process exit
        }
    }

    // Single-instance routing: the app has exactly one MainWindow, so the static
    // WndProc forwards to it (no GWLP_USERDATA / GCHandle juggling required).
    private static MainWindow? s_instance;
    private static NativeMethods.WndProcDelegate? s_trayProc;
    private static IntPtr TrayWndProc(IntPtr hWnd, uint msg, IntPtr wParam, IntPtr lParam)
    {
        var self = s_instance;
        if (self != null && msg == NativeMethods.WM_TRAYCALLBACK)
        {
            int evt = (int)(lParam.ToInt64() & 0xFFFF); // LOWORD(lParam)
            switch (evt)
            {
                case NativeMethods.WM_LBUTTONDBLCLK: self.RestoreWindow(); break;
                case NativeMethods.WM_RBUTTONUP:
                case NativeMethods.WM_CONTEXTMENU: self.ShowTrayMenu(); break;
            }
            return IntPtr.Zero;
        }
        if (self != null && msg == NativeMethods.WM_COMMAND)
        {
            int cmd = (int)(wParam.ToInt64() & 0xFFFF); // LOWORD(wParam)
            switch (cmd)
            {
                case NativeMethods.MENU_RESTORE: self.RestoreWindow(); break;
                case NativeMethods.MENU_QUIT: self.QuitApp(); break;
            }
            return IntPtr.Zero;
        }
        return NativeMethods.DefWindowProcW(hWnd, msg, wParam, lParam);
    }

    // ---- dialogs -------------------------------------------------------------
    // Guard ShowAsync (WinUI permits only one ContentDialog open at a time).
    private ContentDialog? _dialog; // the open one: it closes when the listener changes
    private async Task<ContentDialogResult> ShowDialog(ContentDialog dlg)
    {
        dlg.FlowDirection = Loc.FlowDirection; // mirror every dialog for RTL languages (Arabic)
        var before = _dialog;
        _dialog = dlg;
        try { return await dlg.ShowAsync(); }
        catch { return ContentDialogResult.None; } // before is still open
        finally { if (_dialog == dlg) _dialog = before; }
    }

    private Task ShowMessage(string title, string body)
    {
        var dlg = new ContentDialog
        {
            XamlRoot = Content.XamlRoot,
            Title = title,
            Content = new TextBlock { Text = body, TextWrapping = TextWrapping.Wrap },
            CloseButtonText = Loc.S("Btn_OK"),
        };
        return ShowDialog(dlg);
    }

    // 10-band equalizer + mono downmix. Everything applies LIVE via DZSetEQJSON
    // partial updates and the ENGINE owns state + persistence (eq.json debounced
    // engine-side), so this app stores nothing.
    private FrameworkElement BuildEqualizer(EQState eq)
    {
        bool updatingEq = false; // programmatic slider/combo writes (mirrors _updatingSeek)

        // Coalescing pump like PumpSeek: one DZSetEQJSON in flight at a time; drag
        // ticks arriving mid-flight collapse into a single trailing call per band
        // (+ preamp), so a slider drag never queues blocking round-trips.
        var pendingBand = new double?[10];
        double? pendingPreamp = null;
        bool eqInFlight = false;
        async void PumpEq()
        {
            if (eqInFlight) return;
            eqInFlight = true;
            while (true)
            {
                string payload = "";
                for (int i = 0; i < pendingBand.Length; i++)
                {
                    if (pendingBand[i] is double g)
                    {
                        pendingBand[i] = null;
                        payload = new JsonObject { ["band"] = new JsonObject { ["index"] = i, ["gainDb"] = g } }.ToJsonString();
                        break;
                    }
                }
                if (payload.Length == 0 && pendingPreamp is double pa)
                {
                    pendingPreamp = null;
                    payload = new JsonObject { ["preampDb"] = pa }.ToJsonString();
                }
                if (payload.Length == 0) break;
                await Task.Run(() => DeezerCore.DZSetEQJSON(payload));
            }
            eqInFlight = false;
        }

        var sp = new StackPanel { Spacing = 16 };
        string Db(double v) => Loc.Format("EQ_DbFormat", v.ToString("+0.#;-0.#;0", CultureInfo.CurrentCulture));

        // Preset picker: engine preset ids + a display-only "Custom" entry the
        // combo snaps to when any band is edited by hand (the engine does the
        // same flip on its side automatically).
        var presetCombo = new ComboBox { HorizontalAlignment = HorizontalAlignment.Stretch, IsEnabled = eq.Enabled };
        foreach (var name in eq.Presets) presetCombo.Items.Add(Wire.PresetLabel(name));
        int customIdx = presetCombo.Items.Count;
        presetCombo.Items.Add(Loc.S("EQ_Custom"));
        int selPreset = eq.Presets.IndexOf(eq.Preset);
        presetCombo.SelectedIndex = selPreset >= 0 ? selPreset : customIdx;

        // 10 vertical band sliders (-12..+12 dB, 0.5 dB steps) over Hz labels.
        // Grid is a Panel (no IsEnabled); wrap it in a ContentControl — a Control —
        // so the whole band strip can be greyed out when the EQ is off.
        var bandGrid = new Grid();
        var bandGroup = new ContentControl
        {
            Content = bandGrid,
            IsEnabled = eq.Enabled,
            HorizontalContentAlignment = HorizontalAlignment.Stretch,
        };
        var bandSliders = new Slider[10];
        for (int i = 0; i < bandSliders.Length; i++)
        {
            bandGrid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            var s = new Slider
            {
                Orientation = Orientation.Vertical,
                Minimum = -12,
                Maximum = 12,
                StepFrequency = 0.5,
                Height = 140,
                Value = i < eq.GainsDb.Length ? eq.GainsDb[i] : 0,
                HorizontalAlignment = HorizontalAlignment.Center,
            };
            AutomationProperties.SetName(s, Wire.BandText(i < eq.Bands.Length ? eq.Bands[i] : 0) + " Hz");
            int idx = i;
            var gain = new TextBlock { Text = Db(s.Value), FontSize = 11, HorizontalAlignment = HorizontalAlignment.Center };
            s.ValueChanged += (_, e) =>
            {
                gain.Text = Db(e.NewValue);
                if (updatingEq) return;
                pendingBand[idx] = e.NewValue;
                // A manual band edit flips the engine preset to "custom"; mirror it.
                updatingEq = true;
                presetCombo.SelectedIndex = customIdx;
                updatingEq = false;
                PumpEq();
            };
            bandSliders[i] = s;
            var col = new StackPanel { Spacing = 4, HorizontalAlignment = HorizontalAlignment.Center };
            col.Children.Add(gain);
            col.Children.Add(s);
            col.Children.Add(new TextBlock
            {
                Text = Wire.BandText(i < eq.Bands.Length ? eq.Bands[i] : 0),
                FontSize = 11,
                Style = Themed("SecondaryText"),
                HorizontalAlignment = HorizontalAlignment.Center,
            });
            Grid.SetColumn(col, i);
            bandGrid.Children.Add(col);
        }

        // Preamp: overall output trim under the bands (same -12..+12 range).
        var preampSlider = new Slider
        {
            Minimum = -12,
            Maximum = 12,
            StepFrequency = 0.5,
            Value = eq.PreampDb,
            IsEnabled = eq.Enabled,
        };
        AutomationProperties.SetName(preampSlider, Loc.S("EQ_Preamp"));
        var preampText = new TextBlock { Text = Loc.S("EQ_Preamp") + " · " + Db(eq.PreampDb), FontWeight = FontWeights.SemiBold };
        preampSlider.ValueChanged += (_, e) =>
        {
            preampText.Text = Loc.S("EQ_Preamp") + " · " + Db(e.NewValue);
            if (updatingEq) return;
            pendingPreamp = e.NewValue;
            PumpEq();
        };

        var enable = new ToggleSwitch
        {
            OnContent = Loc.S("EQ_EnableOn"),
            OffContent = Loc.S("EQ_EnableOff"),
            IsOn = eq.Enabled,
            IsEnabled = eq.Presets.Count > 0, // no player before the login
        };
        var reset = new Button { Content = Loc.S("EQ_Reset"), IsEnabled = eq.Enabled };
        AutomationProperties.SetName(enable, Loc.S("Settings_Equalizer"));
        AutomationProperties.SetName(presetCombo, Loc.S("EQ_Preset"));
        enable.Toggled += async (_, _) =>
        {
            bool on = enable.IsOn;
            presetCombo.IsEnabled = on;
            bandGroup.IsEnabled = on;
            preampSlider.IsEnabled = on;
            reset.IsEnabled = on;
            string payload = new JsonObject { ["enabled"] = on }.ToJsonString();
            await Task.Run(() => DeezerCore.DZSetEQJSON(payload));
        };

        // Mono downmix is independent of the EQ enable (never greyed with it).
        var mono = new ToggleSwitch
        {
            OnContent = Loc.S("EQ_MonoOn"),
            OffContent = Loc.S("EQ_MonoOff"),
            IsOn = eq.Mono,
        };
        AutomationProperties.SetName(mono, Loc.S("EQ_MonoAudio"));
        mono.Toggled += async (_, _) =>
        {
            string payload = new JsonObject { ["mono"] = mono.IsOn }.ToJsonString();
            await Task.Run(() => DeezerCore.DZSetEQJSON(payload));
        };

        // A preset rewrites every band, so re-read the state and move the sliders.
        async void Replace(JsonObject change)
        {
            Array.Clear(pendingBand);
            pendingPreamp = null;
            string payload = change.ToJsonString();
            var st = await Task.Run(() =>
            {
                DeezerCore.DZSetEQJSON(payload);
                return DeezerCore.EQ();
            });
            updatingEq = true;
            for (int i = 0; i < bandSliders.Length && i < st.GainsDb.Length; i++) bandSliders[i].Value = st.GainsDb[i];
            preampSlider.Value = st.PreampDb;
            int preset = st.Presets.IndexOf(st.Preset);
            presetCombo.SelectedIndex = preset >= 0 ? preset : customIdx;
            updatingEq = false;
        }
        presetCombo.SelectionChanged += (_, _) =>
        {
            if (updatingEq) return;
            int pi = presetCombo.SelectedIndex;
            if (pi < 0 || pi >= eq.Presets.Count) return; // "Custom" is a state, not a choice
            Replace(new JsonObject { ["preset"] = eq.Presets[pi] });
        };
        reset.Click += (_, _) => Replace(new JsonObject { ["preampDb"] = 0, ["preset"] = "flat" });

        var psec = new StackPanel { Spacing = 4 };
        psec.Children.Add(new TextBlock { Text = Loc.S("EQ_Preset"), FontWeight = FontWeights.SemiBold });
        var presetRow = new Grid { ColumnSpacing = 8 };
        presetRow.ColumnDefinitions.Add(ColStar());
        presetRow.ColumnDefinitions.Add(ColAuto());
        presetRow.Children.Add(presetCombo);
        Grid.SetColumn(reset, 1); presetRow.Children.Add(reset);
        psec.Children.Add(presetRow);

        var pasec = new StackPanel { Spacing = 4 };
        pasec.Children.Add(preampText);
        pasec.Children.Add(preampSlider);

        var msec = new StackPanel { Spacing = 4 };
        msec.Children.Add(new TextBlock { Text = Loc.S("EQ_MonoAudio"), FontWeight = FontWeights.SemiBold });
        msec.Children.Add(mono);

        sp.Children.Add(enable);
        sp.Children.Add(psec);
        sp.Children.Add(bandGroup);
        sp.Children.Add(pasec);
        sp.Children.Add(msec);
        return sp;
    }

    private async void ShowPhoneRemote()
    {
        int profile = _profileVersion;
        // Read current enabled state off-thread so the dialog opens without blocking.
        string initInfo = await Task.Run(() => DeezerCore.WebRemoteInfo());
        bool initOn = false;
        try
        {
            using var initDoc = JsonDocument.Parse(string.IsNullOrEmpty(initInfo) ? "{}" : initInfo);
            initOn = initDoc.RootElement.Bool("enabled");
        }
        catch { }

        var sp = new StackPanel { Spacing = 16, MinWidth = 360 };

        sp.Children.Add(new TextBlock
        {
            Text = Loc.S("PhoneRemote_Instructions"),
            TextWrapping = TextWrapping.Wrap,
            Style = Themed("SecondaryText"),
        });

        var tog = new ToggleSwitch
        {
            IsOn = initOn,
            OnContent = Loc.S("PhoneRemote_On"),
            OffContent = Loc.S("PhoneRemote_Off"),
        };
        sp.Children.Add(tog);

        // QR code image (512x512 PNG from the engine, displayed at 220x220).
        var qrImg = new Image
        {
            Width = 220,
            Height = 220,
            HorizontalAlignment = HorizontalAlignment.Center,
            Margin = new Thickness(0, 8, 0, 0),
        };
        // 6-digit pairing code: large, monospace, spaced for legibility.
        var codeBlock = new TextBlock
        {
            FontFamily = new FontFamily("Consolas"),
            FontSize = 40,
            FontWeight = FontWeights.Bold,
            HorizontalAlignment = HorizontalAlignment.Center,
            CharacterSpacing = 400,
        };
        var urlBlock = new TextBlock
        {
            FontSize = 12,
            Style = Themed("SecondaryText"),
            HorizontalAlignment = HorizontalAlignment.Center,
            TextWrapping = TextWrapping.Wrap,
            TextAlignment = TextAlignment.Center,
        };
        var infoPanel = new StackPanel
        {
            Spacing = 6,
            Visibility = initOn ? Visibility.Visible : Visibility.Collapsed,
        };
        infoPanel.Children.Add(qrImg);
        infoPanel.Children.Add(codeBlock);
        infoPanel.Children.Add(urlBlock);
        sp.Children.Add(infoPanel);

        // Populate immediately when the server is already running.
        if (initOn) await LoadPhoneRemoteInfo(qrImg, codeBlock, urlBlock);
        if (profile != _profileVersion) return; // the code would pair with the one before

        tog.Toggled += async (_, _) =>
        {
            bool on = tog.IsOn;
            await Task.Run(() => DeezerCore.DZWebRemoteSetEnabled(on ? 1 : 0));
            if (on)
            {
                await LoadPhoneRemoteInfo(qrImg, codeBlock, urlBlock);
                infoPanel.Visibility = Visibility.Visible;
            }
            else
            {
                infoPanel.Visibility = Visibility.Collapsed;
            }
        };

        var dlg = new ContentDialog
        {
            XamlRoot = Content.XamlRoot,
            Title = Loc.S("Nav_PhoneRemote"),
            Content = sp,
            CloseButtonText = Loc.S("Btn_Close"),
        };
        await ShowDialog(dlg);
    }

    // Fetch QR PNG + info JSON off-thread, then populate the Phone Remote dialog
    // controls on the UI thread. Mirrors the InMemoryRandomAccessStream path in LoadArt.
    private async Task LoadPhoneRemoteInfo(Image qrImg, TextBlock codeBlock, TextBlock urlBlock)
    {
        var (info, qrBytes) = await Task.Run(() => (DeezerCore.WebRemoteInfo(), DeezerCore.WebRemoteQRPng()));
        string code = "", url = "";
        try
        {
            using var doc = JsonDocument.Parse(string.IsNullOrEmpty(info) ? "{}" : info);
            var o = doc.RootElement;
            code = o.Str("code");
            string connectCode = o.Str("connectCode");
            if (connectCode.Length > 0) code += "\n" + Loc.Format("PhoneRemote_ConnectCodeFormat", connectCode);
            url = o.Str("url");
        }
        catch { }
        codeBlock.Text = code;
        urlBlock.Text = url;
        if (qrBytes.Length > 0)
        {
            try
            {
                var stream = new InMemoryRandomAccessStream();
                var writer = new DataWriter(stream);
                writer.WriteBytes(qrBytes);
                await writer.StoreAsync();
                writer.DetachStream();
                stream.Seek(0);
                var bmp = new BitmapImage();
                qrImg.Source = bmp;
                await bmp.SetSourceAsync(stream);
            }
            catch { }
        }
    }

    private async void ShowAbout()
    {
        var sp = new StackPanel { Spacing = 8 };
        sp.Children.Add(new TextBlock { Text = "OpenDeezer 4.1.2", FontSize = 22, FontWeight = FontWeights.SemiBold, Style = Themed("AccentText") }); // brand + version: not localized
        sp.Children.Add(new TextBlock { Text = Loc.S("About_Tagline"), TextWrapping = TextWrapping.Wrap });
        sp.Children.Add(new TextBlock
        {
            TextWrapping = TextWrapping.Wrap,
            Text = Loc.S("About_Description"),
        });
        if (_account.LoggedIn && !string.IsNullOrEmpty(_account.Name))
            sp.Children.Add(new TextBlock { Text = Loc.Format("About_SignedInFormat", _account.Name, _account.Offer), TextWrapping = TextWrapping.Wrap, FontWeight = FontWeights.SemiBold });
        sp.Children.Add(new TextBlock { Text = Loc.S("About_Credits"), Style = Themed("SecondaryText") });

        var dlg = new ContentDialog
        {
            XamlRoot = Content.XamlRoot,
            Title = Loc.S("About_Title"),
            Content = sp,
            CloseButtonText = Loc.S("Btn_Close"),
        };
        await ShowDialog(dlg);
    }

    // ---- members -------------------------------------------------------------
    private readonly Random _rng = new();
    private DispatcherQueueTimer _timer = null!;

    // Update check (see BuildUpdateBar / StartBackgroundUpdateCheck).
    private InfoBar _updateBar = null!;
    private string _updateUrl = "";

    private NavigationView _nav = null!;
    private NavigationViewItem _homeItem = null!, _likedItem = null!, _flowItem = null!, _playlistsItem = null!, _chartsItem = null!, _exploreItem = null!,
                               _podcastsItem = null!, _recentItem = null!, _searchItem = null!, _accountItem = null!, _settingsItem = null!,
                               _phoneRemoteItem = null!, _aboutItem = null!;
    private NavigationViewItem? _lastContentItem; // null until the first content page is opened

    private UIElement _tracksPage = null!, _playlistsPage = null!, _searchPage = null!;
    private ListView _trackList = null!, _searchTrackList = null!;
    private GridView _playlistGrid = null!, _searchGrid = null!;
    private TextBox _searchBox = null!;

    // tracks-page context action bar (Download album/playlist over the shared list)
    private Button _addAlbum = null!;
    private WrapRow _tracksActionBar = null!;
    private Button _tracksDownloadBtn = null!;
    private Button _tracksCopyBtn = null!;
    private TextBlock _tracksDownloadLabel = null!;
    private CollectionKind _collectionKind = CollectionKind.None;
    private string _collectionId = "";
    private string _pageLinkKind = "";
    private string _pageLinkId = "";

    // recent / listening-stats page
    private UIElement _recentPage = null!;
    private ScrollViewer _recentScroll = null!;
    private TextBlock _recentTotalText = null!, _recentEmpty = null!;
    private ListView _recentList = null!, _recentTopTracksList = null!, _recentTopArtistsList = null!;
    private List<Track> _recentTracks = new();
    private List<TrackStat> _recentTopTracks = new();

    // charts page
    private UIElement _chartsPage = null!;
    private ScrollViewer _chartsScroll = null!;
    private ListView _chartsTrackList = null!;
    private GridView _chartsAlbumsGrid = null!, _chartsArtistsGrid = null!, _chartsPlaylistsGrid = null!;
    private List<Track> _chartsTracks = new();
    private List<Album> _chartsAlbums = new();
    private List<ArtistInfo> _chartsArtists = new();
    private List<Playlist> _chartsPlaylists = new();

    // podcasts page
    private UIElement _podcastPage = null!;
    private TextBox _podcastBox = null!;

    // home page
    private UIElement _homePage = null!;
    private ScrollViewer _homeScroll = null!;
    private StackPanel _homeFailed = null!;
    private TextBlock _homeGreeting = null!;
    private TextBlock _homeFreeHint = null!;   // "Free account · standard quality (128 kbps)" (Free tier only)
    private Button _homeResumeBtn = null!;
    private StackPanel _homeResume = null!;       // the button and Dismiss
    private ListView _homeTrackList = null!;
    private ScrollViewer _homePlaylistScroll = null!;
    private StackPanel _homePlaylistPanel = null!;
    private List<Track> _homeTracks = new();
    private List<Playlist> _homePlaylists = new();

    private Image _cover = null!;
    private FrameworkElement _nowExplicit = null!;
    private StackPanel _nowPanel = null!;
    private TextBlock _nowTitle = null!, _nowArtist = null!, _posText = null!, _durText = null!;
    private Border _previewBadge = null!;   // "Preview" chip shown for 30-second sample streams
    private bool _lastPreview;              // last DZIsPreview() state (avoid churning the tree)
    private string _curArtist = "";   // base artist line; format badge appended each tick
    private string _nowId = "";             // id shown in the now-playing bar (engine-truth anchor)
    private bool _nowIsEpisode;
    private string _engineNowId = "";       // last id DZNowPlayingJSON reported
    private string _engineNowArtistId = ""; // last artistId DZNowPlayingJSON reported (B3: Connect artist nav)
    private Slider _seek = null!, _volume = null!;
    private Button _playBtn = null!, _repeatBtn = null!, _addBtn = null!, _lyricsBtn = null!, _artistBtn = null!, _downloadBtn = null!;
    private FontIcon _playIcon = null!, _repeatIcon = null!, _connectIcon = null!;
    private ToggleButton _shuffleBtn = null!, _likeBtn = null!;
    private bool _suppressLike;
    // liked-track id cache (seeded from DZFavoriteIDsJSON) -> a truthful now-playing heart
    private readonly HashSet<string> _pendingLikes = new();
    private HashSet<string> _likedIds = new();

    // Up-Next queue panel (transport flyout; backed by _queue / _queueIndex).
    private Button _queueBtn = null!, _queueClearBtn = null!;
    private Flyout _queueFlyout = null!;
    private ListView _queueList = null!;
    private TextBlock _queueStatus = null!;
    private bool _queueOpen;            // flyout open (drives the live-highlight refresh)
    private Button _queueSaveBtn = null!;
    private JsonArray? _queueSnapshot;
    private int _queueProfile;
    private int _queueRenderedIndex = -1; // _queueIndex last painted into the panel

    // Badges use the engine's verified, listener-scoped cache snapshot.
    private HashSet<string> _offlineIds = new();
    private InfoBar _offlineInfoBar = null!;
    private InfoBar _playErrorBar = null!;
    private bool _playErrorShown;
    private DispatcherQueueTimer? _offlineInfoTimer;

    // Connect picker
    private Button _connectBtn = null!;
    private Flyout _connectFlyout = null!;
    private TextBlock _connectStatus = null!;
    private ListView _connectList = null!;
    private List<ConnectDevice> _connectDevices = new();
    private string _connectedAddr = "";
    private int _connectScan;
    private void CancelDeviceScan()
    {
        if (_connectScan == 0) return;
        DeezerCore.DZCancelDeviceScan(_connectScan);
        _connectScan = 0;
    }
    // Casting chip in the now-playing bar ("Playing on <device>" + "Play here").
    private Border _castChip = null!;
    private TextBlock _castChipText = null!;

    // lyrics view
    private UIElement _lyricsPage = null!;
    private ScrollViewer _lyricsScroll = null!;
    private StackPanel _lyricsPanel = null!;
    private readonly List<TextBlock> _lyricLineBlocks = new();
    private Lyrics _lyrics = new();
    private string _lyricsTrackId = "";
    private readonly Dictionary<string, Lyrics> _lyricsCache = new();
    private int _lyricsGen, _lyricActive = -1;
    private bool _lyricsShown;

    // artist view
    private UIElement _artistPage = null!;
    private ScrollViewer _artistScroll = null!;
    private TextBlock _artistHeader = null!, _artistFans = null!;
    private StackPanel _artistFailed = null!;
    private Button _artistRadioBtn = null!, _artistCopyBtn = null!;
    private string _artistId = ""; // current artist (seeds the artist-radio button)
    private ListView _artistTopList = null!;
    private GridView _artistAlbumsGrid = null!, _artistRelatedGrid = null!;
    private List<Track> _artistTop = new();
    private List<Album> _artistAlbums = new();
    private List<ArtistInfo> _artistRelated = new();

    private List<Track> _tracks = new(), _searchTracks = new(), _queue = new();
    private List<Playlist> _playlists = new();

    private bool _loggedIn, _shuffle, _updatingSeek, _updatingVol, _suppressNav;
    // No-internet screen: a cached song was started there (OnTick runs without a
    // login), plus that screen's play/pause icon and title line while it is shown.
    private bool _offlinePlayback;
    private FontIcon? _offlinePlayIcon;
    private Button? _offlinePlayBtn;
    private TextBlock? _offlineNowText;
    private int _lastFinished, _artGen, _playGen, _queueIndex = -1, _repeat, _lastAutoplayMiss;
    private bool _autoplayOfferOpen, _autoplayBusy;
    private long _lastSeekTick;
    private long _lastTransportTick; // debounce window for the OnTick repeat/shuffle reconcile
    private int _browseGen; // drops stale track-list fetches (mirrors _lyricsGen)

    // play dispatch serialization (DispatchPlay/DispatchPreload)
    private Task _playChain = Task.CompletedTask;
    private int _playDispatchGen;

    // engine queue sync (SyncEngineQueueSet/Index + ApplyEngineQueueEdit + OnTick).
    // _queueChain: serializes set / cursor / granular edits in click order.
    // _queueSynced: the engine queue currently mirrors a non-episode _queue.
    // _queueSyncPending: >0 while a queue op is in flight (suppresses OnTick adopt).
    // _queueEditPending: >0 while an engine edit's snapshot is not adopted yet;
    //   _queue / _queueIndex are stale until then (see ApplyEngineQueueEdit).
    // _afterQueueEdit: actions held back meanwhile, run after the adoption.
    // _queueSyncIndexGen: drops stale edit snapshots superseded by newer queue ops.
    private Task _queueChain = Task.CompletedTask;
    private bool _queueSynced;
    private int _queueSyncPending;
    private int _queueEditPending;
    private readonly List<Action> _afterQueueEdit = new();
    private int _queueSyncIndexGen;
    // Last queue version adopted into _queue (local) or _castQueue (casting).
    // -1 forces the next tick to read. A local push records the version it wrote
    // so that push is not adopted back over the list.
    private long _seenQueueVersion = -1;
    private bool _castEditInFlight;
    private string _castAddr = "";
    // Peer queue shown in Up Next while casting. _queue stays the list this PC sends.
    private List<Track> _castQueue = new();
    private int _castQueueIndex = -1;

    // seek/volume coalescing pumps (all flags touched on the UI thread only)
    private long _pendingSeekMs;
    private bool _seekInFlight, _seekDirty;
    private double _pendingVolume;
    private bool _volInFlight, _volDirty;

    // login (embedded Deezer webview + automatic arl-cookie capture)
    private WebView2? _loginWebView;
    private ContentDialog? _loginDialog;
    private DispatcherQueueTimer? _arlPollTimer;
    private string _capturedArl = "";
    private bool _arlPollBusy;

    // OS integration state
    private Settings _settings = new();
    private Account _account = new();
    private IntPtr _appHwnd, _msgHwnd, _trayIcon;
    private NativeMethods.NOTIFYICONDATAW _nid;
    private bool _trayAdded, _trayIconOwned, _quitting;

    private SystemMediaTransportControls? _smtc;
    private MediaPlaybackStatus _lastSmtcStatus = MediaPlaybackStatus.Closed;
    private int _smtcTimelineTick;
}
