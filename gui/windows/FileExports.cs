using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Text.Json;
using System.Threading.Tasks;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;

namespace OpenDeezer;

public sealed partial class MainWindow
{
    private ContentDialog? _fileDialog;

    private void LeaveFileExports()
    {
        var old = _fileDialog;
        _fileDialog = null;
        old?.Hide();
    }

    private async void ShowFileExports(string kind = "", string id = "", string title = "")
    {
        if (_fileDialog != null || !_loggedIn || _listener == "" || _quitting) return;
        var owner = _listener;
        var version = _profileVersion;
        var panel = new StackPanel { Spacing = 10, MaxWidth = 460 };
        var dialog = new ContentDialog
        {
            XamlRoot = Content.XamlRoot, FlowDirection = Loc.FlowDirection,
            Title = Loc.S("Files_Title"), CloseButtonText = Loc.S("Btn_Close"),
            Content = new ScrollViewer { MaxHeight = 510, Content = panel }
        };
        _fileDialog = dialog;
        bool Current() => _fileDialog == dialog && _loggedIn && !_quitting &&
                          _listener == owner && _profileVersion == version;
        dialog.Closing += (_, _) => { if (_fileDialog == dialog) _fileDialog = null; };
        dialog.Opened += async (_, _) =>
        {
            var view = new FileView(panel, Current, request => DeezerCore.FileCommand(owner, request));
            await view.Run(kind, id, title, _appHwnd, _settings.Quality, _account.CanHq, _account.CanHifi);
        };
        await ShowDialog(dialog);
        if (_fileDialog == dialog) _fileDialog = null;
    }

    private sealed class FileView
    {
        private record Job([property: System.Text.Json.Serialization.JsonPropertyName("job")] string JobId, string Kind, string Id, string Directory, string State,
                           int Count, int Completed, int Failed, int Quality, string Code = "")
        {
            public bool Active => State is "running" or "queued";
        }
        private record Row(int Index, string Id, string Title, string State, long Bytes, long Total, string Code = "");
        private record Reply(string Status, string Scope, string Job = "", Job[]? Jobs = null, Row[]? Rows = null);

        private readonly Func<bool> current;
        private readonly Func<string, string> send;
        private readonly StackPanel body = new() { Spacing = 8 };
        private readonly TextBlock notice = Label("");
        private readonly Dictionary<string, Button> buttons = new();
        private readonly Dictionary<int, TextBlock> lines = new();
        private Button openFolder = null!;
        private Button cancel = null!;
        private Button retry = null!;
        private Button remove = null!;
        private Button previous = null!;
        private Button next = null!;
        private readonly TextBlock summary = Label("");
        private string scope = "", selected = "";
        private int offset, generation;
        private bool writing, polling;
        private static readonly JsonSerializerOptions Json = new(JsonSerializerDefaults.Web);

        internal FileView(StackPanel panel, Func<bool> current, Func<string, string> send)
        {
            this.current = current;
            this.send = send;
            panel.Children.Add(notice);
            panel.Children.Add(body);
        }

        private static TextBlock Label(string text) => new() { Text = text, TextWrapping = TextWrapping.Wrap };
        private static Button ActionButton(string key) => new() { Content = Label(Loc.S(key)) };
        private static string Quality(int q) => Loc.S(q switch { 2 => "Files_Flac", 1 => "Files_High", _ => "Files_Normal" });
        private static string State(string state, string code) => Loc.S(code switch
        {
            "permission" => "Files_Permission",
            "preview" => "Files_Preview",
            "premium" => "Menu_DownloadRequiresPremium",
            _ => state switch
            {
                "queued" => "Files_Pending", "running" => "Files_Running",
                "completed" => "Files_Done", "canceled" => "Files_Canceled", _ => "Files_Failed"
            }
        });

        private async Task<Reply?> Request(object command)
        {
            try
            {
                var request = JsonSerializer.Serialize(command);
                return await Task.Run(() => JsonSerializer.Deserialize<Reply>(send(request), Json));
            }
            catch { return null; }
        }

        internal async Task Run(string kind, string id, string title, IntPtr hwnd, int quality, bool high, bool hifi)
        {
            notice.Text = Loc.S("Status_Loading");
            var first = await Request(new { action = "list" });
            if (!current()) return;
            if (first?.Status != "ok" || string.IsNullOrEmpty(first.Scope))
            {
                notice.Text = Loc.S("Files_Error");
                return;
            }
            scope = first.Scope;
            notice.Text = "";
            if (kind != "")
            {
                var path = await Task.Run(DeezerCore.DownloadDir);
                if (!current()) return;
                Draft(kind, id, title, hwnd, quality, high, hifi, path);
            }
            else ListJobs(first);
            while (current())
            {
                await Task.Delay(1000);
                if (current() && polling && !writing) await Refresh();
            }
        }

