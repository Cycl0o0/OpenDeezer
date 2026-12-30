// Library files. The download folder stays the folder for downloads.
// The save picker returns before the write, and that return is the confirm.
// When the chosen file has a path, the engine writes that path. When it does
// not, the engine writes a cache file and those bytes are copied onto the
// chosen file. A failed copy leaves the chosen file where it was.
// Import and restore show the file and write only from Save or Restore.
// The preview is a panel on the Settings page, under the buttons.

using System;
using System.Collections.Generic;
using System.IO;
using System.Threading.Tasks;
using Microsoft.UI.Dispatching;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Media;
using Windows.Storage;
using Windows.Storage.Pickers;
using Windows.Storage.Streams;
using System.Text.Json.Nodes;

namespace OpenDeezer;

internal sealed class LibraryFiles : StackPanel
{
    enum Slot { None, Export, Import, Restore }

    readonly IntPtr _hwnd;
    readonly Func<string> _listener; // the key of who is on screen
    readonly DispatcherQueueTimer? _timer;
    readonly Button _exportBtn;
    readonly Button _backupBtn;
    readonly Button _importBtn;
    readonly Button _restoreBtn;
    readonly TextBlock _note;
    readonly Border _preview;
    readonly TextBlock _title;
    readonly StackPanel _body;
    readonly Button _closeBtn;
    readonly Button _saveBtn;
    readonly Button _retryBtn;

    bool _dead;
    bool _busy;
    bool _picking;
    bool _reading;
    bool _previewOpen;
    bool _activeRestore;
    Slot _slot = Slot.None;
    long _importGen;
    long _restoreGen;
    string _importJson = "";
    string _restoreJson = "";
    string _importCode = "";
    string _restoreCode = "";
    string _sectionNote = "";

    internal LibraryFiles(IntPtr hwnd, Func<string> listener)
    {
        _hwnd = hwnd;
        _listener = listener;
        var queue = DispatcherQueue.GetForCurrentThread();
        _timer = queue?.CreateTimer();
        if (_timer != null)
        {
            _timer.Interval = TimeSpan.FromMilliseconds(400);
            _timer.Tick += (_, _) =>
            {
                if (!PollOnce()) _timer.Stop();
            };
        }

        Spacing = 4;
        FlowDirection = Loc.FlowDirection;
        Children.Add(new TextBlock
        {
            Text = Loc.S("Impex_LibraryFiles"),
            FontWeight = FontWeights.SemiBold,
        });

        _exportBtn = AddAction("Impex_ExportLikes", "Impex_ExportLikesDesc", OnExport);
        _backupBtn = AddAction("Impex_Backup", "Impex_BackupDesc", OnBackup);
        _importBtn = AddAction("Impex_Import", "Impex_ImportDesc", OnImport);
        _restoreBtn = AddAction("Impex_Restore", "Impex_RestoreDesc", OnRestore);

        _note = new TextBlock { TextWrapping = TextWrapping.Wrap, Style = MainWindow.Themed("SecondaryText"), Visibility = Visibility.Collapsed };
        Children.Add(_note);

        _title = new TextBlock { FontWeight = FontWeights.SemiBold, TextWrapping = TextWrapping.Wrap };
        _body = new StackPanel { Spacing = 4 };
        var scroll = new ScrollViewer
        {
            Content = _body,
            MaxHeight = 280,
            HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
            VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
        };
        _closeBtn = new Button { Content = Loc.S("Btn_Close"), HorizontalAlignment = HorizontalAlignment.Left };
        AutomationProperties.SetName(_closeBtn, Loc.S("Btn_Close"));
        _saveBtn = new Button { Content = Loc.S("Btn_Save"), HorizontalAlignment = HorizontalAlignment.Right, Visibility = Visibility.Collapsed };
        AutomationProperties.SetName(_saveBtn, Loc.S("Btn_Save"));
        if (Application.Current.Resources.TryGetValue("AccentButtonStyle", out object accent) && accent is Style accentStyle)
            _saveBtn.Style = accentStyle;
        _retryBtn = new Button { Content = Loc.S("Action_Retry"), HorizontalAlignment = HorizontalAlignment.Right, Visibility = Visibility.Collapsed };
        AutomationProperties.SetName(_retryBtn, Loc.S("Action_Retry"));
        var buttons = new Grid { ColumnSpacing = 8, Margin = new Thickness(0, 8, 0, 0) };
        buttons.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        buttons.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        buttons.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        Grid.SetColumn(_closeBtn, 0);
        Grid.SetColumn(_retryBtn, 1);
        Grid.SetColumn(_saveBtn, 2);
        buttons.Children.Add(_closeBtn);
        buttons.Children.Add(_retryBtn);
        buttons.Children.Add(_saveBtn);

        var card = new StackPanel { Spacing = 8 };
        card.Children.Add(_title);
        card.Children.Add(scroll);
        card.Children.Add(buttons);
        _preview = new Border
        {
            Child = card,
            Padding = new Thickness(0, 12, 0, 0),
            Margin = new Thickness(0, 8, 0, 0),
            BorderThickness = new Thickness(0, 1, 0, 0), // a line: this is inside a card
            Visibility = Visibility.Collapsed,
        };
        if (Application.Current.Resources.TryGetValue("CardStrokeColorDefaultBrush", out object stroke) && stroke is Brush strokeBrush)
            _preview.BorderBrush = strokeBrush;
        Children.Add(_preview);

        _closeBtn.Click += (_, _) => ClosePreview();
        _saveBtn.Click += (_, _) => Confirm();
        _retryBtn.Click += (_, _) => Confirm();
        Unloaded += (_, _) => OnGone();
    }

