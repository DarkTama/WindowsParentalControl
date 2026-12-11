using System.Windows;
using ParentalControl.Admin;
using ParentalControl.Admin.Services;
using ParentalControl.Admin.ViewModels;
using ParentalControl.Admin.Views;
using ParentalControl.Core;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Setup;
using ParentalControl.Core.Vps;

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
        // The wizard in the shell, one case per step
        yield return ("admin-wizard-children", () => Wizard(Family, language: ""));
        yield return ("admin-wizard-children-none", () => Wizard([Parent]));
        yield return ("admin-wizard-children-unpicked", () => Wizard(Family, restrict: false));
        yield return ("admin-wizard-schedule-keep", () => Wizard(Family, step: 1));
        yield return ("admin-wizard-schedule-error-long-name", () => Wizard(
            [new("S-1-5-21-smoke-2", LongName, false), Parent], step: 1, restrict: false, setup: w =>
            {
                w.Accounts[0].IsChild = true;
                w.StepIndex = 0;
                w.NextCommand.Execute(null);
                w.Child!.Start = "25:00";
                w.NextCommand.Execute(null);
            }));
        yield return ("admin-wizard-schedule-preset", () => Wizard(Family, step: 1, setup: w =>
        {
            w.Child!.Keep = false;
            w.Child.IsWeekend = true;
        }));
        yield return ("admin-wizard-connect", () => Wizard(Family, step: 2));
        yield return ("admin-wizard-connect-ready", () => Wizard(Family, step: 2, totp: true));
        yield return ("admin-wizard-done", () => Wizard(Family, step: 3, totp: true));

        // The connect step including what is below the fold, at the window's MinWidth
        yield return ("admin-wizard-page-connect", () =>
        {
            var window = Wizard(Family, step: 2);
            var model = ((MainViewModel)window.DataContext).Current;
            return new WizardView { DataContext = model, Width = 544 };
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

    // The VPS card in its three states. Each case sets the pairing it needs and clears it again, so the others stay unpaired.
    public static IEnumerable<(string Name, Func<FrameworkElement> Build)> VpsCards()
    {
        yield return ("admin-page-vps-unpaired", () => VpsPage(paired: false, connected: false, passkey: false));
        yield return ("admin-page-vps-paired-offline", () => VpsPage(paired: true, connected: false, passkey: false));
        yield return ("admin-page-vps-connected", () => VpsPage(paired: true, connected: true, passkey: false));
        yield return ("admin-page-vps-passkey-qr", () => VpsPage(paired: true, connected: true, passkey: true));
        yield return ("admin-page-vps-error-narrow", () => VpsPage(paired: false, connected: false, passkey: false, width: 544, pairFails: true));
    }

    private static StatusView VpsPage(bool paired, bool connected, bool passkey, double width = 704, bool pairFails = false)
    {
        Seed(totp: true);
        SettingsRepository.Set(SettingsRepository.KeyVpsUrl, paired ? "https://pc.example.com" : "");
        SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, paired ? "true" : "false");
        if (paired) VpsSecretStore.Save("smoke-secret"); else VpsSecretStore.Clear();
        EventRepository.LogEvent("", connected ? EventType.VPS_CONNECTED : EventType.VPS_DISCONNECTED);

        var vps = new VpsSectionModel(
            pair: (_, _) => Task.FromResult(new PairResult(false, "rejected")),
            enroll: (_, _) => Task.FromResult(new EnrollOutcome("https://pc.example.com/enroll?t=0123456789abcdef0123456789abcdef", null)),
            confirm: _ => true, copy: _ => true);
        var view = new StatusView { DataContext = new StatusViewModel(() => { }, Lan, vps), Width = width };

        // The model's own rules, checked where the WPF types are available: the unit tests do not reference Admin.
        Check(vps.IsPaired == paired, "IsPaired follows the saved pairing");
        Check(vps.IsConnected == (paired && connected), "IsConnected needs a pairing and a connect event");
        if (passkey)
        {
            vps.CreatePasskeyLinkCommand.Execute(null);
            Check(vps.PasskeyUrl != null && vps.PasskeyQr != null && vps.PasskeyCountdown.Length > 0, "The passkey link, its QR and countdown show");
        }
        if (pairFails)
        {
            vps.Address = "https://pc.example.com";
            vps.Code = "123456";
            vps.PairCommand.Execute(null);
            Check(vps.Status.Length > 0 && !vps.IsPaired, "A refused code shows a message and stays unpaired");
        }
        return view;
    }

    private static void Check(bool ok, string what)
    {
        if (!ok) throw new InvalidOperationException("VPS card check failed: " + what);
    }

    private const string LongName = "Muhammad_Alexander_Raka_Pratama_Wijayaku"; // 40 characters
    private static readonly WindowsAccount Parent = new("S-1-5-21-smoke-admin", "Ayah", true);
    private static readonly WindowsAccount[] Family =
        [new("S-1-5-21-smoke-1", "Raka", false), new("S-1-5-21-smoke-3", "Sinta", false), Parent];

    private static MainWindow Wizard(WindowsAccount[] accounts, int step = 0, bool totp = false, bool restrict = true,
        string language = "id", Action<WizardViewModel>? setup = null)
    {
        DatabaseManager.Initialize();
        foreach (var user in UserRepository.GetAll()) UserRepository.DeleteBySid(user.Sid);
        SettingsRepository.Set(SettingsRepository.KeyLanguagePreset, language);
        SettingsRepository.Set(SettingsRepository.KeyTotpSecret, FakeSecret);
        SettingsRepository.Set(SettingsRepository.KeyTotpEnabled, totp ? "true" : "false");
        if (restrict && accounts[0] is { IsAdmin: false } first)
            ChildSetup.Add(UserRepository.Upsert(first.Sid, first.Username, false).Id, null);

        var main = new MainViewModel(() => ServiceState.Running, Lan, () => accounts);
        main.ShowWizard();
        var wizard = (WizardViewModel)main.Current;
        wizard.StepIndex = step;
        setup?.Invoke(wizard);
        return new MainWindow { DataContext = main };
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
