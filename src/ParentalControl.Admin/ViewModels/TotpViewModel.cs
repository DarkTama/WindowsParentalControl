using System.Windows.Media.Imaging;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using ParentalControl.Admin.Services;
using ParentalControl.Core.Data;
using ParentalControl.Core.Security;
using ParentalControl.Core.Setup;
using ParentalControl.Shared;

namespace ParentalControl.Admin.ViewModels;

/// <summary>The web sign-in code. A key that is only shown (pending) is stored once a code from it passes.</summary>
public partial class TotpViewModel : ObservableObject
{
    [ObservableProperty]
    [NotifyPropertyChangedFor(nameof(NeedsCode), nameof(IsSettled))]
    private bool _isEnabled;

    [ObservableProperty]
    [NotifyPropertyChangedFor(nameof(NeedsCode), nameof(IsSettled))]
    private bool _isReplacing;

    [ObservableProperty]
    private string _secret = "";

    [ObservableProperty]
    private BitmapSource? _qr;

    [ObservableProperty]
    private string _code = "";

    [ObservableProperty]
    private string _error = "";

    [ObservableProperty]
    private bool _copied;

    public TotpViewModel() => Load();

    /// <summary>Raised after a code passes and the key is stored.</summary>
    public event Action? Enabled;

    public bool NeedsCode => !IsEnabled || IsReplacing;

    /// <summary>On, with no new key waiting for its code.</summary>
    public bool IsSettled => IsEnabled && !IsReplacing;

    private void Load()
    {
        var stored = SettingsRepository.Get(SettingsRepository.KeyTotpSecret);
        IsEnabled = SettingsRepository.Get(SettingsRepository.KeyTotpEnabled, "false") == "true"
            && !string.IsNullOrWhiteSpace(stored);
        IsReplacing = false;
        Show(string.IsNullOrWhiteSpace(stored) ? TotpService.GenerateSecret() : stored.Trim());
    }

    private void Show(string secret)
    {
        Secret = secret;
        Qr = Desktop.Qr(TotpService.GenerateOtpauthUri("ParentalControl", Environment.MachineName, secret));
        Code = "";
        Error = "";
        Copied = false;
    }

    [RelayCommand]
    private void Activate()
    {
        try
        {
            if (!TotpSetup.TryEnable(Secret, Code.Replace(" ", "")))
            {
                Error = L.T("admin.totp.bad_code");
                return;
            }
            Load();
        }
        catch (Exception ex)
        {
            Error = L.T("admin.error", ex.Message);
            return;
        }
        Enabled?.Invoke();
    }

    [RelayCommand]
    private void NewKey()
    {
        IsReplacing = true;
        Show(TotpService.GenerateSecret());
    }

    [RelayCommand]
    private void Cancel() => Load();

    [RelayCommand]
    private void Disable()
    {
        if (!Desktop.Confirm(L.T("admin.totp.title"), L.T("admin.totp.disable_warning"))) return;
        try
        {
            TotpSetup.Disable();
            Load();
        }
        catch (Exception ex)
        {
            Error = L.T("admin.error", ex.Message);
        }
    }

    [RelayCommand]
    private void Copy() => Copied = Desktop.TryCopy(Secret);
}
