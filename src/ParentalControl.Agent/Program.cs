using System.Security.Principal;
using ParentalControl.Core;
using ParentalControl.Shared;

namespace ParentalControl.Agent;

internal static class Program
{
    private static Mutex? _mutex;

    [STAThread]
    private static void Main(string[] args)
    {
        // 1. Prevent duplicate agent instances for the same user session.
        var mutexName = $"Global\\ParentalControlAgent_{Environment.UserName}";
        _mutex = new Mutex(true, mutexName, out var createdNew);
        if (!createdNew)
        {
            return;
        }

        // 2. Run native WPF Application message loop for smooth rendering, drag, and layered windows
        var app = new System.Windows.Application
        {
            ShutdownMode = System.Windows.ShutdownMode.OnExplicitShutdown
        };

        // Theme and strings first: the controller builds the widget and tray menu from them.
        ThemeManager.Init(app);
        var prefs = UiPreferences.Load();
        L.Load(app, prefs.Language, prefs.AdminName);

        using var controller = new AgentController(app);
        app.Run();
        ThemeManager.Shutdown();
    }
}
