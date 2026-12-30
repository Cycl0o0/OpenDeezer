// Local collections are independent of file exports. The screen owns the
// approval and its poll loop. The engine owns the job across dismissals.
using System;
using System.Collections.Generic;
using System.Threading.Tasks;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;

namespace OpenDeezer;

public sealed partial class MainWindow
{
    private ContentDialog? _savedDialog;
    private readonly Button _saveList = new() { Visibility = Visibility.Collapsed };
    private SavedSource? _saveTarget;
    private long _badgeVersion = -1;
    private bool _readingBadges;

    private void LeaveSavedLists()
    {
        var dialog = _savedDialog;
        _savedDialog = null;
        dialog?.Hide();
        _saveTarget = null;
        _saveList.Visibility = Visibility.Collapsed;
        _badgeVersion = -1;
        _offlineIds.Clear();
        ShowRowMarks();
    }

    private void SetSaveTarget(SavedSource? source)
    {
        _saveTarget = source;
        _saveList.Visibility = source != null && _account.Premium ? Visibility.Visible : Visibility.Collapsed;
        ApplyTracksActionBar();
    }

    private static string SavedMessage(string state) => state switch
    {
        "idle" or "ok" => "",
        "estimate" => Loc.S("Saved_Checking"),
        "download" => Loc.S("Status_Downloading"),
        "complete" => Loc.S("Saved_Done"),
        "cancelled" => Loc.S("Saved_Cancelled"),
        "busy" => Loc.S("Saved_Busy"),
        "disabled" => Loc.S("Saved_Disabled"),
        "full" => Loc.S("Saved_Full"),
        "changed" or "stale" => Loc.S("Saved_Changed"),
        "listener" => Loc.S("Saved_Profile"),
        "network" or "offline" => Loc.S("NoInternet_Title"),
        _ => Loc.S("Saved_Error")
    };

    private static string SavedStatus(SavedReply reply)
    {
        var lines = new List<string>();
        if (reply.Source != null) lines.Add(reply.Source.Name);
        if (reply.Status == "ready" && reply.Estimate is { } e)
        {
            lines.Add(Loc.Format("Saved_Counts", e.Rows, e.Cached, e.Missing));
            lines.Add(Loc.Format("Saved_Space", Wire.ByteText(e.Required), Wire.ByteText(e.Available)));
            if (e.Skipped.Count > 0) lines.Add(Loc.Format("Saved_Skipped", string.Join(", ", e.Skipped)));
            if (!reply.CanStart) lines.Add(Loc.S("Saved_Full"));
        }
        else
        {
            lines.Add(SavedMessage(reply.Status));
            if (reply.Progress is { } progress)
            {
                lines.Add(Loc.Format("Saved_Progress", progress.Completed, progress.Total,
                    Wire.ByteText(progress.Downloaded + progress.InFlight)));
                if (progress.Skipped > 0) lines.Add(Loc.Format("Saved_Skipped", progress.Skipped));
            }
        }
        return string.Join("\n", lines);
    }

