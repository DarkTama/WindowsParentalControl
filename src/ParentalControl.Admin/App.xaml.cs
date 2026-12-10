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
        L.Load(this, SettingsRepository.Get(SettingsRepository.KeyLanguagePreset, "id"));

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
