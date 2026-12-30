using System;
using System.Collections.Generic;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;

namespace OpenDeezer;

public sealed partial class MainWindow
{
    private readonly WrapRow _podcastCommands = new();
    private readonly TextBlock _podcastStatus = new() { TextWrapping = TextWrapping.Wrap };
    private readonly Grid _podcastBody = new();
    private ListView? _podcastRows; // the episodes in _podcastBody
    private double _podcastScroll;  // where Back returns to, once the page is filled
    private Task _podcastWrite = Task.CompletedTask;
    private Action? _refreshProgress;
    private Button _podcastPrev = null!, _podcastNext = null!;
    private bool _skipEpisode;

    private void EpisodeTransport(bool episode)
    {
        if (_skipEpisode == episode) return;
        _skipEpisode = episode;
        void Set(Button button, string key, string glyph, string amount)
        {
            button.Content = episode ? amount : new FontIcon { Glyph = glyph, FontSize = 14 };
            SetHint(button, Loc.S(key), AutomationProperties.GetAcceleratorKey(button));
        }
        Set(_podcastPrev, episode ? "Pod_Back" : "Tooltip_Previous", "\uE892", "−15");
        Set(_podcastNext, episode ? "Pod_Forward" : "Tooltip_Next", "\uE893", "+30");
    }

    // The speed of episodes, which the engine keeps: in the place of the heart while one
    // plays here. A song always plays at 1.
    private Button _speedBtn = null!;
    private double _speedShown, _smtcRate = 1;

    private static string SpeedText(double speed) => speed.ToString("0.##") + "×";

    private Button SpeedButton()
    {
        _speedBtn = new Button { Padding = new Thickness(6, 2, 6, 2), FontSize = 12, Visibility = Visibility.Collapsed };
        ToolTipService.SetToolTip(_speedBtn, Loc.S("Tooltip_Speed"));
        var menu = new MenuFlyout();
        foreach (double speed in new[] { 0.5, 0.75, 1, 1.25, 1.5, 1.75, 2 })
        {
            var item = new RadioMenuFlyoutItem { Text = SpeedText(speed), GroupName = "EpisodeSpeed" };
            item.Click += (_, _) => { DeezerCore.DZSetEpisodeSpeed(speed); ShowSpeed(); };
            menu.Opening += (_, _) => item.IsChecked = speed == DeezerCore.DZEpisodeSpeed();
            menu.Items.Add(item);
        }
        _speedBtn.Flyout = menu;
        return _speedBtn;
    }

    private void ShowSpeed()
    {
        double speed = DeezerCore.DZEpisodeSpeed();
        _speedBtn.Visibility = Shown(_skipEpisode);
        _likeBtn.Visibility = Shown(!_skipEpisode);
        if (speed != _speedShown)
        {
            _speedShown = speed;
            _speedBtn.Content = SpeedText(speed);
            AutomationProperties.SetName(_speedBtn, $"{Loc.S("Tooltip_Speed")}: {SpeedText(speed)}");
        }
        double rate = _skipEpisode ? speed : 1;
        if (_smtc == null || rate == _smtcRate) return;
        _smtcRate = rate;
        try { _smtc.PlaybackRate = rate; } catch { }
    }

    // The buttons on both sides of Play, and their keys.
    private void GoPrevious() { if (_skipEpisode) EpisodeJump(-15_000); else Prev(); }
    private void GoNext() { if (_skipEpisode) EpisodeJump(30_000); else Next(); }

    private void EpisodeJump(long delta)
    {
        if (!_nowIsEpisode || Casting() || DeezerCore.DZState() is not (2 or 3)) return;
        long duration = DeezerCore.DZDurationMS();
        if (duration <= 0) return;
        // Pressed again before the engine got there: from where the last one goes.
        long from = _seekInFlight ? _pendingSeekMs : DeezerCore.DZPositionMS();
        _lastSeekTick = Environment.TickCount64;
        _pendingSeekMs = Math.Clamp(from + delta, 0L, duration);
        PumpSeek();
    }

    private static Button PodcastButton(string key, Action click)
    {
        var button = new Button { Content = Loc.S(key) };
        button.Click += (_, _) => click();
        return button;
    }

