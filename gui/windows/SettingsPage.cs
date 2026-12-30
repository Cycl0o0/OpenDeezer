// Settings, as a page of the window. Every change applies at once: there is nothing to
// save, and nothing to lose by leaving the page. The page is built again each time the
// sidebar opens it, because the phone remote can change the same settings.

using System;
using System.Collections.Generic;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Threading.Tasks;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Automation.Peers;
using Microsoft.UI.Xaml.Controls;
using Windows.System;

namespace OpenDeezer;

public sealed partial class MainWindow
{
    private sealed class EngineSettings
    {
        public List<AudioDevice> Devices = new();
        public string Device = "", Control = "", DownloadDir = "";
        public bool Gapless, ReplayGain, AdsDisabled, Autoplay, RequirePairing;
        public int[] Listening = { -1, -1, -1 }; // 1 on, 0 off, -1 not set up; by DZListeningSetting's numbers
        public int CrossfadeMs, CacheMB;
        public EQState EQ = new();
        public CacheInfo Cache = new();
        public TailnetSettings Tailnet = new();
    }

    private ScrollViewer _settingsPage = null!;
    private int _settingsGen;
    private Action _settingsTick = () => { }; // the sleep timer's countdown
    private int _sleepChoice;                 // the last one made here
    private Task _settingsCalls = Task.CompletedTask;

    private void BuildSettingsPage() => _settingsPage = new ScrollViewer
    {
        Padding = new Thickness(16, 12, 16, 16),
        HorizontalScrollMode = ScrollMode.Disabled,
        HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
    };

