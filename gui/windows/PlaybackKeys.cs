// Playback keys, the same as on the other desktops, and Up Next from the keyboard.
// They are read before the focused control sees them (PreviewKeyDown): a list uses
// Ctrl with an arrow to move without choosing, and a slider takes every arrow. A text
// field keeps the keys that write and move its cursor, and everything that Space
// presses or switches keeps Space.

using System;
using Microsoft.UI.Input;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using Windows.System;
using Windows.UI.Core;

namespace OpenDeezer;

public sealed partial class MainWindow
{
    private const VirtualKeyModifiers NoKey = VirtualKeyModifiers.None,
        Ctrl = VirtualKeyModifiers.Control, Shift = VirtualKeyModifiers.Shift, Alt = VirtualKeyModifiers.Menu;

    private double _volumeBeforeMute;
    private int _queueFocus = -1; // the Up Next row that takes the focus next, -1: the same

    private static VirtualKeyModifiers HeldModifiers()
    {
        static VirtualKeyModifiers Held(VirtualKey key, VirtualKeyModifiers m) =>
            InputKeyboardSource.GetKeyStateForCurrentThread(key).HasFlag(CoreVirtualKeyStates.Down) ? m : NoKey;
        return Held(VirtualKey.Control, Ctrl) | Held(VirtualKey.Shift, Shift) | Held(VirtualKey.Menu, Alt)
            | Held(VirtualKey.LeftWindows, VirtualKeyModifiers.Windows)
            | Held(VirtualKey.RightWindows, VirtualKeyModifiers.Windows);
    }

    private void OnPlaybackKey(object sender, KeyRoutedEventArgs e)
    {
        if (e.Handled || !_loggedIn) return;
        object focus = e.OriginalSource;
        if (focus is TextBox or PasswordBox or RichEditBox &&
            e.Key is VirtualKey.Space or VirtualKey.Left or VirtualKey.Right) return;
        if (e.Key == VirtualKey.Space && (DeezerCore.DZState() == 0 || // no song to pause
            focus is Control and not (ListViewItem or Slider or ScrollViewer))) return;

        bool repeats = false; // while the key is held
        Action? run = null;
        switch (HeldModifiers(), e.Key)
        {
            // Off-thread, as with the button: casting forwards it over HTTP.
            case (NoKey, VirtualKey.Space): run = OnPlayPause; break;
            case (Ctrl, VirtualKey.Right): run = GoNext; break;
            case (Ctrl, VirtualKey.Left): run = GoPrevious; break;
            case (Shift, VirtualKey.Right): run = () => SeekBy(10000); repeats = true; break;
            case (Shift, VirtualKey.Left): run = () => SeekBy(-10000); repeats = true; break;
            case (Ctrl, VirtualKey.Up): run = () => SetVolume(_volume.Value + 5); repeats = true; break;
            case (Ctrl, VirtualKey.Down): run = () => SetVolume(_volume.Value - 5); repeats = true; break;
            case (Ctrl, VirtualKey.M): run = ToggleMute; break;
            case (Ctrl | Shift, VirtualKey.L): run = ToggleLike; break;
            case (Ctrl, VirtualKey.L): run = ShowLyrics; break;
        }
        if (run == null) return;
        e.Handled = true;
        if (repeats || !e.KeyStatus.WasKeyDown) run();
    }

    // The sliders send the new value, one request at a time (PumpSeek, PumpVolume).
    private void SeekBy(double ms)
    {
        if (DeezerCore.DZState() is 2 or 3) _seek.Value = Math.Clamp(_seek.Value + ms, 0, _seek.Maximum);
    }
    private void SetVolume(double v) => _volume.Value = Math.Clamp(v, 0, 100);
    // Muting is a volume of zero that remembers where it came from.
    private void ToggleMute()
    {
        double v = _volume.Value;
        if (v > 0) _volumeBeforeMute = v;
        SetVolume(v > 0 ? 0 : _volumeBeforeMute > 0 ? _volumeBeforeMute : 50);
    }
    private void ToggleLike()
    {
        _likeBtn.IsChecked = _likeBtn.IsChecked != true;
        OnLike(_likeBtn, new RoutedEventArgs());
    }

    /// Name an icon button, and show its key in the tooltip.
    private static void SetHint(FrameworkElement control, string name, string keys)
    {
        // kept left to right between Arabic words
        ToolTipService.SetToolTip(control, $"{name} (\u2066{keys}\u2069)");
        AutomationProperties.SetName(control, name);
        AutomationProperties.SetAcceleratorKey(control, keys);
    }

    // ---- Up Next: Alt+Up and Alt+Down move a song, Delete removes it, Enter plays it.

    private void OnQueueKey(object sender, KeyRoutedEventArgs e)
    {
        int i = QueueRowOf(e.OriginalSource);
        if (i < 0) return;
        switch (HeldModifiers(), e.Key)
        {
            case (Alt, VirtualKey.Up): MoveQueueItem(i, i - 1); break; // both check the range
            case (Alt, VirtualKey.Down): MoveQueueItem(i, i + 1); break;
            case (NoKey, VirtualKey.Delete): RemoveQueueItem(i); break; // never the song that is playing
            default: return;
        }
        e.Handled = true;
    }

    /// The row that is, or contains, the focused control; -1 outside the list.
    private int QueueRowOf(object? focus)
    {
        for (var d = focus as DependencyObject; d != null; d = VisualTreeHelper.GetParent(d))
            if (d is ListViewItem row) return _queueList.IndexFromContainer(row);
        return -1;
    }

    // The rows are made again after each edit, so the focus is handed over: to the song
    // that moved, to the one after a song that was removed, or to the same row.
    private int TakeQueueFocus()
    {
        int next = _queueFocus;
        _queueFocus = -1;
        if (_queueList.XamlRoot == null) return -1;
        int now = QueueRowOf(FocusManager.GetFocusedElement(_queueList.XamlRoot));
        return now < 0 || next < 0 ? now : next;
    }
    private void GiveQueueFocus(int i)
    {
        if (i < 0 || _queueList.Items.Count == 0) return;
        i = Math.Min(i, _queueList.Items.Count - 1);
        _queueList.ScrollIntoView(_queueList.Items[i]);
        _queueList.UpdateLayout(); // the row does not exist before this
        (_queueList.ContainerFromIndex(i) as ListViewItem)?.Focus(FocusState.Programmatic);
    }
}
