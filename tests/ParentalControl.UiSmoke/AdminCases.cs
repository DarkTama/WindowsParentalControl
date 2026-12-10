using System.Windows;
using ParentalControl.Admin;
using ParentalControl.Admin.Services;
using ParentalControl.Admin.ViewModels;
using ParentalControl.Admin.Views;
using ParentalControl.Core;
using ParentalControl.Core.Data;

namespace ParentalControl.UiSmoke;

internal static class AdminCases
{
    private const string FakeSecret = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP";

    // Fixed answers, so rendering never asks about the real service or puts this PC's address in a PNG
    private static IEnumerable<NetworkCandidate> Lan() => [new("192.168.100.200", true, false)];
    private static IEnumerable<NetworkCandidate> NoNetwork() => [];

    public static IEnumerable<(string Name, Func<FrameworkElement> Build)> All()
    {
        yield return ("admin-status-on-running", () => Shell(totp: true, ServiceState.Running));
        yield return ("admin-status-off-stopped", () => Shell(totp: false, ServiceState.Stopped));
        yield return ("admin-status-console-error", () =>
        {
            var window = Shell(totp: true, ServiceState.Console);
            ((MainViewModel)window.DataContext).LoadError =
                string.Format((string)Application.Current.FindResource("admin.children.load_failed"), "The RPC server is unavailable.");
            return window;
        });
        yield return ("admin-wizard-shell", () =>
        {
            var window = Shell(totp: false, ServiceState.Running);
            var main = (MainViewModel)window.DataContext;
            main.ShowWizard();
            ((WizardViewModel)main.Current).StepIndex = 1;
            return window;
        });

        // The whole status page, including what is below the fold
        yield return ("admin-page-totp-on", () => Page(totp: true, Lan, 704));
        yield return ("admin-page-totp-off", () => Page(totp: false, NoNetwork, 704));
        yield return ("admin-page-new-key-narrow", () =>
        {
            var view = Page(totp: true, Lan, 544); // content width at the window's MinWidth
            var status = (StatusViewModel)view.DataContext;
            status.Totp.NewKeyCommand.Execute(null);
            status.Totp.Code = "12";
            status.Totp.ActivateCommand.Execute(null);
            return view;
        });
    }

    private static void Seed(bool totp)
    {
        DatabaseManager.Initialize();
        UserRepository.Upsert("S-1-5-21-smoke-1", "Raka", true);
        SettingsRepository.Set(SettingsRepository.KeyTotpSecret, FakeSecret);
        SettingsRepository.Set(SettingsRepository.KeyTotpEnabled, totp ? "true" : "false");
    }

    private static MainWindow Shell(bool totp, ServiceState service)
    {
        Seed(totp);
        var main = new MainViewModel(() => service, Lan);
        main.ShowStatus(); // with TOTP off the app would open the wizard
        return new MainWindow { DataContext = main };
    }

    private static StatusView Page(bool totp, Func<IEnumerable<NetworkCandidate>> network, double width)
    {
        Seed(totp);
        return new StatusView { DataContext = new StatusViewModel(() => { }, network), Width = width };
    }
}