    Button AddAction(string titleKey, string descKey, RoutedEventHandler click)
    {
        string title = Loc.S(titleKey);
        var btn = new Button { Content = title, HorizontalAlignment = HorizontalAlignment.Left };
        AutomationProperties.SetName(btn, title);
        btn.Click += click;
        Children.Add(btn);
        Children.Add(new TextBlock
        {
            Text = Loc.S(descKey),
            Style = MainWindow.Themed("SecondaryText"),
            TextWrapping = TextWrapping.Wrap,
        });
        return btn;
    }

    void OnGone()
    {
        _dead = true;
        _timer?.Stop();
        if (!_busy) DropActive();
        _previewOpen = false;
    }

    void ClosePreview()
    {
        if (_busy || _dead) return;
        _previewOpen = false;
        _preview.Visibility = Visibility.Collapsed;
        DropActive();
        RefreshChrome();
    }

    void DropActive()
    {
        _timer?.Stop();
        _previewOpen = false;
        if (_activeRestore)
        {
            _restoreGen = 0;
            _restoreJson = "";
            _restoreCode = "";
        }
        else
        {
            _importGen = 0;
            _importJson = "";
            _importCode = "";
        }
    }

    static string Sentence(string code)
    {
        switch (code)
        {
            case "bad_file": return Loc.S("Impex_BadFile");
            case "bad_format": return Loc.S("Impex_BadFormat");
            case "no_match": return Loc.S("Impex_NoMatch");
            case "not_ready": return Loc.S("Impex_NotReady");
            case "profile": return Loc.S("Impex_Profile");
            case "canceled": return Loc.S("Impex_Canceled");
            default: return Loc.S("Impex_Failed");
        }
    }

    static string LineLabel(JsonObject line)
    {
        string title = Str(line, "title").Trim();
        string id = Str(line, "id").Trim();
        string artist = Str(line, "artist").Trim();
        string album = Str(line, "album").Trim();
        string name = title.Length > 0 ? title : (id.Length > 0 ? id : Loc.S("Impex_Unknown"));
        var parts = new List<string> { name };
        if (artist.Length > 0) parts.Add(artist);
        if (album.Length > 0) parts.Add(album);
        return string.Join(" · ", parts);
    }

    static string ListTitle(JsonObject pl)
    {
        string name = Str(pl, "name").Trim();
        string shown = name.Length > 0 ? name : Loc.S("Impex_Playlist");
        int n = 0;
        if (pl.TryGetPropertyValue("tracks", out JsonNode? node) && node is JsonArray tracks)
            n = tracks.Count;
        return Loc.Format("Impex_ListTitle", shown, n);
    }

