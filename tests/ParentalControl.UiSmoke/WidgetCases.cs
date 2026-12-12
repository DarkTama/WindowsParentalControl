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
        yield return ("widget-mini-declined-edge", () =>
        {
            var widget = Mini(36000);
            var edge = SystemParameters.WorkArea.Right;
            widget.Left = edge - 145 - 16; // where fullscreen docking puts the pill
            widget.Top = 16;
            widget.ShowDeclineToast("Selesaikan tugas sekolah terlebih dahulu.", new DateTime(2026, 1, 1, 17, 30, 0));
            if (widget.Left + widget.Width > edge) throw new InvalidOperationException("The decline toast runs past the screen edge");
            return widget;
        });
        yield return ("widget-declined", () =>
        {
            var widget = Widget(3600);
            widget.ShowDeclineToast(
                string.Concat(Enumerable.Repeat("Selesaikan PR dan rapikan kamar dulu. ", 6))[..200],
                new DateTime(2026, 1, 1, 17, 30, 0));
            return widget;
        });
        // Windows account names stop at 20 characters. A turn countdown also gives the warning look.
        yield return ("widget-turn", () =>
        {
            var widget = Widget(298);
            widget.UpdateBoard(new TurnBoardDto("NamaAkunAnakPanjang1", "NamaAkunAnakPanjang2", "17:00"));
            return widget;
        });
        yield return ("widget-turn-none", () =>
        {
            var widget = Widget(3600);
            widget.UpdateBoard(new TurnBoardDto("Kakak", null, null));
            return widget;
        });
        yield return ("widget-unread", () =>
        {
            var widget = Widget(3600);
            widget.SetUnread(3);
            return widget;
        });
        yield return ("widget-mini-unread", () =>
        {
            var widget = Mini(36000);
            widget.SetUnread(3);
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
