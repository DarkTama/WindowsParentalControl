using System.Windows;
using ParentalControl.Agent;

namespace ParentalControl.UiSmoke;

internal static class WidgetCases
{
    private const string Hours = "08:00 – 22:00";

    public static IEnumerable<(string Name, Func<FrameworkElement> Build)> All()
    {
        yield return ("widget-normal", () => Widget(3600));
        // Also the worst header: a long account name, plus the allowed-hours icon.
        yield return ("widget-almost-out", () => Widget(298, username: "NamaAkunAnakYangSangatPanjang", clamped: true));
        yield return ("widget-locked", () => Widget(3600, locked: true));
        yield return ("widget-mini", () => Mini(36000));
        yield return ("widget-mini-almost-out", () => Mini(298));
        yield return ("widget-declined", () =>
        {
            var widget = Widget(3600);
            widget.ShowDeclineToast(
                string.Concat(Enumerable.Repeat("Selesaikan PR dan rapikan kamar dulu. ", 6))[..200],
                new DateTime(2026, 1, 1, 17, 30, 0));
            return widget;
        });
    }

    private static WidgetWindow Widget(int seconds, bool locked = false, string username = "Anak", bool clamped = false)
    {
        var widget = new WidgetWindow();
        widget.UpdateData(seconds, Hours, locked, username, clamped);
        return widget;
    }

    private static WidgetWindow Mini(int seconds)
    {
        var widget = Widget(seconds);
        widget.SetCollapsedState(true);
        return widget;
    }
}