    string CommitTitle()
    {
        var o = Obj(_importJson);
        string name = o == null ? "" : Str(o, "name").Trim();
        return name.Length > 0 ? name : Loc.S("Impex_Playlist");
    }

    void SetCode(bool restore, string code)
    {
        if (restore) _restoreCode = code ?? "";
        else _importCode = code ?? "";
    }

    void RefreshChrome()
    {
        bool on = !_busy && !_picking && !_dead;
        _exportBtn.IsEnabled = on;
        _backupBtn.IsEnabled = on;
        _importBtn.IsEnabled = on;
        _restoreBtn.IsEnabled = on;
        string text;
        if (_busy && _slot == Slot.Export)
            text = Loc.S("Impex_Writing");
        else if (_reading && ((_slot == Slot.Import && _importGen == 0) || (_slot == Slot.Restore && _restoreGen == 0)))
            text = Loc.S("Impex_Reading");
        else
            text = _sectionNote;
        _note.Text = text ?? "";
        _note.Visibility = string.IsNullOrEmpty(text) ? Visibility.Collapsed : Visibility.Visible;
    }

    void AddBody(string text, bool dim, bool heading)
    {
        var block = new TextBlock
        {
            Text = text ?? "",
            TextWrapping = TextWrapping.Wrap,
            IsTextSelectionEnabled = true,
            FontWeight = heading ? FontWeights.SemiBold : FontWeights.Normal,
        };
        if (dim) block.Style = MainWindow.Themed("SecondaryText");
        _body.Children.Add(block);
    }

    void AddLines(JsonArray? arr)
    {
        if (arr == null) return;
        foreach (JsonNode? node in arr)
        {
            if (node is JsonObject line)
                AddBody(LineLabel(line), true, false);
        }
    }

    void RefreshPreview()
    {
        if (_dead || !_previewOpen) return;
        bool restore = _activeRestore;
        string raw = restore ? _restoreJson : _importJson;
        string extra = restore ? _restoreCode : _importCode;
        var o = Obj(raw);
        string phase = o == null ? "" : Str(o, "phase");
        string err = o == null ? "" : Str(o, "error");
        string name = o == null ? "" : Str(o, "name").Trim();
        long matched = o == null ? 0 : Num(o, "matched");
        long doneN = o == null ? 0 : Num(o, "done");
        long total = o == null ? 0 : Num(o, "total");
        bool ready = phase == "ready";
        bool failed = phase == "error" && err == "failed";
        bool done = phase == "done";
        bool showList = phase.Length > 0 && phase != "resolve" && phase != "idle" && phase != "commit";
        string code = "";
        if (!string.IsNullOrEmpty(extra)) code = extra;
        else if (!string.IsNullOrEmpty(err)) code = err;
        else if (!restore && ready && matched == 0) code = "no_match";
        bool canWrite = !_busy && !_picking && ready && (restore || matched > 0);
        bool retry = !_busy && !_picking && failed;

        string fallback = restore ? Loc.S("Impex_Restore") : Loc.S("Impex_Import");
        string title = name.Length > 0 ? name : fallback;
        _title.Text = title;
        _closeBtn.IsEnabled = !_busy;
        _saveBtn.Content = restore ? Loc.S("Impex_RestoreAction") : Loc.S("Btn_Save");
        AutomationProperties.SetName(_saveBtn, (string)_saveBtn.Content);
        _saveBtn.Visibility = canWrite ? Visibility.Visible : Visibility.Collapsed;
        _saveBtn.IsEnabled = canWrite;
        _retryBtn.Visibility = retry && !canWrite ? Visibility.Visible : Visibility.Collapsed;
        _retryBtn.IsEnabled = retry && !canWrite;

        _body.Children.Clear();
        if (!string.IsNullOrEmpty(code) && !done)
            AddBody(Sentence(code), false, false);
        if (done)
        {
            int nrow = Count(o, "rows");
            int nlist = Count(o, "playlists");
            string fin;
            if (!restore) fin = Loc.S("Impex_Saved");
            else if (nrow == 0 && nlist == 0) fin = Loc.S("Impex_NothingToWrite");
            else fin = Loc.S("Impex_Restored");
            AddBody(fin, false, false);
        }
        else if (_reading)
            AddBody(Loc.S("Impex_Reading"), true, false);
        else if (_busy && (ready || phase == "error" || phase == "commit"))
            AddBody(Loc.S("Impex_Writing"), true, false);
        else if (ready && string.IsNullOrEmpty(code))
            AddBody(Loc.S("Impex_UntilConfirm"), true, false);
        if (retry)
            AddBody(Loc.S("Impex_RetryStays"), true, false);
        if (!showList && string.IsNullOrEmpty(code) && !_reading)
        {
            if (total > 0) AddBody(Loc.Format("Impex_Matching", doneN, total), true, false);
            else AddBody(Loc.S("Impex_Reading"), true, false);
        }
        if (showList && o != null)
        {
            if (restore)
            {
                JsonArray? rows = Arr(o, "rows");
                AddBody(Loc.Format("Impex_LikedSongs", rows?.Count ?? 0), false, true);
                AddLines(rows);
                JsonArray? lists = Arr(o, "playlists");
                AddBody(Loc.Format("Impex_Playlists", lists?.Count ?? 0), false, true);
                if (lists != null)
                {
                    foreach (JsonNode? node in lists)
                    {
                        if (node is not JsonObject pl) continue;
                        AddBody(ListTitle(pl), false, true);
                        if (pl.TryGetPropertyValue("tracks", out JsonNode? tn) && tn is JsonArray tracks)
                            AddLines(tracks);
                    }
                }
            }
            else
            {
                AddBody(Loc.Format("Impex_Matched", matched), false, true);
                AddLines(Arr(o, "rows"));
            }
            JsonArray? misses = Arr(o, "misses");
            AddBody(Loc.Format("Impex_NotMatched", misses?.Count ?? 0), false, true);
            AddLines(misses);
        }
    }

