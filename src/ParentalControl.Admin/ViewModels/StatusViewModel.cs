using System.Windows.Media.Imaging;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using ParentalControl.Admin.Services;
using ParentalControl.Core;

namespace ParentalControl.Admin.ViewModels;

public partial class StatusViewModel : ObservableObject
{
    private readonly Action _rerunSetup;

    public StatusViewModel(Action rerunSetup, Func<IEnumerable<NetworkCandidate>>? network = null, VpsSectionModel? vps = null)
    {
        _rerunSetup = rerunSetup;
        Vps = vps ?? new VpsSectionModel();
        Web = new WebAccessViewModel(network);
    }

    public WebAccessViewModel Web { get; }
    public TotpViewModel Totp { get; } = new();
    public TelegramViewModel Telegram { get; } = new();
    public VpsSectionModel Vps { get; }
    public string Version => AppVersion.DisplayName;

    public void Refresh() => Vps.Refresh();

    [RelayCommand]
    private void OpenWeb() => MainViewModel.OpenWeb();

    [RelayCommand]
    private void RerunSetup() => _rerunSetup();
}

/// <summary>The address another device uses to reach the web dashboard, with its QR code.</summary>
public partial class WebAccessViewModel : ObservableObject
{
    private readonly Func<IEnumerable<NetworkCandidate>> _network;

    [ObservableProperty]
    private string _url = "";

    [ObservableProperty]
    private BitmapSource? _qr;

    [ObservableProperty]
    private bool _hasNetwork;

    [ObservableProperty]
    private bool _copied;

    public WebAccessViewModel(Func<IEnumerable<NetworkCandidate>>? network = null)
    {
        _network = network ?? WebAddress.Detect;
        Refresh();
    }

    /// <summary>Rebuilds the QR code only when the address changed.</summary>
    public void Refresh()
    {
        string? address = null;
        try
        {
            address = WebAddress.PickLanAddress(_network());
        }
        catch
        {
            // Adapters can disappear while being listed; the next tick tries again
        }

        HasNetwork = address != null;
        var url = WebAddress.AdminUrl(address ?? "localhost", MainViewModel.WebPort);
        if (url == Url) return;

        Url = url;
        Qr = Desktop.Qr(url);
        Copied = false;
    }

    [RelayCommand]
    private void Copy() => Copied = Desktop.TryCopy(Url);
}