        private void Draft(string kind, string id, string title, IntPtr hwnd, int quality, bool high, bool hifi, string path)
        {
            var folder = new TextBox { Header = Loc.S("Settings_DownloadFolder"), Text = path };
            var browse = ActionButton("Btn_Browse");
            var format = new ComboBox { Header = Loc.S("Files_Quality") };
            format.Items.Add(Quality(0));
            if (high) format.Items.Add(Quality(1));
            if (high && hifi) format.Items.Add(Quality(2));
            format.SelectedIndex = Math.Clamp(quality, 0, format.Items.Count - 1);
            CheckBox Option(string key) => new() { Content = Label(Loc.S(key)) };
            var grouped = Option("Files_Group");
            var tags = Option("Files_Tags");
            var lyrics = Option("Files_Lyrics");
            var replace = Option("Files_Replace");
            var submit = ActionButton("Btn_Download");
            browse.Click += async (_, _) =>
            {
                if (!current() || writing || !browse.IsEnabled) return;
                browse.IsEnabled = submit.IsEnabled = false;
                try
                {
                    var picker = new Windows.Storage.Pickers.FolderPicker();
                    picker.FileTypeFilter.Add("*");
                    WinRT.Interop.InitializeWithWindow.Initialize(picker, hwnd);
                    var chosen = await picker.PickSingleFolderAsync();
                    if (current() && chosen != null) folder.Text = chosen.Path;
                }
                catch { if (current()) notice.Text = Loc.S("Files_Permission"); }
                finally { if (current()) browse.IsEnabled = submit.IsEnabled = true; }
            };
            submit.Click += async (_, _) =>
            {
                if (!current() || writing || !submit.IsEnabled || !body.Children.Contains(submit)) return;
                if (!Path.IsPathFullyQualified(folder.Text))
                {
                    notice.Text = Loc.S("Files_Permission");
                    return;
                }
                submit.IsEnabled = browse.IsEnabled = false;
                await Write(new { action = "enqueue", scope, kind, id, directory = folder.Text,
                    quality = format.SelectedIndex, metadata = tags.IsChecked == true,
                    lyrics = lyrics.IsChecked == true, replace = replace.IsChecked == true,
                    pattern = grouped.IsChecked == true ? "{artist}/{album}/{number} {title}" : "" });
            };
            foreach (var control in new UIElement[] { Label(title), format, folder, browse, grouped, tags,
                Label(Loc.S("Files_TagHelp")), lyrics, replace, Label(Loc.S("Files_Keep")), submit })
                body.Children.Add(control);
        }

        // A write or navigation supersedes a pending poll. An ambiguous write
        // always retires the form and reads the queue, never resends the command.
        private async Task Write(object command)
        {
            if (writing || !current()) return;
            writing = true;
            polling = false;
            generation++;
            notice.Text = Loc.S("Status_Loading");
            var reply = await Request(command);
            if (!current()) return;
            if (reply?.Status == "listener" || (reply?.Scope?.Length > 0 && reply.Scope != scope))
            {
                Expired();
                return;
            }
            var message = reply?.Status switch
            {
                "ok" when reply.Scope == scope && !string.IsNullOrEmpty(reply.Job) => "",
                "full" => Loc.S("Files_Full"),
                "premium" => Loc.S("Menu_DownloadRequiresPremium"),
                "changed" => Loc.S("Files_Changed"),
                "invalid" => Loc.S("Files_Permission"),
                "rejected" => Loc.S("Files_Failed"),
                _ => Loc.S("Files_Check")
            };
            writing = false;
            await Navigate("", 0, message);
        }

        private void Expired()
        {
            generation++;
            polling = false;
            body.Children.Clear();
            notice.Text = Loc.S("Files_Changed");
        }

        private async Task Navigate(string job, int start, string message = "")
        {
            if (!current() || writing) return;
            selected = job;
            offset = start;
            polling = false;
            body.Children.Clear();
            buttons.Clear();
            lines.Clear();
            notice.Text = message;
            if (job != "") Details(job);
            await Refresh();
        }

        private async Task Refresh()
        {
            int read = ++generation;
            var reply = await Request(new { action = selected == "" ? "list" : "rows", scope, job = selected, offset });
            if (!current() || read != generation) return;
            if (reply?.Status == "listener" || (reply?.Scope?.Length > 0 && reply.Scope != scope))
            {
                Expired();
                return;
            }
            if (reply?.Status == "changed" && selected != "")
            {
                await Navigate("", 0, Loc.S("Files_Changed"));
                return;
            }
            if (reply?.Status != "ok" || reply.Scope != scope)
            {
                polling = false;
                body.Children.Clear();
                notice.Text = Loc.S("Files_Error");
                var refresh = ActionButton("Action_Retry");
                refresh.Click += async (_, _) => { if (body.Children.Contains(refresh)) await Navigate("", 0); };
                body.Children.Add(refresh);
                return;
            }
            if (selected == "") ListJobs(reply);
            else if (reply.Jobs is [var match] && match.JobId == selected) Render(match, reply.Rows ?? []);
            else Expired();
        }

        private static string Describe(Job job)
        {
            string type = Loc.S(job.Kind switch { "album" => "Files_Album", "playlist" => "Files_Playlist", _ => "Files_Track" });
            return $"{type} {job.Id} · #{job.JobId}\n{State(job.State, job.Code)}  {job.Completed}/{job.Count} · {Quality(job.Quality)}" +
                   (job.Failed > 0 ? $"\n{Loc.S("Files_Failed")} {job.Failed}" : "");
        }