    void Present()
    {
        if (_dead) return;
        _previewOpen = true;
        _preview.Visibility = Visibility.Visible;
        RefreshPreview();
        try { _preview.StartBringIntoView(); } catch { }
    }

    void PublishCode(bool restore, bool had, string code)
    {
        string use = string.IsNullOrEmpty(code) ? "failed" : code;
        if (!had)
        {
            _sectionNote = Sentence(use);
            RefreshChrome();
            return;
        }
        SetCode(restore, use);
        _activeRestore = restore;
        Present();
    }

    void ApplyStart(bool restore, bool had, string json)
    {
        if (_dead) return;
        var o = Obj(json);
        long gen = o != null && o.ContainsKey("gen") ? Num(o, "gen") : 0;
        if (o == null || gen <= 0)
        {
            PublishCode(restore, had, o == null ? "bad_file" : CodeOf(o));
            return;
        }
        if (restore)
        {
            _restoreGen = gen;
            _restoreJson = "";
            _restoreCode = "";
        }
        else
        {
            _importGen = gen;
            _importJson = "";
            _importCode = "";
        }
        _activeRestore = restore;
        Present();
        StartPoll();
    }

    void ApplyCommit(bool restore, long gen, string json)
    {
        if ((restore ? _restoreGen : _importGen) != gen) return;
        var o = Obj(json);
        if (o == null || !o.ContainsKey("phase"))
        {
            SetCode(restore, CodeOf(o));
            return;
        }
        if (Num(o, "gen") != gen)
        {
            SetCode(restore, "not_ready");
            return;
        }
        if (restore) _restoreJson = json;
        else _importJson = json;
        SetCode(restore, Str(o, "error"));
    }

