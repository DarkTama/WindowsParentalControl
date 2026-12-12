using System.Windows;
using ParentalControl.Admin.Services;
using ParentalControl.Admin.ViewModels;
using ParentalControl.Core.Data;
using ParentalControl.Core.Setup;
using ParentalControl.Shared;

namespace ParentalControl.Admin;

public partial class App : Application
{
    protected override void OnStartup(StartupEventArgs e)
    {
        base.OnStartup(e);
        DatabaseManager.Initialize();
        ThemeManager.Init(this);
        // The admin's name defaults to this Windows account (set once; changed later in the settings).
        try { AdminNameDetector.SeedIfEmpty(); } catch { /* the name stays empty and falls back to "admin" */ }
        L.Load(this, SettingsRepository.Get(SettingsRepository.KeyLanguagePreset, "id"), SettingsRepository.GetAdminName());

        string? loadError = null;
        try
        {
            UserSync.Apply(UserDiscovery.GetAccounts());
        }
        catch (Exception ex)
        {
            loadError = L.T("admin.children.load_failed", ex.Message);
        }

        var model = new MainViewModel { LoadError = loadError };
        new MainWindow { DataContext = model }.Show();
        model.Start();
    }

    protected override void OnExit(ExitEventArgs e)
    {
        ThemeManager.Shutdown();
        base.OnExit(e);
    }
}
