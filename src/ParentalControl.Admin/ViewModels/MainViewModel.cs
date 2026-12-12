using System.Diagnostics;
using System.Windows;
using System.Windows.Threading;
using CommunityToolkit.Mvvm.ComponentModel;
using ParentalControl.Admin.Services;
using ParentalControl.Core;
using ParentalControl.Core.Data;
using ParentalControl.Core.Setup;
using ParentalControl.Shared;

namespace ParentalControl.Admin.ViewModels;

/// <summary>The shell: sidebar state plus the page shown, either the setup wizard or the status page.</summary>
public partial class MainViewModel : ObservableObject
{
    private readonly Func<ServiceState> _probe;
    private readonly Func<IEnumerable<NetworkCandidate>> _network;
    private readonly Func<IEnumerable<WindowsAccount>>? _accounts;
    private DispatcherTimer? _timer;

    [ObservableProperty]
    [NotifyPropertyChangedFor(nameof(IsWizard))]
    private ObservableObject _current = null!;

    [ObservableProperty]
    private ServiceState _service;

    [ObservableProperty]
    private string _versionPort = "";

    [ObservableProperty]
    private string? _loadError;

    /// <param name="probe">Replaced by UiSmoke, so rendering never asks about the real service.</param>
    /// <param name="network">Replaced by UiSmoke with a fixed address.</param>
    /// <param name="accounts">Replaced by UiSmoke, so rendering never lists this PC's accounts.</param>
    public MainViewModel(Func<ServiceState>? probe = null, Func<IEnumerable<NetworkCandidate>>? network = null,
        Func<IEnumerable<WindowsAccount>>? accounts = null)
    {
        _accounts = accounts;
        _probe = probe ?? ServiceMonitor.Check;
        _network = network ?? WebAddress.Detect;
        if (SetupState.NeedsWizard()) ShowWizard();
        else ShowStatus();
        Refresh();
    }

    public static int WebPort => WebAddress.Port(Environment.GetEnvironmentVariable("PARENTAL_CONTROL_WEB_PORT"));

    public bool IsWizard => Current is WizardViewModel;

    public bool IsThemeSystem { get => ThemeManager.Mode == "system"; set => SetTheme(value, "system"); }
    public bool IsThemeLight { get => ThemeManager.Mode == "light"; set => SetTheme(value, "light"); }
    public bool IsThemeDark { get => ThemeManager.Mode == "dark"; set => SetTheme(value, "dark"); }

    private static void SetTheme(bool chosen, string mode)
    {
        if (chosen) ThemeManager.SetMode(mode);
    }

    /// <summary>The VPS dashboard when this PC is paired with one, else the local dashboard.</summary>
    public static string DashboardUrl()
    {
        var vps = SettingsRepository.Get(SettingsRepository.KeyVpsUrl, "");
        if (SettingsRepository.IsVpsEnabled() && vps.Length > 0) return vps.TrimEnd('/') + "/admin";
        return WebAddress.AdminUrl("localhost", WebPort);
    }

    /// <summary>Opens through Explorer, so the browser does not inherit this app's administrator rights.</summary>
    public static void OpenWeb()
    {
        try
        {
            Process.Start("explorer.exe", DashboardUrl())?.Dispose();
        }
        catch (Exception ex)
        {
            MessageBox.Show(L.T("admin.error", ex.Message), L.T("admin.window_title"), MessageBoxButton.OK, MessageBoxImage.Error);
        }
    }

    public void ShowStatus() => Current = new StatusViewModel(ShowWizard, _network);

    public void ShowWizard() =>
        Current = new WizardViewModel(ShowStatus, _accounts, _network, error => LoadError = error);

    public void Start()
    {
        _timer = new DispatcherTimer { Interval = TimeSpan.FromSeconds(5) };
        _timer.Tick += (_, _) => Refresh();
        _timer.Start();
    }

    public void Stop() => _timer?.Stop();

    private void Refresh()
    {
        Service = _probe();
        VersionPort = L.T("admin.service.version_port", AppVersion.DisplayName, WebPort);
        (Current as StatusViewModel)?.Web.Refresh();
        (Current as StatusViewModel)?.Refresh();
        (Current as WizardViewModel)?.Web.Refresh();
    }
}