    bool PollOnce()
    {
        if (_dead || !_previewOpen) return false;
        bool restore = _activeRestore;
        long gen = restore ? _restoreGen : _importGen;
        if (gen == 0) return false;
        string json;
        try { json = restore ? DeezerCore.LibraryRestoreStatus() : DeezerCore.LibraryImportStatus(); }
        catch { json = "{\"error\":\"failed\"}"; }
        var o = Obj(json);
        bool keep = true;
        if (o == null || !o.ContainsKey("phase"))
        {
            SetCode(restore, CodeOf(o));
            keep = false;
        }
        else
        {
            long stgen = Num(o, "gen");
            string phase = Str(o, "phase");
            if (stgen != gen)
            {
                if (stgen > 0)
                {
                    SetCode(restore, "not_ready");
                    keep = false;
                }
            }
            else
            {
                if (restore) _restoreJson = json;
                else _importJson = json;
                if (phase == "ready" || phase == "error" || phase == "done")
                    keep = false;
            }
        }
        RefreshPreview();
        return keep;
    }

    void StartPoll()
    {
        _timer?.Stop();
        if (!PollOnce()) return;
        if (_timer != null) _timer.Start();
        else _ = PollLoop();
    }

    async Task PollLoop()
    {
        while (!_dead && _previewOpen)
        {
            await Task.Delay(400);
            if (_dead || !_previewOpen) return;
            if (!PollOnce()) return;
        }
    }

    async void OnExport(object sender, RoutedEventArgs e)
    {
        try { await ExportFlow(true); }
        catch { FailChrome(); }
    }

    async void OnBackup(object sender, RoutedEventArgs e)
    {
        try { await ExportFlow(false); }
        catch { FailChrome(); }
    }

    async Task ExportFlow(bool likes)
    {
        if (_busy || _picking || _dead) return;
        string listener = _listener();
        _picking = true;
        RefreshChrome();
        string? format = "";
        if (likes)
        {
            format = await AskFormat();
            if (_dead || string.IsNullOrEmpty(format))
            {
                _picking = false;
                RefreshChrome();
                return;
            }
        }
        StorageFile? file = null;
        try
        {
            if (likes)
            {
                var kind = SaveKind(format);
                file = await PickSave(kind.Name, kind.Ext, kind.Label);
            }
            else
                file = await PickSave("library", ".json", "JSON");
        }
        catch { file = null; }
        _picking = false;
        if (file == null || _dead)
        {
            if (!_dead) RefreshChrome();
            return;
        }
        await RunExport(listener, file, likes ? (format ?? "") : "");
    }

    async Task RunExport(string listener, StorageFile file, string format)
    {
        _sectionNote = "";
        _busy = true;
        _slot = Slot.Export;
        RefreshChrome();
        if (_previewOpen) RefreshPreview();
        string path = file.Path ?? "";
        var (json, cache) = await Task.Run(() => ExportRun(listener, path, format));
        if (!string.IsNullOrEmpty(cache))
        {
            if (IsOk(json))
            {
                try
                {
                    byte[] bytes = await Task.Run(() => File.ReadAllBytes(cache));
                    await FileIO.WriteBytesAsync(file, bytes);
                }
                catch { json = "{\"error\":\"bad_file\"}"; }
            }
            TryDelete(cache);
        }
        if (_dead) return;
        _busy = false;
        _slot = Slot.None;
        var o = Obj(json);
        if (IsOk(json))
        {
            _sectionNote = string.IsNullOrEmpty(format)
                ? Loc.S("Impex_BackedUp")
                : Loc.Format("Impex_Exported", o == null ? 0 : Num(o, "count"));
        }
        else
            _sectionNote = Sentence(o == null ? "failed" : CodeOf(o));
        RefreshChrome();
        if (_previewOpen) RefreshPreview();
    }

    async void OnImport(object sender, RoutedEventArgs e)
    {
        try { await OpenFlow(false); }
        catch { FailChrome(); }
    }

    async void OnRestore(object sender, RoutedEventArgs e)
    {
        try { await OpenFlow(true); }
        catch { FailChrome(); }
    }

