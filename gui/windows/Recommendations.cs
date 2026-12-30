using System;
using System.Threading.Tasks;
using Microsoft.UI.Text;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Automation.Peers;
using Microsoft.UI.Xaml.Controls;
using PageSnapshot = OpenDeezer.RecommendationReview.Page;
using ReviewRow = OpenDeezer.RecommendationReview.Row;

namespace OpenDeezer;

public sealed partial class MainWindow
{
    private Action? _dismissRecommendations;

    private static Button RecommendationButton(string key)
    {
        var button = new Button
        {
            Content = new TextBlock { Text = Loc.S(key), TextWrapping = TextWrapping.Wrap },
            HorizontalAlignment = HorizontalAlignment.Stretch
        };
        AutomationProperties.SetName(button, Loc.S(key));
        return button;
    }

    private async Task ShowRecommendationsAsync()
    {
        if (_dismissRecommendations != null || !_loggedIn || _listener == "" || Content?.XamlRoot == null) return;
        int profile = _profileVersion;
        string owner = _listener;
        var root = Content;
        var review = new RecommendationReview(owner, (key, body) =>
            DeezerCore.TakeJson(DeezerCore.DZRecommendationsJSON(key, body)));

        var panel = new StackPanel { Spacing = 12, MinWidth = 240, MaxWidth = 460 };
        var tabs = new ComboBox { HorizontalAlignment = HorizontalAlignment.Stretch };
        AutomationProperties.SetName(tabs, Loc.S("Tune_Title"));
        string[] names = { "includedArtists", "excludedArtists", "excludedTracks" };
        tabs.Items.Add(Loc.S("Tune_Included"));
        tabs.Items.Add(Loc.S("Tune_Artists"));
        tabs.Items.Add(Loc.S("Tune_Tracks"));
        tabs.SelectedIndex = 0;
        var notice = new TextBlock { TextWrapping = TextWrapping.Wrap };
        AutomationProperties.SetLiveSetting(notice, AutomationLiveSetting.Polite);
        var reload = RecommendationButton("Tune_Refresh");
        var rows = new StackPanel { Spacing = 10 };
        var browse = new StackPanel { Spacing = 8 };
        browse.Children.Add(tabs);
        browse.Children.Add(reload);
        panel.Children.Add(browse);
        panel.Children.Add(notice);
        panel.Children.Add(rows);
        var scroll = new ScrollViewer
        {
            Content = panel, MaxHeight = 510,
            HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled,
            VerticalScrollBarVisibility = ScrollBarVisibility.Auto
        };
        var dialog = new ContentDialog
        {
            Title = Loc.S("Tune_Title"), XamlRoot = root.XamlRoot, Content = scroll,
            CloseButtonText = Loc.S("Btn_Close"), DefaultButton = ContentDialogButton.Close
        };
        bool active = true;
        bool Current() => active && profile == _profileVersion && _listener == owner &&
            _loggedIn && ReferenceEquals(root, Content);
        void Retire()
        {
            if (!active) return;
            active = false;
            _dismissRecommendations = null;
            review.Close();
            rows.Children.Clear();
        }
        void Dismiss()
        {
            Retire();
            dialog.Hide();
        }

        TextBlock Plain(string value) => new() { Text = value, TextWrapping = TextWrapping.Wrap };
        StackPanel Describe(ReviewRow row)
        {
            var info = new StackPanel { Spacing = 4 };
            var title = Plain(row.Name);
            title.FontWeight = FontWeights.SemiBold;
            info.Children.Add(title);
            if (row.Detail != "") info.Children.Add(Plain(row.Detail));
            return info;
        }

        void Confirm(PageSnapshot page, ReviewRow row)
        {
            if (!Current() || !review.Select(page, row)) return;
            browse.Visibility = Visibility.Collapsed;
            rows.Children.Clear();
            bool track = page.Tab == "excludedTracks";
            bool block = row.Action == "ban";
            notice.Text = Loc.S(block ? "Tune_BlockQuestion" : track ? "Tune_TrackQuestion" : "Tune_ArtistQuestion");
            rows.Children.Add(Plain(tabs.SelectedItem as string ?? ""));
            rows.Children.Add(Plain(Loc.Format("Tune_Row", row.Number)));
            rows.Children.Add(Describe(row));
            rows.Children.Add(Plain(Loc.Format("Tune_Id", row.Id)));
            var cancel = RecommendationButton("Btn_Cancel");
            var approve = RecommendationButton(block ? "Tune_Block" : track ? "Tune_AllowTrack" : "Tune_AllowArtist");
            cancel.Click += (_, _) =>
            {
                if (!Current() || !ReferenceEquals(review.Selection, row) || cancel.Parent != rows) return;
                review.Cancel();
                Render();
            };
            approve.Click += async (_, _) =>
            {
                if (!Current() || approve.Parent != rows || !ReferenceEquals(review.Selection, row)) return;
                await Run(review.Approve(page, row));
            };
            rows.Children.Add(cancel);
            rows.Children.Add(approve);
            scroll.ChangeView(null, 0, null, true);
            cancel.Focus(FocusState.Programmatic);
        }

        void Render()
        {
            rows.Children.Clear();
            scroll.ChangeView(null, 0, null, true);
            browse.Visibility = Visibility.Visible;
            tabs.IsEnabled = reload.IsEnabled = !review.Working;
            if (review.Working)
            {
                notice.Text = Loc.S(review.Writing ? "Playlist_Saving" : "Status_Loading");
                return;
            }
            if (review.Status == "listener") { Dismiss(); return; }
            notice.Text = review.Status switch
            {
                "saved" => Loc.S("Tune_Saved"),
                "unconfirmed" => Loc.S("Tune_Uncertain"),
                "savedFailed" => Loc.S("Tune_Saved") + " " + Loc.S("Tune_Failed"),
                "failed" => Loc.S("Tune_Failed"),
                _ => ""
            };
            if (review.Displayed is not PageSnapshot page) return;
            if (page.Rows.Count == 0) rows.Children.Add(Plain(Loc.S("Tune_Empty")));
            else if (page.Estimate >= 0) rows.Children.Add(Plain("≈" + page.Estimate.ToString("N0")));
            foreach (var row in page.Rows)
            {
                var info = Describe(row);
                if (row.Action != "")
                {
                    var button = RecommendationButton(row.Action == "ban" ? "Tune_Ban" : "Tune_Allow");
                    AutomationProperties.SetName(button, Loc.Format("Tune_Row", row.Number) + " · " +
                        row.Name + " · " + row.Detail + " · " + AutomationProperties.GetName(button));
                    button.Click += (_, _) =>
                    {
                        if (ReferenceEquals(info.Parent, rows)) Confirm(page, row);
                    };
                    info.Children.Add(button);
                }
                rows.Children.Add(info);
            }
            if (page.More)
            {
                var next = RecommendationButton("Tune_Next");
                next.Click += async (_, _) =>
                {
                    if (Current() && review.Displayed == page && review.Selection == null)
                        await Run(review.Load(page.Tab, page));
                };
                rows.Children.Add(next);
            }
        }

        async Task Run(Task command)
        {
            Render();
            await command;
            if (Current()) Render();
            else if (active) Dismiss();
        }

        void Refresh()
        {
            if (!Current() || review.Working || review.Selection != null ||
                tabs.SelectedIndex < 0 || tabs.SelectedIndex >= names.Length) return;
            _ = Run(review.Load(names[tabs.SelectedIndex]));
        }
        _dismissRecommendations = Dismiss;
        tabs.SelectionChanged += (_, _) => Refresh();
        reload.Click += (_, _) => Refresh();
        dialog.Opened += (_, _) => Refresh();
        dialog.Closing += (_, e) =>
        {
            if (Current() && review.Writing) { e.Cancel = true; return; }
            Retire();
        };
        try { await ShowDialog(dialog); }
        finally { Retire(); }
    }
}