    private async void ShowSavedLists(SavedSource? target = null, bool cold = false)
    {
        if (_savedDialog != null || (!cold && (_listener == "" || !_loggedIn))) return;
        int profile = _profileVersion;
        var page = Content;
        var navigation = _nav.Content;
        var panel = new StackPanel { Spacing = 10, MinWidth = 268, MaxWidth = 460 };
        var dialog = new ContentDialog
        {
            XamlRoot = page.XamlRoot, Title = Loc.S("Saved_Title"),
            Content = new ScrollViewer { Content = panel, MaxHeight = 540 },
            CloseButtonText = Loc.S("Btn_Close")
        };
        _savedDialog = dialog;
        bool Current() => _savedDialog == dialog && profile == _profileVersion &&
            ReferenceEquals(page, Content) && (cold || ReferenceEquals(navigation, _nav.Content));

        void Revoke()
        {
            // Profile invalidation must bypass the removal-in-progress close guard.
            if (_savedDialog == dialog) _savedDialog = null;
            dialog.Hide();
        }

        var status = new TextBlock { Text = Loc.S("Status_Loading"), TextWrapping = TextWrapping.Wrap };
        AutomationProperties.SetLiveSetting(status, Microsoft.UI.Xaml.Automation.Peers.AutomationLiveSetting.Polite);
        var progress = new ProgressBar { Visibility = Visibility.Collapsed };
        var jobs = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 8 };
        var picker = new ComboBox { HorizontalAlignment = HorizontalAlignment.Stretch };
        var rows = new ListView { Height = 190, SelectionMode = ListViewSelectionMode.Single };
        var totals = new TextBlock { Style = Themed("SecondaryText"), TextWrapping = TextWrapping.Wrap };
        var tools = new StackPanel { Spacing = 6 };
        AutomationProperties.SetName(picker, Loc.S("Saved_Title"));
        AutomationProperties.SetName(rows, Loc.S("Saved_Tracks"));
        AutomationProperties.SetName(progress, Loc.S("Saved_Checking"));
        foreach (var element in new UIElement[] {status, progress, jobs, picker, totals, rows, tools})
            panel.Children.Add(element);

        static Button Add(StackPanel box, string key)
        {
            var button = new Button { Content = Loc.S(key) };
            box.Children.Add(button);
            return button;
        }

        var approve = Add(jobs, "Btn_Download");
        var cancel = Add(jobs, "Btn_Cancel");
        var play = Add(tools, "Autoplay_Play");
        play.HorizontalAlignment = HorizontalAlignment.Stretch;
        var refresh = Add(tools, "Saved_Refresh");
        var remove = Add(tools, "Settings_CacheRemove");
        var confirm = Add(tools, "Saved_Forget");
        var keep = Add(tools, "Btn_Cancel");
        var retry = Add(panel, "Saved_Reload");
        SavedLibrary? library = null;
        SavedReply? active = null;
        SavedList? selected = null, removing = null;
        var lists = new List<SavedList>();
        int serial = 0;
        bool busy = true, playing = false, started = false, removingNow = false;
        bool CanWrite() => !cold && _account.Premium;

        void Controls()
        {
            bool quoting = active?.Active == true;
            bool available = selected != null && !busy && !playing;
            bool confirming = removing != null;
            bool visible = lists.Count != 0;
            picker.Visibility = rows.Visibility = totals.Visibility = tools.Visibility =
                visible ? Visibility.Visible : Visibility.Collapsed;
            picker.IsEnabled = rows.IsEnabled = !busy && !playing && !confirming;
            approve.Visibility = active?.CanStart == true && CanWrite() ? Visibility.Visible : Visibility.Collapsed;
            cancel.Visibility = quoting ? Visibility.Visible : Visibility.Collapsed;
            approve.IsEnabled = cancel.IsEnabled = !busy && !playing;
            play.Visibility = remove.Visibility = confirming ? Visibility.Collapsed : Visibility.Visible;
            refresh.Visibility = !confirming && CanWrite() ? Visibility.Visible : Visibility.Collapsed;
            confirm.Visibility = keep.Visibility = confirming ? Visibility.Visible : Visibility.Collapsed;
            play.IsEnabled = available && rows.SelectedIndex >= 0 &&
                rows.SelectedIndex < selected!.Tracks.Count && selected.Tracks[rows.SelectedIndex].Playable;
            refresh.IsEnabled = remove.IsEnabled = available && !quoting;
            confirm.IsEnabled = keep.IsEnabled = available && !quoting;
            retry.Visibility = busy || quoting || playing || confirming ? Visibility.Collapsed : Visibility.Visible;
        }