        private void ListJobs(Reply reply)
        {
            var jobs = reply.Jobs ?? [];
            polling = jobs.Any(j => j.Active);
            var ids = jobs.Select(j => j.JobId).ToHashSet();
            // Keep the focus target bound to a single job across refreshes.
            foreach (var key in buttons.Keys.Where(key => !ids.Contains(key)).ToArray())
            {
                body.Children.Remove(buttons[key]);
                buttons.Remove(key);
            }
            if (jobs.Length == 0) body.Children.Add(Label(Loc.S("Files_Empty")));
            foreach (var job in jobs)
            {
                string key = job.JobId;
                if (!buttons.TryGetValue(key, out var button))
                {
                    button = new Button { Content = Label(""), HorizontalAlignment = HorizontalAlignment.Stretch };
                    buttons.Add(key, button);
                    button.Click += async (_, _) =>
                    {
                        if (buttons.GetValueOrDefault(key) == button) await Navigate(key, 0);
                    };
                    body.Children.Add(button);
                }
                string text = Describe(job);
                ((TextBlock)button.Content).Text = text;
                AutomationProperties.SetName(button, text);
            }
        }

        private void Details(string key)
        {
            cancel = ActionButton("Files_Cancel");
            retry = ActionButton("Action_Retry");
            remove = ActionButton("Queue_Remove");
            previous = ActionButton("Files_Previous");
            next = ActionButton("Files_Next");
            var back = ActionButton("Files_Title");
            back.Click += async (_, _) => { if (body.Children.Contains(back)) await Navigate("", 0); };
            body.Children.Add(back);
            summary.Text = Loc.S("Status_Loading");
            body.Children.Add(summary);
            // Never change a focused Cancel into a Retry or Remove.
            void Add(Button button, string action)
            {
                button.Visibility = Visibility.Collapsed;
                button.Click += async (_, _) =>
                {
                    if (current() && !writing && selected == key && body.Children.Contains(button) &&
                        button.Visibility == Visibility.Visible)
                        await Write(new { action, scope, job = key });
                };
                body.Children.Add(button);
            }
            openFolder = ActionButton("Files_Open");
            openFolder.Visibility = Visibility.Collapsed;
            openFolder.Click += async (sender, _) =>
            {
                if (sender is not Button button || button != openFolder || !current() ||
                    selected != key || button.Tag is not string path || !button.IsEnabled) return;
                button.IsEnabled = false;
                try
                {
                    var folder = await Windows.Storage.StorageFolder.GetFolderFromPathAsync(path);
                    if (current() && selected == key && button == openFolder &&
                        !await Windows.System.Launcher.LaunchFolderAsync(folder))
                        notice.Text = Loc.S("Files_OpenError");
                }
                catch
                {
                    if (current() && button == openFolder) notice.Text = Loc.S("Files_OpenError");
                }
                finally { if (current()) button.IsEnabled = true; }
            };
            body.Children.Add(openFolder);
            Add(cancel, "cancel");
            Add(retry, "retry");
            Add(remove, "remove");
            foreach (var page in new[] { previous, next })
            {
                page.Visibility = Visibility.Collapsed;
                int target = offset + (page == previous ? -100 : 100);
                page.Click += async (_, _) =>
                {
                    if (current() && selected == key && page.Visibility == Visibility.Visible && body.Children.Contains(page))
                        await Navigate(key, target);
                };
                body.Children.Add(page);
            }
        }

        private void Render(Job job, Row[] rows)
        {
            polling = job.Active;
            summary.Text = Describe(job) + "\n" + job.Directory;
            openFolder.Tag = job.Directory;
            openFolder.Visibility = job.Completed > 0 && Path.IsPathFullyQualified(job.Directory)
                ? Visibility.Visible : Visibility.Collapsed;
            cancel.Visibility = job.Active ? Visibility.Visible : Visibility.Collapsed;
            retry.Visibility = job.State is "failed" or "canceled" ? Visibility.Visible : Visibility.Collapsed;
            remove.Visibility = job.Active ? Visibility.Collapsed : Visibility.Visible;
            previous.Visibility = offset > 0 ? Visibility.Visible : Visibility.Collapsed;
            next.Visibility = job.Count > offset + 100 ? Visibility.Visible : Visibility.Collapsed;
            foreach (var row in rows)
            {
                if (!lines.TryGetValue(row.Index, out var line))
                {
                    lines[row.Index] = line = Label("");
                    body.Children.Add(line);
                }
                string progress = row.Total > 0 ? $"  {Wire.ByteText(row.Bytes)} / {Wire.ByteText(row.Total)}"
                    : row.Bytes > 0 ? "  " + Wire.ByteText(row.Bytes) : "";
                line.Text = $"{row.Index}. {(string.IsNullOrEmpty(row.Title) ? row.Id : row.Title)}\n{State(row.State, row.Code)}{progress}";
            }
        }
    }
}
