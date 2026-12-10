using System.Windows;
using ParentalControl.Agent;

namespace ParentalControl.UiSmoke;

internal static class WidgetCases
{
    public static IEnumerable<(string Name, Func<FrameworkElement> Build)> All()
    {
        yield return ("widget", () =>
        {
            var widget = new WidgetWindow();
            widget.UpdateData(3600, "08:00 - 22:00", false, "Anak");
            return widget;
        });
    }
}