    async Task OpenFlow(bool restore)
    {
        if (_busy || _picking || _dead) return;
        _picking = true;
        RefreshChrome();
        StorageFile? file = null;
        try { file = await PickOpen(); }
        catch { file = null; }
        _picking = false;
        if (file == null || _dead)
        {
            if (!_dead) RefreshChrome();
            return;
        }
        bool had = restore ? _restoreGen != 0 : _importGen != 0;
        string path = file.Path ?? "";
        byte[]? inline = null;
        if (string.IsNullOrEmpty(path))
        {
            try
            {
                var buf = await FileIO.ReadBufferAsync(file);
                if (buf.Length > int.MaxValue) throw new IOException();
                inline = new byte[(int)buf.Length];
                using var reader = DataReader.FromBuffer(buf);
                reader.ReadBytes(inline);
            }
            catch
            {
                PublishCode(restore, had, "bad_file");
                RefreshChrome();
                return;
            }
        }
        _sectionNote = "";
        _busy = true;
        _reading = true;
        _slot = restore ? Slot.Restore : Slot.Import;
        RefreshChrome();
        if (_previewOpen) RefreshPreview();
        string json = await Task.Run(() => OpenRun(path, inline, restore));
        if (_dead) return;
        _reading = false;
        _busy = false;
        _slot = Slot.None;
        ApplyStart(restore, had, json);
        RefreshChrome();
    }

    async void Confirm()
    {
        try
        {
            if (_dead || _busy || _picking) return;
            bool restore = _activeRestore;
            long gen = restore ? _restoreGen : _importGen;
            if (gen == 0) return;
            string title = restore ? "" : CommitTitle();
            _busy = true;
            _reading = false;
            _slot = restore ? Slot.Restore : Slot.Import;
            RefreshChrome();
            RefreshPreview();
            string json = await Task.Run(() =>
                restore ? DeezerCore.LibraryRestoreCommit(gen) : DeezerCore.LibraryImportCommit(title, gen));
            if (_dead) return;
            ApplyCommit(restore, gen, json);
            _busy = false;
            _reading = false;
            _slot = Slot.None;
            RefreshChrome();
            RefreshPreview();
        }
        catch { FailChrome(); }
    }

    void FailChrome()
    {
        if (_dead) return;
        _picking = false;
        _busy = false;
        _reading = false;
        _slot = Slot.None;
        _sectionNote = Sentence("failed");
        RefreshChrome();
        if (_previewOpen) RefreshPreview();
    }

    Task<string?> AskFormat()
    {
        var tcs = new TaskCompletionSource<string?>();
        var flyout = new Flyout();
        var box = new StackPanel { Spacing = 8, FlowDirection = Loc.FlowDirection };
        box.Children.Add(new TextBlock
        {
            Text = Loc.S("Impex_Format"),
            FontWeight = FontWeights.SemiBold,
            TextWrapping = TextWrapping.Wrap,
        });
        box.Children.Add(new TextBlock
        {
            Text = Loc.S("Impex_ExportLikesDesc"),
            Style = MainWindow.Themed("SecondaryText"),
            TextWrapping = TextWrapping.Wrap,
        });
        void Choose(string? value)
        {
            tcs.TrySetResult(value);
            flyout.Hide();
        }
        foreach (string label in new[] { "CSV", "M3U", "JSON" })
        {
            var b = new Button { Content = label, HorizontalAlignment = HorizontalAlignment.Stretch };
            string value = label.ToLowerInvariant();
            b.Click += (_, _) => Choose(value);
            box.Children.Add(b);
        }
        var cancel = new Button { Content = Loc.S("Btn_Cancel"), HorizontalAlignment = HorizontalAlignment.Stretch };
        cancel.Click += (_, _) => Choose(null);
        box.Children.Add(cancel);
        flyout.Content = box;
        flyout.Closed += (_, _) => tcs.TrySetResult(null);
        flyout.ShowAt(_exportBtn);
        return tcs.Task;
    }

    async Task<StorageFile?> PickSave(string suggested, string ext, string label)
    {
        var picker = new FileSavePicker();
        picker.SuggestedStartLocation = PickerLocationId.Downloads;
        picker.SuggestedFileName = suggested;
        picker.DefaultFileExtension = ext;
        picker.FileTypeChoices.Add(label, new List<string> { ext });
        WinRT.Interop.InitializeWithWindow.Initialize(picker, _hwnd);
        return await picker.PickSaveFileAsync();
    }

