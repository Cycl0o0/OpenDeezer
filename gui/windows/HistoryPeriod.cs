// The period of the listening stats, and a file with the history of it.

using System;
using System.Threading.Tasks;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Windows.Storage.Pickers;

namespace OpenDeezer;

public sealed partial class MainWindow
{
    private int _historyDays = 30; // 0: all time

    private WrapRow HistoryPeriodRow()
    {
        int[] days = { 7, 30, 0 };
        var period = Choice(new[] { Loc.S("Period_7Days"), Loc.S("Period_30Days"), Loc.S("Period_All") }, 1, i =>
        {
            _historyDays = days[i];
            LoadRecent();
        });
        AutomationProperties.SetName(period, Loc.S("Period_Name"));
        var export = new Button { Content = Loc.S("Btn_Export") };
        export.Click += (_, _) => ExportHistory();
        var row = new WrapRow();
        row.Children.Add(period);
        row.Children.Add(export);
        return row;
    }

    private async void ExportHistory()
    {
        int profile = _profileVersion;
        string listener = _listener;
        try
        {
            var picker = new FileSavePicker
            {
                SuggestedStartLocation = PickerLocationId.DocumentsLibrary,
                SuggestedFileName = "opendeezer-history",
            };
            picker.FileTypeChoices.Add("CSV", new[] { ".csv" });
            picker.FileTypeChoices.Add("JSON", new[] { ".json" });
            WinRT.Interop.InitializeWithWindow.Initialize(picker, _appHwnd);
            var file = await picker.PickSaveFileAsync();
            if (file == null) return;
            int days = _historyDays;
            bool ok = await Task.Run(() => !StillAsked(profile) || DeezerCore.DZHistoryExportFor(listener, file.Path, days) == 1);
            if (!ok && profile == _profileVersion)
                await ShowMessage(Loc.S("Dialog_ExportFailTitle"), Loc.Format("Dialog_ExportFailBody", file.Path));
        }
        catch { }
    }
}
