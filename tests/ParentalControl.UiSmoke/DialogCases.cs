using System.Windows;
using ParentalControl.Agent;

namespace ParentalControl.UiSmoke;

internal static class DialogCases
{
    public static IEnumerable<(string Name, Func<FrameworkElement> Build)> All()
    {
        yield return ("prompt", () => new PromptDialogWindow(1, "Apakah sudah selesai belajarnya?", "NORMAL", -1, 120,
            ["Belum selesai", "Sebentar lagi"], (_, _, _) => { }));
        yield return ("widget-settings", () => new FullscreenSettingsWindow(new WidgetSettings()));
    }
}