        void SelectList()
        {
            removing = null;
            int index = picker.SelectedIndex;
            selected = index >= 0 && index < lists.Count ? lists[index] : null;
            rows.ItemsSource = null;
            if (selected != null)
            {
                var names = new List<string>();
                int playable = 0, first = -1;
                foreach (var song in selected.Tracks)
                {
                    if (song.Playable) { playable++; if (first < 0) first = names.Count; }
                    string name = song.Name + (string.IsNullOrEmpty(song.Artist) ? "" : " — " + song.Artist);
                    names.Add(song.Playable ? name : Loc.Format("Saved_Pending", name));
                }
                totals.Text = Loc.Format("Saved_Available", playable, names.Count);
                rows.ItemsSource = names;
                rows.SelectedIndex = first;
            }
            Controls();
        }

        void Display(List<SavedList> snapshot, SavedSource? focus)
        {
            picker.Items.Clear();
            lists = snapshot;
            foreach (var list in lists) picker.Items.Add(list.Source.Name);
            int next = lists.FindIndex(x => x.Source.Matches(focus));
            picker.SelectedIndex = next < 0 && lists.Count > 0 ? 0 : next;
            SelectList();
        }

        async Task Run(string action, SavedSource? request = null, string job = "")
        {
            if (!Current() || library == null || (cold && action is not ("list" or "forget"))) return;
            int turn = ++serial;
            bool Live() => Current() && serial == turn;
            busy = true;
            Controls();
            if (action == "prepare")
            {
                status.Visibility = Visibility.Visible;
                status.Text = Loc.S("Saved_Checking");
            }
            var response = await library.Request(action, request, job);
            if (!Live()) return;
            // Reattach before preparing. A failed earlier transfer must not
            // block an explicit new request. An active foreign quote stays put.
            if (action == "status" && request != null)
            {
                if (response.Status == "idle" || (!response.Active && !string.IsNullOrEmpty(response.Job)))
                {
                    response = await library.Request("prepare", request);
                    if (!Live()) return;
                }
                if (response.Active && !request.Matches(response.Source))
                {
                    status.Visibility = Visibility.Visible;
                    status.Text = Loc.S("Saved_Busy");
                    busy = false;
                    Controls();
                    return;
                }
            }

            while (Live())
            {
                if (response.Status == "listener") { Revoke(); return; }
                if (response.Active && ((job.Length > 0 && job != response.Job) ||
                    (request != null && !request.Matches(response.Source))))
                    response = new SavedReply("stale");
                active = response.Active ? response : null;
                string message = SavedStatus(response);
                if (response.Status == "ready" && !response.CanStart)
                {
                    var release = await library.Request("cancel", job: response.Job);
                    if (!Live()) return;
                    if (release.Status == "listener") { Revoke(); return; }
                    if (release.Status != "cancelled") message += "\n" + SavedMessage(release.Status);
                    active = null;
                }
                if (active?.Running != true)
                {
                    // A terminal status may publish the last row. Always list second.
                    var snapshot = action == "list" ? response : await library.Request("list");
                    if (!Live()) return;
                    if (snapshot.Status == "listener") { Revoke(); return; }
                    Display(snapshot.Collections ?? new(), request ?? response.Source ?? selected?.Source);
                    if (snapshot.Status != "ok")
                    {
                        // A failed shelf read must never hide the quote behind an enabled Download button.
                        string error = SavedMessage(snapshot.Status);
                        message = message.Length == 0 ? error : message + "\n" + error;
                    }
                    else if (lists.Count == 0 && message == "") message = Loc.S("Saved_Empty");
                }
                status.Text = message;
                status.Visibility = message == "" ? Visibility.Collapsed : Visibility.Visible;
                progress.Visibility = response.Running ? Visibility.Visible : Visibility.Collapsed;
                progress.IsIndeterminate = response.Progress == null || response.Progress.Total <= 0;
                if (response.Progress is { Total: > 0 } progressInfo)
                {
                    progress.Maximum = progressInfo.Total;
                    progress.Value = Math.Clamp(progressInfo.Completed, 0, progressInfo.Total);
                }
                busy = false;
                Controls();
                if (!response.Running) return;
                job = response.Job;
                await Task.Delay(500);
                if (!Live()) return;
                response = await library.Request("status", job: job);
            }
        }