    private void ResetPodcasts()
    {
        _podcastScroll = 0;
        _podcastBox.Text = "";
        _podcastStatus.Text = "";
        ClearPodcasts();
    }

    private void ClearPodcasts()
    {
        _refreshProgress = null;
        _podcastCommands.Children.Clear();
        _podcastBody.Children.Clear();
        if (_podcastRows != null) _rowMarks.Remove(_podcastRows);
        _podcastRows = null;
    }

    private void RunPodcastSearch()
    {
        string query = _podcastBox.Text.Trim();
        if (query.Length > 0) BrowsePodcasts(query: query);
    }

    private static string PodcastTitle(Podcast? show) =>
        string.IsNullOrWhiteSpace(show?.Name) ? Loc.S("Nav_Podcasts") : show.Name;

    private void OpenPodcast(Podcast show) => OpenPage(PodcastTitle(show), _podcastPage, () => BrowsePodcasts(show: show));

    // Fills the page on screen. Every destination, including refresh, owns fresh controls
    // and callbacks. The local edit may finish after navigation. A reopened page reads
    // behind it.
    private async void BrowsePodcasts(bool feed = false, string query = "", Podcast? show = null)
    {
        if (!_loggedIn || _listener.Length == 0) return;
        _load = () => BrowsePodcasts(feed, query, show); // for Back
        int view = ++_browseGen, profile = _profileVersion;
        string owner = _listener;
        double place = _podcastScroll;
        _podcastScroll = 0;
        _nav.Header = PodcastTitle(show);
        ClearPodcasts();
        _podcastStatus.Text = Loc.S("Status_Loading");
        _podcastCommands.Children.Add(PodcastButton("Pod_Mine", () => BrowsePodcasts()));
        _podcastCommands.Children.Add(PodcastButton("Pod_Latest", () => BrowsePodcasts(feed: true)));
        _podcastCommands.Children.Add(PodcastButton("Tune_Refresh", () => BrowsePodcasts(feed, query, show)));

        bool Current() => view == _browseGen && profile == _profileVersion && owner == _listener &&
            ReferenceEquals(_nav.Content, _podcastPage) && _loggedIn;

        void ReturnToPlace()
        {
            if (place <= 0) return;
            try
            {
                _nav.UpdateLayout(); // as in GoBack
                PageScroll(_podcastPage)?.ChangeView(null, place, null, true);
            }
            catch { }
        }

        if (query.Length > 0)
        {
            string json = await Task.Run(() => DeezerCore.TakeJson(DeezerCore.DZSearchPodcastsJSON(query)));
            if (!Current()) return;
            if (Wire.LoadFailed(json)) { _podcastStatus.Text = Loc.S("Load_Failed"); return; }
            DisplayShows(Wire.ParsePodcasts(json), true);
            return;
        }

        await _podcastWrite;
        if (!Current()) return;
        bool Active(string id) => _nowIsEpisode && _nowId == id && DeezerCore.DZState() is 1 or 2 or 3;
        string playing = Active(_nowId) ? _nowId : "";
        // PlayCurrent updates the transport before the engine has resolved the
        // next stream. Its label cannot tell us when the old play saved.
        long savedVersion = DeezerCore.DZPodcastProgressVersion();
        bool progressPending = false;

        // The local read precedes the show archive fetch. Watch playback
        // throughout both waits, even before there are controls to refresh.
        bool ObservePlayback()
        {
            string active = Active(_nowId) ? _nowId : "";
            long version = DeezerCore.DZPodcastProgressVersion();
            if (version != savedVersion)
            {
                savedVersion = version;
                progressPending = true;
            }
            if (active == playing) return false;
            playing = active;
            return true;
        }

        if (feed || show != null) _refreshProgress = () => ObservePlayback();
        PodcastShelf? shelf = await Task.Run(() => PodcastShelf.Read(
            DeezerCore.TakeJson(DeezerCore.DZPodcastLibraryJSON(owner, feed ? "{\"action\":\"feed\"}" : "{\"action\":\"library\"}")), owner));
        if (!Current()) return;
        if (shelf == null && show == null)
        {
            _refreshProgress = null;
            _podcastStatus.Text = Loc.S("Load_Failed");
            return;
        }
        // A corrupt progress file must not disable browsing and playing public
        // episodes. An unavailable shelf never grants permission to edit.
        bool localReady = shelf != null;
        shelf ??= new PodcastShelf();

        void DisplayShows(List<Podcast> shows, bool search)
        {
            _podcastStatus.Text = shows.Count == 0
                ? Loc.S(search ? "Pod_NoShows" : "Pod_Empty")
                : Loc.S(search ? "Podcast_ShowsHeader" : "Pod_Mine");
            var tiles = new GridView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
            tiles.ItemClick += (_, e) =>
            {
                int i = TagIndex(e.ClickedItem);
                if (Current() && i >= 0 && i < shows.Count) OpenPodcast(shows[i]);
            };
            _artGen++;
            for (int i = 0; i < shows.Count; i++)
            {
                var item = shows[i];
                string sub = item.EpisodeCount > 0 ? Loc.Plural("Episodes", item.EpisodeCount) : item.Description;
                var tile = MakeTile(item.Name, sub, item.ArtworkUrl, i);
                AttachCopy(tile, "show", item.Id);
                tiles.Items.Add(tile);
            }
            _podcastBody.Children.Add(tiles);
            ReturnToPlace();
        }

        if (show == null && !feed) { DisplayShows(shelf.Shows, false); return; }
        List<Episode> episodes = shelf.Latest;
        bool showFailed = false;
        if (show != null)
        {
            string json = await Task.Run(() => DeezerCore.TakeJson(DeezerCore.DZPodcastEpisodesJSON(show.Id)));
            if (!Current()) return;
            // Keep the local Unfollow control available during a show outage.
            showFailed = Wire.LoadFailed(json);
            if (!showFailed) episodes = Wire.ParseEpisodes(json);
        }

        var rows = new ListView { SelectionMode = ListViewSelectionMode.None, IsItemClickEnabled = true };
        _podcastRows = rows;
        _podcastBody.Children.Add(rows);
        var queue = new List<Track>();
        rows.ItemClick += (_, e) =>
        {
            int index = TagIndex(e.ClickedItem);
            if (!Current() || index < 0 || index >= queue.Count || !rows.Items.Contains(e.ClickedItem)) return;
            if (Active(queue[index].Id)) OnPlayPause();
            else PlayFrom(queue, index);
        };

        bool saving = false;
        int revision = 0;
        var follow = new Button();
        int followSlot = _podcastCommands.Children.Count;
        if (show != null)
        {
            if (localReady) _podcastCommands.Children.Add(follow);
            _podcastCommands.Children.Add(PodcastButton("Link_Copy", () => { if (Current()) CopyLink("show", show.Id); }));
        }

        var markers = new List<(string Id, Button Button)>();
        void Present(PodcastShelf snapshot, string focus = "")
        {
            int stamp = ++revision;
            shelf = snapshot;
            bool Valid() => Current() && stamp == revision && !saving;
            if (show != null && localReady)
            {
                bool following = snapshot.Follows(show.Id);
                var named = snapshot.Shows.Find(p => p.Id == show.Id);
                if (named != null && string.IsNullOrWhiteSpace(show.Name)) _nav.Header = named.Name;
                var action = PodcastButton(following ? "Pod_Unfollow" : "Pod_Follow", () =>
                {
                    if (Valid()) Edit(snapshot, snapshot.Subscription(show), "");
                });
                action.IsEnabled = following || !string.IsNullOrWhiteSpace(show.Name);
                _podcastCommands.Children[followSlot] = action;
                follow = action;
            }
            _podcastStatus.Text = showFailed || !localReady ? Loc.S("Load_Failed")
                : snapshot.Missing > 0 ? Loc.S("Pod_Partial")
                : feed && snapshot.Shows.Count == 0 ? Loc.S("Pod_Empty")
                : episodes.Count == 0 ? Loc.S("Pod_NoEpisodes")
                : feed ? Loc.S("Pod_Latest") : Loc.Plural("Episodes", episodes.Count);

            _artGen++;
            markers.Clear();
            rows.Items.Clear();
            MarksOf(rows).Clear();
            queue = new List<Track>();
            for (int i = 0; i < episodes.Count; i++)
            {
                var episode = episodes[i];
                var status = snapshot.Status(episode.Id);
                string name = string.IsNullOrWhiteSpace(show?.Name) ? episode.PodcastName : show.Name;
                string detail = name;
                void Add(string value)
                {
                    if (value.Length > 0) detail = detail.Length == 0 ? value : detail + " · " + value;
                }
                long position = status.Resume(episode.DurationMs);
                if (status.Played) Add(Loc.S("Pod_Played"));
                else if (position > 0) Add(Loc.Format("Home_ResumeFormat", Wire.TimeText(position)));
                Add(episode.ReleaseDate);
                var track = new Track
                {
                    Id = episode.Id, Name = episode.Title, ArtistLine = detail, AlbumName = name,
                    ArtworkUrl = episode.ArtworkUrl.Length == 0 ? show?.ArtworkUrl ?? "" : episode.ArtworkUrl,
                    DurationMs = episode.DurationMs, IsEpisode = true,
                };
                var row = (Grid)MakeTrackRow(rows, track, i);
                // Keep transient progress out of queue and system media metadata.
                track.ArtistLine = name;
                queue.Add(track);
                if (!localReady) { rows.Items.Add(row); continue; }
                row.ColumnDefinitions.Add(ColAuto());
                var mark = PodcastButton(status.Played ? "Pod_UnplayedAction" : "Pod_PlayedAction", () =>
                {
                    if (Valid() && !Active(episode.Id)) Edit(snapshot, snapshot.Mark(episode.Id), episode.Id);
                });
                markers.Add((episode.Id, mark));
                mark.IsEnabled = !Active(episode.Id);
                AutomationProperties.SetName(mark, mark.Content + ": " + episode.Title);
                Grid.SetColumn(mark, 4);
                row.Children.Add(mark);
                rows.Items.Add(row);
                if (focus == episode.Id)
                {
                    rows.ScrollIntoView(row);
                    mark.Focus(FocusState.Programmatic);
                }
            }
        }

        async void Edit(PodcastShelf source, string body, string id)
        {
            if (!localReady || !Current() || source != shelf || saving || (id != "" && Active(id))) return;
            // The outgoing play can finish after the row is displayed and
            // before the next timer tick. Never invert an obsolete marker.
            if (id != "" && savedVersion != DeezerCore.DZPodcastProgressVersion())
            {
                RefreshProgress();
                return;
            }
            saving = true;
            revision++;
            rows.IsEnabled = follow.IsEnabled = false;
            _podcastStatus.Text = Loc.S("Status_Loading");
            var write = Task.Run(() =>
            {
                if (profile != Volatile.Read(ref _profileVersion) || view != Volatile.Read(ref _browseGen)) return null;
                return PodcastShelf.Read(DeezerCore.TakeJson(DeezerCore.DZPodcastLibraryJSON(owner, body)), owner);
            });
            _podcastWrite = write;
            var updated = await write;
            if (!Current()) return;
            saving = false;
            if (updated == null)
            {
                _podcastStatus.Text = Loc.S("Pod_EditFailed");
                _refreshProgress = null;
                return;
            }
            rows.IsEnabled = true;
            if (feed)
            {
                updated.UpdateFeed(source);
                episodes = updated.Latest;
            }
            Present(updated, id);
            RefreshProgress();
        }

        Present(shelf);
        ReturnToPlace();
        if (!localReady) { _refreshProgress = null; return; }
        _refreshProgress = RefreshProgress;
        RefreshProgress();
        async void RefreshProgress()
        {
            if (!Current()) return;
            bool changed = ObservePlayback();
            // The edit reply may predate completion. Keep the pending read
            // until the write settles, without resending the edit.
            if (saving) return;
            if (!progressPending)
            {
                if (changed)
                    foreach (var marker in markers) marker.Button.IsEnabled = marker.Id != playing;
                return;
            }
            progressPending = false;
            int stamp = ++revision;
            var updated = await Task.Run(() => PodcastShelf.Read(
                DeezerCore.TakeJson(DeezerCore.DZPodcastLibraryJSON(owner, "{\"action\":\"library\"}")), owner));
            if (!Current() || stamp != revision) return;
            if (updated == null)
            {
                _podcastStatus.Text = Loc.S("Load_Failed");
                rows.IsEnabled = follow.IsEnabled = false;
                _refreshProgress = null;
                return;
            }
            if (feed) { updated.UpdateFeed(shelf); episodes = updated.Latest; }
            Present(updated);
        }
    }
}
