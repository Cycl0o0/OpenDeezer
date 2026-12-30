// What a song's row says about it, in every list: a play glyph and an accent title for
// the one in the player bar, a heart for the ones in Liked Songs, an arrow for the ones
// kept on this device. They change in the rows that are there. Also Like and Unlike,
// the lines of the lyrics, and Dismiss next to Resume.

using System;
using System.Collections.Generic;
using System.Threading.Tasks;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;

namespace OpenDeezer;

public sealed partial class MainWindow
{
    private sealed record RowMark(string Id, Grid Row, string Spoken, TextBlock Title,
        FontIcon Downloaded, FontIcon Playing, FontIcon Heart);

    private readonly Dictionary<ListView, List<RowMark>> _rowMarks = new(); // the rows in each list

    private List<RowMark> MarksOf(ListView list)
    {
        if (!_rowMarks.TryGetValue(list, out var marks)) _rowMarks[list] = marks = new();
        return marks;
    }

    /// Adds the marks of a song to its row; spoken is the rest of the row's name.
    private void AddRowMarks(ListView list, Track t, Grid row, string spoken, TextBlock title, StackPanel glyphs)
    {
        FontIcon Glyph(string glyph, string style, string hint)
        {
            var icon = new FontIcon { Glyph = glyph, FontSize = 12, Style = Themed(style), VerticalAlignment = VerticalAlignment.Center };
            ToolTipService.SetToolTip(icon, hint);
            glyphs.Children.Add(icon);
            return icon;
        }
        var mark = new RowMark(t.Id, row, spoken, title,
            Glyph("\uE896", "AccentIcon", Loc.S("Tooltip_Downloaded")),
            Glyph("\uE768", "AccentIcon", Loc.S("Row_NowPlaying")), Glyph("\uEB52", "SecondaryIcon", Loc.S("Nav_LikedSongs")));
        MarksOf(list).Add(mark);
        ShowMark(mark);
    }

    private void ShowMark(RowMark m)
    {
        bool playing = m.Id != "" && m.Id == _nowId, liked = _likedIds.Contains(m.Id), kept = _offlineIds.Contains(m.Id);
        m.Downloaded.Visibility = Shown(kept);
        m.Playing.Visibility = playing ? Visibility.Visible : Visibility.Collapsed;
        m.Heart.Visibility = liked ? Visibility.Visible : Visibility.Collapsed;
        if (playing) m.Title.Style = Themed("AccentText");
        else m.Title.ClearValue(FrameworkElement.StyleProperty);
        AutomationProperties.SetName(m.Row, SpokenName(playing ? Loc.S("Row_NowPlaying") : "", m.Spoken,
            kept ? Loc.S("Tooltip_Downloaded") : "", liked ? Loc.S("Nav_LikedSongs") : ""));
    }

    private void ShowRowMarks()
    {
        foreach (var marks in _rowMarks.Values)
            foreach (var m in marks) ShowMark(m);
    }

    // The hearts change at once. What Deezer refuses is taken back, and the likes are read
    // again.
    private async void DispatchLike(string id, bool like)
    {
        string listener = _listener;
        int version = _profileVersion;
        if (listener == "" || !_pendingLikes.Add(id)) { RefreshLikeForCurrent(); return; } // the first one is still on its way
        void Show(bool on)
        {
            if (on) _likedIds.Add(id); else _likedIds.Remove(id);
            RefreshLikeForCurrent();
        }
        ++_likesRequest; // the likes being read may not have this one
        Show(like);
        bool ok = await Task.Run(() => DeezerCore.DZSetLibraryFavorite(listener, "track", id, like ? 1 : 0) != 0);
        if (version != _profileVersion) return;
        _pendingLikes.Remove(id);
        Show(ok ? like : !like); // the likes may have been read meanwhile
        if (!ok) ShowOfflineInfo(false, Loc.S("Like_Fail"), "");
        if (!ok || _likesLoading) SeedLikedIds();
    }

    // A line of synced lyrics: a button that plays the song from there. The lines are one
    // stop for Tab, and the arrow keys move between them.
    private Button LyricLine(TextBlock text, long ms)
    {
        AutomationProperties.SetName(text, text.Text);
        var line = TileButton(text, () =>
        {
            if (_lyricsTrackId != CurrentTrackId()) return; // the next song's lyrics are on their way
            _lastSeekTick = Environment.TickCount64;
            _pendingSeekMs = ms;
            PumpSeek();
        });
        line.Padding = new Thickness(8, 4, 8, 4);
        line.HorizontalAlignment = HorizontalAlignment.Stretch;
        line.HorizontalContentAlignment = HorizontalAlignment.Left;
        return line;
    }

    private void DismissResume()
    {
        if (_authInFlight > 0) return; // the engine may have the next listener
        if (DeezerCore.DZSessionClearFor(_listener) != 0) _homeResume.Visibility = Visibility.Collapsed;
        else ShowOfflineInfo(false, Loc.S("Home_DismissFail"), "");
    }
}