    async Task<StorageFile?> PickOpen()
    {
        var picker = new FileOpenPicker();
        picker.SuggestedStartLocation = PickerLocationId.Downloads;
        // Any file. The folder picker in Settings uses the same filter.
        picker.FileTypeFilter.Add("*");
        WinRT.Interop.InitializeWithWindow.Initialize(picker, _hwnd);
        return await picker.PickSingleFileAsync();
    }

    static (string Name, string Ext, string Label) SaveKind(string format)
    {
        if (format == "m3u") return ("liked-songs", ".m3u", "M3U");
        if (format == "json") return ("liked-songs", ".json", "JSON");
        return ("liked-songs", ".csv", "CSV");
    }

    static (string Json, string? Cache) ExportRun(string listener, string path, string format)
    {
        string? cache = null;
        try
        {
            if (!string.IsNullOrEmpty(path))
            {
                string json = string.IsNullOrEmpty(format)
                    ? DeezerCore.LibraryBackup(listener, path)
                    : DeezerCore.LibraryExport(listener, path, format);
                return (json, null);
            }
            cache = CacheFile();
            if (cache == null) return ("{\"error\":\"bad_file\"}", null);
            string written = string.IsNullOrEmpty(format)
                ? DeezerCore.LibraryBackup(listener, cache)
                : DeezerCore.LibraryExport(listener, cache, format);
            return (written, cache);
        }
        catch
        {
            TryDelete(cache);
            return ("{\"error\":\"failed\"}", null);
        }
    }

    static string OpenRun(string path, byte[]? inline, bool restore)
    {
        string? cache = null;
        try
        {
            cache = CacheFile();
            if (cache == null) return "{\"error\":\"bad_file\"}";
            if (!string.IsNullOrEmpty(path))
                File.Copy(path, cache, true);
            else
                File.WriteAllBytes(cache, inline ?? Array.Empty<byte>());
            return restore ? DeezerCore.LibraryRestorePreview(cache) : DeezerCore.LibraryImportPreview(cache);
        }
        catch { return "{\"error\":\"bad_file\"}"; }
        finally { TryDelete(cache); }
    }

    static string? CacheFile()
    {
        try
        {
            string root = Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData);
            if (string.IsNullOrEmpty(root)) return null;
            string dir = Path.Combine(root, "opendeezer", "impex");
            Directory.CreateDirectory(dir);
            return Path.Combine(dir, Guid.NewGuid().ToString("N"));
        }
        catch { return null; }
    }

    static void TryDelete(string? path)
    {
        if (string.IsNullOrEmpty(path)) return;
        try { File.Delete(path); } catch { }
    }

    static bool IsOk(string json)
    {
        var o = Obj(json);
        if (o == null || !o.TryGetPropertyValue("ok", out JsonNode? node) || node == null) return false;
        try { return node.GetValue<bool>(); }
        catch { return false; }
    }

    static JsonObject? Obj(string? json)
    {
        if (string.IsNullOrEmpty(json)) return null;
        try { return JsonNode.Parse(json) as JsonObject; }
        catch { return null; }
    }

    static string CodeOf(JsonObject? o)
    {
        if (o == null) return "failed";
        string code = Str(o, "error");
        return string.IsNullOrEmpty(code) ? "failed" : code;
    }

    static string Str(JsonObject? o, string key)
    {
        if (o == null || !o.TryGetPropertyValue(key, out JsonNode? node) || node == null) return "";
        try { return node.GetValue<string>() ?? ""; }
        catch { return ""; }
    }

    static long Num(JsonObject? o, string key)
    {
        if (o == null || !o.TryGetPropertyValue(key, out JsonNode? node) || node == null) return 0;
        try { return node.GetValue<long>(); }
        catch
        {
            try { return (long)node.GetValue<double>(); }
            catch { return 0; }
        }
    }

    static int Count(JsonObject? o, string key)
    {
        var arr = Arr(o, key);
        return arr?.Count ?? 0;
    }

    static JsonArray? Arr(JsonObject? o, string key)
    {
        if (o == null || !o.TryGetPropertyValue(key, out JsonNode? node)) return null;
        return node as JsonArray;
    }
}
