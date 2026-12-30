// What the player bar and Home do in a narrow window. The timeline and the title give
// way first; then the buttons that are used least move to a "More" menu, and the volume
// behind a button.

using System;
using Microsoft.UI.Windowing;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Windows.Foundation;
using Windows.Graphics;

namespace OpenDeezer;

public sealed partial class MainWindow
{
    private Button _moreBtn = null!, _volumeBtn = null!;
    private StackPanel _volumeRow = null!, _volumePanel = null!; // the slider is in one or the other
    private Flyout _volumeFlyout = null!;

    // AppWindow counts in physical pixels: without the scale, the window would open at
    // two thirds of its size on a display set to 150%.
    private void SizeWindow()
    {
        double scale = NativeMethods.GetDpiForWindow(WinRT.Interop.WindowNative.GetWindowHandle(this)) / 96.0;
        var screen = DisplayArea.GetFromWindowId(AppWindow.Id, DisplayAreaFallback.Nearest).WorkArea;
        int w = Math.Min((int)(1180 * scale), screen.Width), h = Math.Min((int)(760 * scale), screen.Height);
        AppWindow.MoveAndResize(new RectInt32(
            screen.X + (screen.Width - w) / 2, screen.Y + (screen.Height - h) / 2, w, h));
    }

    /// The volume, as a slider in the bar or as a button that opens it, and "More".
    private void AddVolumeAndMore(StackPanel right)
    {
        _volumeRow = new StackPanel { Orientation = Orientation.Horizontal, Spacing = 6 };
        _volumeRow.Children.Add(new FontIcon { Glyph = "\uE767", FontSize = 14, VerticalAlignment = VerticalAlignment.Center });
        _volumeRow.Children.Add(_volume);

        _volumePanel = new StackPanel { FlowDirection = Loc.FlowDirection };
        _volumePanel.PreviewKeyDown += OnPlaybackKey; // a flyout is not inside RootGrid
        _volumeFlyout = new Flyout { Content = _volumePanel };
        _volumeBtn = BarButton("\uE767", Loc.S("Tooltip_Volume"));
        SetHint(_volumeBtn, Loc.S("Tooltip_Volume"), AutomationProperties.GetAcceleratorKey(_volume));
        _volumeBtn.Flyout = _volumeFlyout;

        var menu = new MenuFlyout();
        void Add(Button button, RoutedEventHandler run)
        {
            var item = new MenuFlyoutItem
            {
                Icon = new FontIcon { Glyph = ((FontIcon)button.Content).Glyph },
                KeyboardAcceleratorTextOverride = AutomationProperties.GetAcceleratorKey(button),
            };
            item.Click += run;
            menu.Items.Add(item);
            menu.Opening += (_, _) =>
            {
                item.Visibility = Shown(button.Visibility == Visibility.Collapsed);
                item.IsEnabled = button.IsEnabled;
                // An unavailable button says why in its tooltip.
                item.Text = button.IsEnabled ? AutomationProperties.GetName(button) : ToolTipService.GetToolTip(button) as string ?? "";
            };
        }
        Add(_addBtn, OnAddCurrentToPlaylist);
        Add(_downloadBtn, OnDownloadCurrentOffline);
        Add(_lyricsBtn, (_, _) => ShowLyrics());
        Add(_artistBtn, OnArtist);
        AddNowPlayingItems(menu, toArtist: false);
        _moreBtn = BarButton("\uE712", Loc.S("Tooltip_More"));
        _moreBtn.Flyout = menu;

        right.Children.Add(_volumeRow);
        right.Children.Add(_volumeBtn);
        right.Children.Add(_moreBtn);
    }

    private static Button BarButton(string glyph, string name)
    {
        var b = new Button { Content = new FontIcon { Glyph = glyph, FontSize = 14 }, Padding = new Thickness(6, 2, 6, 2) };
        ToolTipService.SetToolTip(b, name);
        AutomationProperties.SetName(b, name);
        return b;
    }

    private static Visibility Shown(bool on) => on ? Visibility.Visible : Visibility.Collapsed;

    private void FitBar(double width)
    {
        // Each side of the bar gets 1/3.2 of it: these are the widths where its buttons fit.
        bool medium = width < 1100, narrow = width < 980;
        _addBtn.Visibility = _downloadBtn.Visibility = Shown(!medium);
        _moreBtn.Visibility = Shown(medium);
        _lyricsBtn.Visibility = _artistBtn.Visibility = Shown(!narrow);
        _cover.Visibility = Shown(width >= 640);

        _volumeRow.Visibility = Shown(!narrow);
        _volumeBtn.Visibility = Shown(narrow);
        var (from, to) = narrow ? (_volumeRow, _volumePanel) : (_volumePanel, _volumeRow);
        if (!from.Children.Contains(_volume)) return;
        _volumeFlyout.Hide();
        from.Children.Remove(_volume); // a control has one parent
        _volume.Width = narrow ? 200 : 100;
        to.Children.Add(_volume);
    }
}

/// A row that continues on the next line when the window is too narrow for it.
public sealed partial class WrapRow : Panel
{
    private const double Gap = 12;

    protected override Size MeasureOverride(Size room)
    {
        foreach (var child in Children) child.Measure(room);
        return Walk(room.Width, false);
    }

    protected override Size ArrangeOverride(Size room)
    {
        Walk(room.Width, true);
        return room;
    }

    private Size Walk(double width, bool arrange)
    {
        double x = 0, y = 0, line = 0, widest = 0;
        foreach (var child in Children)
        {
            if (child.Visibility == Visibility.Collapsed) continue;
            var size = child.DesiredSize;
            if (x > 0 && x + size.Width > width + 0.5) // sizes are rounded to pixels
            {
                x = 0;
                y += line + Gap;
                line = 0;
            }
            if (arrange) child.Arrange(new Rect(x, y, size.Width, size.Height));
            widest = Math.Max(widest, x + size.Width);
            line = Math.Max(line, size.Height);
            x += size.Width + Gap;
        }
        return new Size(widest, y + line);
    }
}
