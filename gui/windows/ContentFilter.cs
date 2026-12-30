using System;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Automation.Peers;
using Microsoft.UI.Xaml.Controls;

namespace OpenDeezer;

public sealed partial class MainWindow
{
    // A page that was left may already have sent its change. Order the next
    // page's read behind it.
    private readonly SemaphoreSlim _filterRequests = new(1, 1);
    private Action? _dismissFilter;

    /// The setting is kept in the Deezer account. It is read each time the page comes to
    /// the window (Back can bring it back), and ends when the page or the listener leaves.
    private StackPanel ContentFilterSection()
    {
        var section = new StackPanel();
        Action dismiss = () => { };
        section.Loaded += (_, _) => dismiss = AttachContentFilter(section);
        section.Unloaded += (_, _) => { if (!section.IsLoaded) dismiss(); };
        return section;
    }

    private Action AttachContentFilter(StackPanel section)
    {
        _dismissFilter?.Invoke();
        if (!_loggedIn || _listener == "") return () => { };
        string listener = _listener;
        var toggle = new ToggleSwitch { OnContent = "", OffContent = "", MinWidth = 0, Visibility = Visibility.Collapsed };
        AutomationProperties.SetName(toggle, Loc.S("Filter_Title"));
        AutomationProperties.SetHelpText(toggle, Loc.S("Filter_Account"));
        var status = SettingsNote("");
        AutomationProperties.SetLiveSetting(status, AutomationLiveSetting.Polite);
        var refresh = new Button { Content = Loc.S("Tune_Refresh"), Visibility = Visibility.Collapsed };
        section.Children.Clear();
        section.Children.Add(SettingsCard(Loc.S("Filter_Title"),
            new StackPanel { Children = { SettingsNote(Loc.S("Filter_Account")), status } },
            new StackPanel { Children = { toggle, refresh } }));

        void Say(string text)
        {
            status.Text = text;
            status.Visibility = Shown(text != "");
        }

        bool busy = false;
        bool? confirmed = null;
        int closed = 0;
        void Dismiss()
        {
            if (Interlocked.Exchange(ref closed, 1) != 0) return;
            _dismissFilter = null;
            section.Children.Clear();
        }

        async Task Request(string action)
        {
            if (busy || closed != 0) return;
            busy = true;
            toggle.IsEnabled = false;
            refresh.Visibility = Visibility.Collapsed;
            Say(Loc.S(action == "read" ? "Status_Loading" : "Filter_Saving"));
            bool? value = null;
            string message = action == "read" ? "Filter_Unavailable" : "Filter_Unconfirmed";
            await _filterRequests.WaitAsync();
            try
            {
                if (closed != 0) return;
                string json = await Task.Run(() => Volatile.Read(ref closed) != 0 ? "" :
                    DeezerCore.TakeJson(DeezerCore.DZAIContentFilterJSON(listener, action)));
                if (closed != 0) return;
                using var doc = JsonDocument.Parse(json);
                var result = doc.RootElement;
                string? outcome = result.GetProperty("status").GetString();
                if (outcome == "listener") { Dismiss(); return; }
                if (outcome == "rejected") message = "Filter_Rejected";
                if (outcome is "ok" or "different")
                {
                    value = result.GetProperty("enabled").GetBoolean();
                    message = outcome == "different" || (action != "read" && value != (action == "enable"))
                        ? "Filter_Different" : "";
                }
            }
            catch (Exception)
            {
                // A missing acknowledgement can only be resolved by a read.
            }
            finally { _filterRequests.Release(); }
            if (closed != 0) return;
            confirmed = value;
            if (value.HasValue) toggle.IsOn = value.Value;
            toggle.Visibility = value.HasValue ? Visibility.Visible : Visibility.Collapsed;
            toggle.IsEnabled = value.HasValue;
            refresh.Visibility = value.HasValue ? Visibility.Collapsed : Visibility.Visible;
            Say(message == "" ? "" : Loc.S(message));
            busy = false;
        }

        toggle.Toggled += async (_, _) =>
        {
            if (busy || closed != 0 || !confirmed.HasValue || toggle.IsOn == confirmed.Value) return;
            bool requested = toggle.IsOn;
            toggle.IsOn = confirmed.Value;
            await Request(requested ? "enable" : "disable");
        };
        refresh.Click += async (_, _) => await Request("read");
        _dismissFilter = Dismiss;
        _ = Request("read");
        return Dismiss;
    }
}