    private async void LoadSettings()
    {
        int gen = ++_settingsGen;
        // During a switch the engine answers for nobody. The first login is not waited for.
        if (_loggedIn && _authInFlight > 0) await Task.Run(() => _authIdle.Wait());
        var s = await ReadOwn(() => new EngineSettings
        {
            Devices = Wire.ParseDevices(DeezerCore.TakeJson(DeezerCore.DZAudioDevicesJSON())),
            Device = DeezerCore.CurrentAudioDevice(),
            Gapless = DeezerCore.DZGapless() != 0,
            CrossfadeMs = DeezerCore.DZCrossfadeMS(),
            ReplayGain = DeezerCore.DZReplayGain() != 0,
            Autoplay = DeezerCore.DZAutoplay() != 0,
            EQ = DeezerCore.EQ(),
            DownloadDir = DeezerCore.DownloadDir(),
            CacheMB = DeezerCore.MediaCacheMB(),
            Cache = Wire.ParseCache(DeezerCore.CacheJSON()),
            Control = DeezerCore.ControlConfig(),
            RequirePairing = DeezerCore.RequirePairing(),
            Tailnet = DeezerCore.Tailnet(),
            Listening = Array.ConvertAll(new[] { 0, 1, 2 }, DeezerCore.DZListeningSetting),
            AdsDisabled = DeezerCore.AdsDisabled(),
        });
        if (gen != _settingsGen) return;
        if (!_loggedIn) // there is no player yet: show what it will be given
        {
            s.Device = _settings.AudioDevice;
            s.Gapless = _settings.Gapless;
            s.CrossfadeMs = _settings.CrossfadeMs;
            s.ReplayGain = _settings.ReplayGain;
        }

        var col = new StackPanel { Spacing = 4 };
        AddPlaybackSettings(col, s);
        AddDownloadSettings(col, s);
        AddRemoteSettings(col, s);
        AddGeneralSettings(col, s);
        // Not wider than a line that can be read, and in line with the page's title.
        var page = new Grid();
        page.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star), MaxWidth = 1000 });
        page.Children.Add(col);
        _settingsPage.Content = page;
        _settingsPage.ChangeView(null, 0, null, true);
    }

    // The page lists the songs that the listener before keeps on this device.
    private void ResetSettings()
    {
        _settingsGen++;
        _settingsTick = () => { };
        _settingsPage.Content = null;
    }

    // Off the UI thread, one call at a time and in order: an arrow key held in a box
    // changes it faster than the engine answers.
    private void Apply(Action call) =>
        _settingsCalls = _settingsCalls.ContinueWith(_ => call(), TaskScheduler.Default);

    // ---- playback ------------------------------------------------------------

    private void AddPlaybackSettings(StackPanel col, EngineSettings s)
    {
        col.Children.Add(SettingsHeading(Loc.S("Settings_Playback")));

        var planNote = SettingsNote("");
        void ShowPlanNote()
        {
            bool exceeds = _account.LoggedIn &&
                ((_settings.Quality >= 2 && !_account.CanHifi) || (_settings.Quality >= 1 && !_account.CanHq));
            planNote.Text = exceeds ? Loc.Format("Settings_QualityWarnFormat", _account.Offer) : "";
            planNote.Visibility = exceeds ? Visibility.Visible : Visibility.Collapsed;
        }
        ShowPlanNote();
        col.Children.Add(SettingsCard(Loc.S("Settings_AudioQuality"), planNote, Choice(
            new[] { Loc.S("Quality_Normal"), Loc.S("Quality_High"), Loc.S("Quality_HiFi") },
            Math.Clamp(_settings.Quality, 0, 2), i =>
            {
                _settings.Quality = i;
                Config.SaveSettings(_settings);
                Apply(() => DeezerCore.DZSetQuality(i)); // from the next track
                ShowPlanNote();
            })));

        var names = new List<string>();
        int current = 0; // id "" is the system default
        foreach (var d in s.Devices)
        {
            string name = string.IsNullOrEmpty(d.Name) ? Loc.S("Settings_SystemDefault") : d.Name;
            if (d.Id == s.Device) current = names.Count;
            names.Add(d.IsDefault ? Loc.Format("Settings_DeviceDefaultFormat", name) : name);
        }
        var device = Choice(names, current, i =>
        {
            _settings.AudioDevice = s.Devices[i].Id;
            Config.SaveSettings(_settings);
            Apply(() => DeezerCore.DZSetAudioDevice(s.Devices[i].Id));
        });
        device.IsEnabled = names.Count > 0;
        device.PlaceholderText = Loc.S("Settings_NoOutputDevices");
        col.Children.Add(SettingsCard(Loc.S("Settings_OutputDevice"), null, device));

        col.Children.Add(SwitchCard(Loc.S("Settings_VolumeNormalization"),
            Loc.S("Settings_ReplayGainOn"), Loc.S("Settings_ReplayGainOff"), s.ReplayGain, on =>
            {
                _settings.ReplayGain = on;
                Config.SaveSettings(_settings);
                Apply(() => DeezerCore.DZSetReplayGain(on ? 1 : 0));
            }));
        col.Children.Add(SwitchCard(Loc.S("Settings_GaplessPlayback"),
            Loc.S("Settings_GaplessOn"), Loc.S("Settings_GaplessOff"), s.Gapless, on =>
            {
                _settings.Gapless = on;
                Config.SaveSettings(_settings);
                Apply(() => DeezerCore.DZSetGapless(on ? 1 : 0));
            }));

        int[] fades = { 0, 3000, 6000, 12000 };
        col.Children.Add(SettingsCard(Loc.S("Settings_Crossfade"), null, Choice(
            new[] { Loc.S("Common_Off"), Loc.Plural("Seconds", 3), Loc.Plural("Seconds", 6), Loc.Plural("Seconds", 12) },
            Math.Max(0, Array.FindLastIndex(fades, ms => s.CrossfadeMs >= ms)), i =>
            {
                _settings.CrossfadeMs = fades[i];
                Config.SaveSettings(_settings);
                Apply(() => DeezerCore.DZSetCrossfadeMS(fades[i]));
            })));

        col.Children.Add(SwitchCard(Loc.S("Settings_Autoplay"), Loc.S("Settings_AutoplaySub"), Loc.S("Settings_AutoplaySub"),
            s.Autoplay, on => Apply(() => DeezerCore.DZSetAutoplay(on ? 1 : 0))));

        col.Children.Add(SleepTimerCard());

        // Ten upright sliders need the width of the page, and few people need them every time.
        col.Children.Add(SettingsExpander(Loc.S("Settings_Equalizer"),
            SettingsNote(Loc.S("Settings_EqualizerDesc")), BuildEqualizer(s.EQ)));
    }

    private FrameworkElement SleepTimerCard()
    {
        int[] minutes = { 0, 15, 30, 45, 60, 0 };
        const int endOfTrack = 5;

        int choice = 0;
        if (DeezerCore.DZSleepTimerActive() != 0)
        {
            if (DeezerCore.DZSleepTimerEndOfTrack() != 0) choice = endOfTrack;
            else if (DeezerCore.DZSleepTimerRemainingMS() <= minutes[_sleepChoice] * 60000L) choice = _sleepChoice;
            else choice = -1; // set on another device
        }
        bool filling = false;
        var left = SettingsNote("");
        ComboBox box = null!;
        void Show()
        {
            bool on = DeezerCore.DZSleepTimerActive() != 0;
            string text = on && DeezerCore.DZSleepTimerEndOfTrack() == 0
                ? Loc.Format("Settings_SleepLeftFormat", Wire.TimeText(DeezerCore.DZSleepTimerRemainingMS() + 999))
                : Loc.S("Settings_SleepDesc");
            if (left.Text != text) left.Text = text;
            if (on || box.SelectedIndex == 0) return;
            filling = true; // it ran out
            box.SelectedIndex = 0;
            filling = false;
        }
        box = Choice(new[]
        {
            Loc.S("Common_Off"), Loc.Plural("Minutes", 15), Loc.Plural("Minutes", 30),
            Loc.Plural("Minutes", 45), Loc.Plural("Minutes", 60), Loc.S("Settings_EndOfTrack"),
        }, choice, i =>
        {
            if (filling) return;
            _sleepChoice = i;
            // Not through Apply: the countdown would find no timer and choose Off again.
            if (i == 0) DeezerCore.DZCancelSleepTimer();
            else DeezerCore.DZSetSleepTimer(minutes[i], i == endOfTrack ? 1 : 0);
            Show();
        });
        box.PlaceholderText = Loc.S("EQ_Custom");
        Show();
        _settingsTick = Show;
        return SettingsCard(Loc.S("Settings_SleepTimer"), left, box);
    }

    // ---- downloads and cache -------------------------------------------------

    private void AddDownloadSettings(StackPanel col, EngineSettings s)
    {
        col.Children.Add(SettingsHeading(Loc.S("Settings_DownloadsAndCache")));

        string saved = s.DownloadDir;
        var failed = SettingsNote(Loc.S("Settings_DownloadFolderFail"));
        failed.Visibility = Visibility.Collapsed;
        var path = new TextBox { Text = saved };
        AutomationProperties.SetName(path, Loc.S("Settings_DownloadFolder"));
        async void SaveFolder()
        {
            string dir = path.Text.Trim();
            if (dir == saved) return;
            bool ok = await Task.Run(() => DeezerCore.SetDownloadDir(dir));
            if (ok) saved = dir;
            failed.Visibility = ok ? Visibility.Collapsed : Visibility.Visible;
        }
        path.LostFocus += (_, _) => SaveFolder();
        path.KeyDown += (_, e) => { if (e.Key == VirtualKey.Enter) SaveFolder(); };
        var browse = new Button { Content = Loc.S("Btn_Browse") };
        browse.Click += async (_, _) =>
        {
            try
            {
                var picker = new Windows.Storage.Pickers.FolderPicker
                {
                    SuggestedStartLocation = Windows.Storage.Pickers.PickerLocationId.Downloads,
                };
                picker.FileTypeFilter.Add("*"); // required, else PickSingleFolderAsync throws
                WinRT.Interop.InitializeWithWindow.Initialize(picker, _appHwnd);
                var folder = await picker.PickSingleFolderAsync();
                if (string.IsNullOrEmpty(folder?.Path)) return;
                path.Text = folder.Path;
                SaveFolder();
            }
            catch { }
        };
        var row = new Grid { ColumnSpacing = 8 };
        row.ColumnDefinitions.Add(ColStar());
        row.ColumnDefinitions.Add(ColAuto());
        row.Children.Add(path);
        Grid.SetColumn(browse, 1);
        row.Children.Add(browse);
        var folderCard = new StackPanel { Spacing = 8 };
        folderCard.Children.Add(new TextBlock { Text = Loc.S("Settings_DownloadFolder") });
        folderCard.Children.Add(row);
        folderCard.Children.Add(failed);
        col.Children.Add(new Border { Style = Themed("SettingsCard"), Child = folderCard });

        var size = new NumberBox
        {
            Minimum = 0,
            Maximum = 100000,
            SmallChange = 50,
            LargeChange = 500,
            SpinButtonPlacementMode = NumberBoxSpinButtonPlacementMode.Inline,
            Value = Math.Max(0, s.CacheMB),
            MinWidth = 160,
        };
        int savedMB = Math.Max(0, s.CacheMB);
        size.ValueChanged += (_, _) =>
        {
            int mb = double.IsNaN(size.Value) ? 0 : (int)Math.Round(size.Value); // an empty box
            if (mb == savedMB) return;
            savedMB = mb;
            Apply(() => DeezerCore.SetMediaCacheMB(mb));
        };
        col.Children.Add(SettingsCard(Loc.S("Settings_StreamCache"), SettingsNote(Loc.S("Settings_StreamCacheDesc")), size));
        col.Children.Add(CachedTracks(s.Cache));

        // It ends when it leaves the window, and Back can bring this page back.
        var files = new Border { Style = Themed("SettingsCard") };
        files.Loaded += (_, _) => files.Child = new LibraryFiles(_appHwnd, () => _listener);
        col.Children.Add(files);
    }

    private Expander CachedTracks(CacheInfo cache)
    {
        int profile = _profileVersion; // the songs are this listener's
        var bytes = SettingsNote("");
        var rows = new StackPanel { Spacing = 4 };
        var clear = new Button { Content = Loc.S("Settings_CacheClear") };
        var content = new StackPanel { Spacing = 12 };
        content.Children.Add(rows);
        content.Children.Add(clear);
        var list = SettingsExpander(Loc.S("Settings_CacheContents"), bytes, content);

        void Fill()
        {
            rows.Children.Clear();
            if (cache.Tracks.Count == 0) rows.Children.Add(SettingsNote(Loc.S("Settings_CacheEmpty")));
            foreach (var track in cache.Tracks)
            {
                string label = string.IsNullOrEmpty(track.Title) ? track.Id : track.Title;
                if (!string.IsNullOrEmpty(track.Artist)) label += " — " + track.Artist;
                var row = new Grid { ColumnSpacing = 8 };
                row.ColumnDefinitions.Add(ColStar());
                row.ColumnDefinitions.Add(ColAuto());
                row.Children.Add(new TextBlock { Text = label, VerticalAlignment = VerticalAlignment.Center, TextWrapping = TextWrapping.Wrap });
                var remove = new Button { Content = Loc.S("Settings_CacheRemove") };
                AutomationProperties.SetName(remove, Loc.S("Settings_CacheRemove") + " " + label);
                remove.Click += (_, _) => Change(() => DeezerCore.CacheRemove(track.Id));
                Grid.SetColumn(remove, 1);
                row.Children.Add(remove);
                rows.Children.Add(row);
            }
        }
        void Show()
        {
            bytes.Text = Loc.Format("Settings_CacheBytesFormat", Wire.ByteText(cache.Bytes));
            clear.IsEnabled = cache.Bytes > 0 || cache.Tracks.Count > 0; // more can be stored than this listener's songs
            if (list.IsExpanded) Fill();
        }
        async void Change(Action edit)
        {
            if (profile != _profileVersion) return;
            var left = await ReadOwn(() => { edit(); return Wire.ParseCache(DeezerCore.CacheJSON()); });
            if (profile != _profileVersion) return;
            cache = left;
            SeedOfflineIds();
            Show();
        }
        list.Expanding += (_, _) => Fill(); // there can be hundreds of rows
        clear.Click += async (_, _) =>
        {
            if (await Confirm(Loc.S("Dialog_ClearCacheTitle"), Loc.S("Dialog_ClearCacheBody"), Loc.S("Settings_CacheClear")))
                Change(() => DeezerCore.CacheClear());
        };
        Show();
        return list;
    }

    // ---- remote control ------------------------------------------------------

    private void AddRemoteSettings(StackPanel col, EngineSettings s)
    {
        string config = s.Control;
        bool on = false, lan = false;
        string token = "";
        try
        {
            using var doc = JsonDocument.Parse(string.IsNullOrEmpty(config) ? "{}" : config);
            on = doc.RootElement.Bool("enabled");
            lan = doc.RootElement.Bool("lan");
            token = doc.RootElement.Str("token");
        }
        catch { }

        // Only for a real change: this restarts the control server, which ends the phone
        // remote's pairing and sessions.
        void Restart()
        {
            var (o, addr, t) = (on ? 1 : 0, lan ? ":7654" : "", token);
            Apply(() => DeezerCore.DZSetControlConfig(o, addr, t));
        }
        var tokenBox = new TextBox { Text = token, Width = 240 };
        void SaveToken()
        {
            if (tokenBox.Text == token) return;
            token = tokenBox.Text;
            Restart();
        }
        tokenBox.LostFocus += (_, _) => SaveToken();
        tokenBox.KeyDown += (_, e) => { if (e.Key == VirtualKey.Enter) SaveToken(); };
        var lanCard = SwitchCard(Loc.S("Settings_RemoteLan"),
            Loc.S("Settings_RemoteLanOn"), Loc.S("Settings_RemoteLanOff"), lan, v => { lan = v; Restart(); });
        var tokenCard = SettingsCard(Loc.S("Settings_AccessToken"), null, tokenBox);
        void Enable() => ((Control)lanCard.Tag).IsEnabled = tokenBox.IsEnabled = on;
        Enable();

        col.Children.Add(SettingsHeading(Loc.S("Settings_RemoteControl")));
        col.Children.Add(SwitchCard(Loc.S("Settings_RemoteControl"), Loc.S("Settings_RemoteDesc"),
            Loc.S("Settings_RemoteDesc"), on, v => { on = v; Enable(); Restart(); }));
        col.Children.Add(lanCard);
        col.Children.Add(tokenCard);
        col.Children.Add(EngineSwitch(Loc.S("Settings_RequirePairing"), Loc.S("Settings_RequirePairingDesc"),
            s.RequirePairing, DeezerCore.SetRequirePairing));
        AddTailnetSettings(col, s.Tailnet);
    }

    private Task _tailnetChain = Task.CompletedTask;

    // Where Connect looks for players, and the players of the tailnet it lists. The settings
    // are the terminal client's; what an environment variable sets stays as it is.
    private void AddTailnetSettings(StackPanel col, TailnetSettings saved)
    {
        int turn = 0;
        bool filling = false;
        var find = new ComboBox { MinWidth = 200, MaxWidth = 320 };
        find.Items.Add(Loc.S("Settings_FindOnNetwork"));
        find.Items.Add("Tailscale");
        var rows = new StackPanel { Spacing = 4 };
        var address = new TextBox { PlaceholderText = "https://desk.example.ts.net:8443" };
        AutomationProperties.SetName(address, Loc.S("Settings_PlayerAddress"));
        var add = new Button { Content = Loc.S("Btn_Add"), IsEnabled = false };
        var refused = SettingsNote("");
        refused.Visibility = Visibility.Collapsed;
        AutomationProperties.SetLiveSetting(refused, AutomationLiveSetting.Assertive);
        var managed = SettingsNote(Loc.S("Settings_TailnetManaged"));
        refused.Margin = managed.Margin = new Thickness(16, 4, 16, 4); // in line with the text of the cards
        var players = new Border { Style = Themed("SettingsCard") };

        void Show()
        {
            filling = true;
            find.SelectedIndex = saved.On ? 1 : 0;
            filling = false;
            find.IsEnabled = !saved.Managed.Contains("provider");
            players.Visibility = saved.On ? Visibility.Visible : Visibility.Collapsed;
            bool mine = !saved.Managed.Contains("peers");
            rows.Children.Clear();
            foreach (string peer in saved.Peers)
            {
                var row = new Grid { ColumnSpacing = 8 };
                row.ColumnDefinitions.Add(ColStar());
                row.ColumnDefinitions.Add(ColAuto());
                row.Children.Add(new TextBlock { Text = peer, VerticalAlignment = VerticalAlignment.Center, TextWrapping = TextWrapping.Wrap, IsTextSelectionEnabled = true });
                var remove = new Button { Content = Loc.S("Settings_CacheRemove"), IsEnabled = mine };
                AutomationProperties.SetName(remove, Loc.S("Settings_CacheRemove") + " " + peer);
                remove.Click += (_, _) =>
                {
                    address.Focus(FocusState.Programmatic); // this button goes away
                    Change(null, null, peer);
                };
                Grid.SetColumn(remove, 1);
                row.Children.Add(remove);
                rows.Children.Add(row);
            }
            address.IsEnabled = mine;
            add.IsEnabled = mine && address.Text.Trim() != "";
            managed.Visibility = saved.Managed.Count > 0 ? Visibility.Visible : Visibility.Collapsed;
        }
        // One change at a time, each on the addresses that the one before it saved. The
        // engine checks an address and gives back its exact form.
        async void Change(bool? on, string? added, string? removed)
        {
            int mine = ++turn;
            var work = _tailnetChain.ContinueWith(_ =>
            {
                var change = new JsonObject();
                if (on is bool tailscale) change["provider"] = tailscale ? "system" : "off";
                else
                {
                    var peers = new JsonArray();
                    foreach (string p in DeezerCore.Tailnet().Peers) if (p != removed) peers.Add(p);
                    if (added != null) peers.Add(added);
                    change["peers"] = peers;
                }
                return (DeezerCore.ApplyTailnet(change.ToJsonString()), DeezerCore.Tailnet());
            }, TaskScheduler.Default);
            _tailnetChain = work;
            var (ok, now) = await work;
            if (ok && address.Text.Trim() == added) address.Text = "";
            if (mine != turn) return; // the last answer fills the page
            saved = now;
            refused.Text = ok ? "" : Loc.S(added != null ? "Settings_PlayerRefused" : "Settings_SaveFail");
            refused.Visibility = ok ? Visibility.Collapsed : Visibility.Visible;
            Show();
        }
        void Add()
        {
            string typed = address.Text.Trim();
            if (typed != "") Change(null, typed, null);
        }

        find.SelectionChanged += (_, _) => { if (!filling && find.SelectedIndex >= 0) Change(find.SelectedIndex == 1, null, null); };
        address.TextChanged += (_, _) => add.IsEnabled = address.IsEnabled && address.Text.Trim() != "";
        address.KeyDown += (_, e) => { if (e.Key == VirtualKey.Enter) Add(); };
        add.Click += (_, _) => Add();

        var entry = new Grid { ColumnSpacing = 8 };
        entry.ColumnDefinitions.Add(ColStar());
        entry.ColumnDefinitions.Add(ColAuto());
        entry.Children.Add(address);
        Grid.SetColumn(add, 1);
        entry.Children.Add(add);
        var list = new StackPanel { Spacing = 8 };
        list.Children.Add(new TextBlock { Text = Loc.S("Settings_TailnetPlayers") });
        list.Children.Add(rows);
        list.Children.Add(entry);
        players.Child = list;
        col.Children.Add(SettingsCard(Loc.S("Settings_FindDevices"), SettingsNote(Loc.S("Settings_FindDevicesDesc")), find));
        col.Children.Add(players);
        col.Children.Add(refused);
        col.Children.Add(managed);
        Show();
    }

    // ---- general -------------------------------------------------------------

    private void AddGeneralSettings(StackPanel col, EngineSettings s)
    {
        col.Children.Add(SettingsHeading(Loc.S("Settings_General")));
        if (_loggedIn && _listener != "")
        {
            var tune = RecommendationButton("Tune_Title");
            tune.Click += async (_, _) => await ShowRecommendationsAsync();
            col.Children.Add(tune);
            col.Children.Add(ContentFilterSection());
        }
        col.Children.Add(SwitchCard(Loc.S("Settings_BackgroundPlayback"),
            Loc.S("Settings_TrayOn"), Loc.S("Settings_TrayOff"), _settings.CloseToTray, on =>
            {
                _settings.CloseToTray = on;
                Config.SaveSettings(_settings);
                if (on && !_trayAdded) EnsureTrayReady();
            }));

        // Private listening, and the two services that hear what is played.
        var privacy = new (string Title, string Note)[]
        {
            (Loc.S("Settings_PrivateListening"), Loc.S("Settings_PrivateListeningDesc")),
            ("Last.fm", ""), ("ListenBrainz", ""),
        };
        int profile = _profileVersion; // each listener decides for themselves
        for (int i = 0; i < privacy.Length; i++)
        {
            int option = i;
            bool known = s.Listening[i] >= 0;
            var card = EngineSwitch(privacy[i].Title, known ? privacy[i].Note : Loc.Format("Settings_ServiceSetUpFormat", privacy[i].Title),
                s.Listening[i] == 1, on => StillAsked(profile) && DeezerCore.DZSetListeningSetting(option, on ? 1 : 0) != 0);
            ((Control)card.Tag).IsEnabled = known;
            col.Children.Add(card);
        }

        // The window keeps the language it was built in until the next launch. The note is
        // in the new one, for someone who cannot read the other.
        var restart = SettingsNote("");
        void ShowRestart()
        {
            bool changed = _settings.Language != Loc.Tag;
            restart.Text = changed ? Loc.In(_settings.Language, "Settings_LanguageRestart") : "";
            restart.Visibility = changed ? Visibility.Visible : Visibility.Collapsed;
        }
        ShowRestart();
        var languages = Array.ConvertAll(Loc.Languages, l => l.Tag == "" ? Loc.S("Settings_LanguageSystem") : l.Native);
        col.Children.Add(SettingsCard(Loc.S("Settings_Language"), restart, Choice(languages,
            Math.Max(0, Array.FindIndex(Loc.Languages, l => l.Tag == _settings.Language)), i =>
            {
                _settings.Language = Loc.Languages[i].Tag;
                Config.SaveSettings(_settings);
                ShowRestart();
            })));

        // Deezer Free only: Premium has no ads. The text says what it costs the artists.
        if (!_account.Premium)
            col.Children.Add(SwitchCard(Loc.S("Settings_DisableAds"), Loc.S("Settings_DisableAdsDisclaimer"),
                Loc.S("Settings_DisableAdsDisclaimer"), s.AdsDisabled, on => Apply(() => DeezerCore.SetAdsDisabled(on))));

        // Looks for a release on GitHub; never downloads or installs anything itself.
        string url = "";
        var status = SettingsNote(Loc.S("Settings_UpdateCheckDesc"));
        AutomationProperties.SetLiveSetting(status, AutomationLiveSetting.Polite);
        var check = new Button { Content = Loc.S("Settings_CheckForUpdates") };
        var download = new Button { Content = Loc.S("Btn_Download"), Visibility = Visibility.Collapsed };
        check.Click += async (_, _) =>
        {
            check.IsEnabled = false;
            status.Text = Loc.S("Settings_Checking");
            UpdateInfo info;
            try { info = await Task.Run(() => DeezerCore.CheckUpdate()); }
            catch { info = new UpdateInfo(); }
            status.Text = info.HasUpdate ? Loc.Format("Settings_UpdateAvailFormat", info.Latest, info.Current)
                : string.IsNullOrEmpty(info.Latest) ? Loc.S("Settings_UpdateFail")
                : Loc.Format("Settings_UpToDateFormat", info.Current);
            url = info.HasUpdate ? info.Url : "";
            download.Visibility = info.HasUpdate ? Visibility.Visible : Visibility.Collapsed;
            check.IsEnabled = true;
        };
        download.Click += async (_, _) =>
        {
            try { await Launcher.LaunchUriAsync(new Uri(url)); } catch { }
        };
        var buttons = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8 };
        buttons.Children.Add(download);
        buttons.Children.Add(check);
        col.Children.Add(SettingsCard(Loc.S("Settings_Updates"), status, buttons));
    }

    // ---- the parts of the page -----------------------------------------------

    private static TextBlock SettingsHeading(string text)
    {
        var heading = Section(text);
        AutomationProperties.SetHeadingLevel(heading, AutomationHeadingLevel.Level2);
        return heading;
    }

    private static TextBlock SettingsNote(string text) =>
        new() { Text = text, Style = Themed("SecondaryText"), FontSize = 12, TextWrapping = TextWrapping.Wrap };

    /// A title and a note on the left, the control that changes it on the right (and in Tag).
    private static Border SettingsCard(string title, FrameworkElement? note, FrameworkElement control)
    {
        if (control is Control) AutomationProperties.SetName(control, title);
        var text = new StackPanel { VerticalAlignment = VerticalAlignment.Center };
        text.Children.Add(new TextBlock { Text = title, TextWrapping = TextWrapping.Wrap });
        if (note != null) text.Children.Add(note);
        control.VerticalAlignment = VerticalAlignment.Center;
        var row = new Grid { ColumnSpacing = 16 };
        row.ColumnDefinitions.Add(ColStar());
        row.ColumnDefinitions.Add(ColAuto());
        row.Children.Add(text);
        Grid.SetColumn(control, 1);
        row.Children.Add(control);
        return new Border { Style = Themed("SettingsCard"), Child = row, Tag = control };
    }

    /// The note says what the switch does in the position it is in.
    private static Border SwitchCard(string title, string whenOn, string whenOff, bool on, Action<bool> changed)
    {
        var note = SettingsNote(on ? whenOn : whenOff);
        var toggle = new ToggleSwitch { IsOn = on, OnContent = "", OffContent = "", MinWidth = 0 };
        AutomationProperties.SetHelpText(toggle, note.Text);
        toggle.Toggled += (_, _) =>
        {
            if (toggle.IsOn == on) return;
            on = toggle.IsOn;
            note.Text = on ? whenOn : whenOff;
            AutomationProperties.SetHelpText(toggle, note.Text);
            changed(on);
        };
        return SettingsCard(title, whenOn == "" ? null : note, toggle);
    }

    /// A switch that goes back when the engine does not take the change.
    private static Border EngineSwitch(string title, string note, bool on, Func<bool, bool> save)
    {
        Border card = null!;
        bool saved = on;
        card = SwitchCard(title, note, note, on, async v =>
        {
            if (v == saved) return; // it went back
            var toggle = (ToggleSwitch)card.Tag;
            toggle.IsEnabled = false; // two changes must not cross
            bool ok = await Task.Run(() => save(v));
            toggle.IsEnabled = true;
            if (ok) saved = v;
            else toggle.IsOn = saved;
        });
        return card;
    }

    private static ComboBox Choice(IEnumerable<string> items, int selected, Action<int> changed)
    {
        var box = new ComboBox { MinWidth = 200, MaxWidth = 320 };
        foreach (string item in items) box.Items.Add(item);
        if (selected < box.Items.Count) box.SelectedIndex = selected;
        box.SelectionChanged += (_, _) =>
        {
            if (box.SelectedIndex < 0 || box.SelectedIndex == selected) return;
            selected = box.SelectedIndex;
            changed(selected);
        };
        return box;
    }

    private static Expander SettingsExpander(string title, TextBlock note, FrameworkElement content)
    {
        var header = new StackPanel { Margin = new Thickness(0, 12, 0, 12) };
        header.Children.Add(new TextBlock { Text = title });
        header.Children.Add(note);
        var expander = new Expander
        {
            Header = header,
            Content = content,
            HorizontalAlignment = HorizontalAlignment.Stretch,
            HorizontalContentAlignment = HorizontalAlignment.Stretch,
        };
        AutomationProperties.SetName(expander, title);
        return expander;
    }
}