        async Task Start()
        {
            if (started || !Current()) return;
            started = true;
            string owner = await Task.Run(DeezerCore.SavedOwner);
            if (!Current()) return;
            if (string.IsNullOrEmpty(owner))
            {
                status.Text = Loc.S("Saved_Profile");
                return;
            }
            library = new SavedLibrary(owner, DeezerCore.SavedCommand, DeezerCore.SavedOwner);
            await Run(cold ? "list" : "status", target);
        }

        picker.SelectionChanged += (_, _) => SelectList();
        rows.SelectionChanged += (_, _) => Controls();
        approve.Click += async (_, _) =>
        {
            if (busy || playing || !CanWrite() || active?.CanStart != true) return;
            await Run("start", job: active.Job);
        };
        cancel.Click += async (_, _) =>
        {
            if (busy || playing || active == null) return;
            await Run("cancel", job: active.Job);
        };
        refresh.Click += async (_, _) =>
        {
            if (busy || playing || active != null || selected == null || !CanWrite()) return;
            await Run("prepare", selected.Source);
        };
        retry.Click += async (_, _) =>
        {
            if (busy || playing || active != null) return;
            await Run(cold ? "list" : "status");
        };
        remove.Click += (_, _) =>
        {
            if (busy || playing || active != null || selected == null) return;
            removing = selected;
            totals.Text = Loc.Format("Saved_RemoveQuestion", selected.Source.Name);
            Controls();
        };
        keep.Click += (_, _) => SelectList();
        confirm.Click += async (_, _) =>
        {
            if (busy || playing || active != null || removing == null || removing != selected) return;
            var source = removing.Source;
            removing = null;
            removingNow = true;
            try { await Run("forget", source); }
            finally { removingNow = false; }
        };
        play.Click += async (_, _) =>
        {
            if (!Current() || library == null || playing || busy || removing != null || selected == null) return;
            if (_connectedAddr != "" || _queueSyncPending != 0 || !_playChain.IsCompleted)
            {
                status.Visibility = Visibility.Visible;
                status.Text = Loc.S("Saved_Local");
                return;
            }
            playing = true;
            Controls();
            var displayed = selected;
            int position = rows.SelectedIndex;
            int replacement = _queueReplacement;
            var chain = _playChain;
            long version = DeezerCore.DZQueueVersion();
            var snapshot = await library.Request("list");
            if (!Current()) return;
            playing = false;
            if (snapshot.Status == "listener") { Revoke(); return; }
            var fresh = snapshot.Collections?.Find(x => x.Source.Matches(displayed.Source));
            var queue = fresh?.Queue(displayed, position);
            if (snapshot.Status != "ok" || queue == null || _connectedAddr != "" ||
                _queueSyncPending != 0 || replacement != _queueReplacement ||
                chain != _playChain || !_playChain.IsCompleted || version != DeezerCore.DZQueueVersion())
            {
                Display(snapshot.Collections ?? new(), displayed.Source);
                // The default first track is not a replacement for the occurrence
                // the listener chose. Require another explicit selection.
                rows.SelectedIndex = -1;
                status.Visibility = Visibility.Visible;
                status.Text = SavedMessage(snapshot.Status == "ok" ? "changed" : snapshot.Status);
                Controls();
                return;
            }
            if (cold)
            {
                if (_offlinePlayBtn != null) _offlinePlayBtn.IsEnabled = true;
                PlayOffline(queue.Value.Songs, queue.Value.Index);
            }
            else PlayFrom(queue.Value.Songs, queue.Value.Index);
            dialog.Hide();
        };
        Controls();
        dialog.Opened += async (_, _) => await Start();
        dialog.Closing += (_, e) =>
        {
            if (Current() && removingNow) { e.Cancel = true; return; }
            if (_savedDialog == dialog) _savedDialog = null;
            serial++;
        };
        await ShowDialog(dialog);
        if (_savedDialog == dialog) _savedDialog = null;
        if (profile != _profileVersion || !ReferenceEquals(Content, page)) return;
        if (cold) ShowNoInternet();
        else if (!cold) SeedOfflineIds();
    }
}
