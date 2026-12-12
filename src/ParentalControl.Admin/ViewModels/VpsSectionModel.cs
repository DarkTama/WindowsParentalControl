using System.IO;
using System.Net.Http;
using System.Net.Http.Headers;
using System.Net.Http.Json;
using System.Text.Json;
using System.Windows.Media.Imaging;
using System.Windows.Threading;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using Microsoft.Data.Sqlite;
using ParentalControl.Admin.Services;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Vps;
using ParentalControl.Shared;

namespace ParentalControl.Admin.ViewModels;

/// <summary>The answer of POST /api/pc/enroll: the passkey link, or the short reason it was not made.</summary>
public sealed record EnrollOutcome(string? Url, string? Error);

/// <summary>"Hubungkan VPS" card: pair with the VPS, show the connection, disconnect, and make a passkey link.</summary>
public partial class VpsSectionModel : ObservableObject
{
    public const string EnrollPath = "/api/pc/enroll";
    public const int PasskeyLinkSeconds = 600;

    private readonly Func<string, string, Task<PairResult>> _pair;
    private readonly Func<string, string, Task<EnrollOutcome>> _enroll;
    private readonly Func<string, bool> _confirm;
    private readonly Func<string, bool> _copy;
    private DispatcherTimer? _countdown;
    private DateTime _linkEnds;

    [ObservableProperty]
    private string _address = SettingsRepository.Get(SettingsRepository.KeyVpsUrl, "");

    [ObservableProperty]
    private string _code = "";

    [ObservableProperty]
    private string _state = "";

    [ObservableProperty]
    private string _status = "";

    [ObservableProperty]
    private bool _isPaired;

    [ObservableProperty]
    private bool _isConnected;

    [ObservableProperty]
    [NotifyCanExecuteChangedFor(nameof(PairCommand), nameof(DisconnectCommand), nameof(CreatePasskeyLinkCommand))]
    private bool _isBusy;

    [ObservableProperty]
    private string? _passkeyUrl;

    [ObservableProperty]
    private BitmapSource? _passkeyQr;

    [ObservableProperty]
    private string _passkeyCountdown = "";

    [ObservableProperty]
    private bool _copied;

    /// <param name="pair">Replaced by tests with a fake pairing client.</param>
    /// <param name="enroll">Replaced by tests with a fake enrolment client.</param>
    /// <param name="confirm">Asks before disconnecting; replaced by tests.</param>
    /// <param name="copy">Copies the passkey link; replaced by tests.</param>
    public VpsSectionModel(Func<string, string, Task<PairResult>>? pair = null,
        Func<string, string, Task<EnrollOutcome>>? enroll = null,
        Func<string, bool>? confirm = null,
        Func<string, bool>? copy = null)
    {
        _pair = pair ?? PairWithVps;
        _enroll = enroll ?? EnrollWithVps;
        _confirm = confirm ?? (text => Desktop.Confirm(L.T("admin.vps.disconnect_title"), text));
        _copy = copy ?? Desktop.TryCopy;
        Refresh();
    }

    /// <summary>Re-reads the saved pairing and the last tunnel event. Called on the shell's timer.</summary>
    public void Refresh()
    {
        IsPaired = SettingsRepository.IsVpsEnabled() && VpsSecretStore.Load() is not null;
        IsConnected = IsPaired && LastTunnelEvent() == EventType.VPS_CONNECTED;
        State = !IsPaired ? L.T("admin.vps.state_unpaired")
            : IsConnected ? L.T("admin.vps.state_connected")
            : L.T("admin.vps.state_offline");
        if (!IsPaired) ClearPasskey();
    }

    private bool CanAct => !IsBusy;

    [RelayCommand(CanExecute = nameof(CanAct))]
    private async Task Pair()
    {
        if (string.IsNullOrWhiteSpace(Code))
        {
            Status = L.T("admin.vps.need_code");
            return;
        }

        IsBusy = true;
        Status = L.T("admin.vps.busy");
        try
        {
            var result = await _pair(Address.Trim(), Code.Trim());
            if (result.Ok)
            {
                Code = "";
                Status = L.T("admin.vps.paired");
            }
            else
            {
                Status = L.T(PairErrorKey(result.Error));
            }
        }
        finally
        {
            IsBusy = false;
            Refresh();
        }
    }

    [RelayCommand(CanExecute = nameof(CanAct))]
    private void Disconnect()
    {
        if (!_confirm(L.T("admin.vps.disconnect_text"))) return;

        VpsPairing.Disconnect();
        ClearPasskey();
        Status = L.T("admin.vps.disconnected");
        Refresh();
    }

    [RelayCommand(CanExecute = nameof(CanAct))]
    private async Task CreatePasskeyLink()
    {
        var secret = VpsSecretStore.Load();
        var url = SettingsRepository.Get(SettingsRepository.KeyVpsUrl, "");
        if (!IsPaired || secret is null || url.Length == 0)
        {
            Status = L.T("admin.vps.err_not_paired");
            return;
        }

        IsBusy = true;
        Status = L.T("admin.vps.busy");
        try
        {
            var outcome = await _enroll(url, secret);
            if (outcome.Url is null)
            {
                Status = L.T(EnrollErrorKey(outcome.Error));
                return;
            }

            ShowPasskeyLink(outcome.Url);
            Status = "";
        }
        finally
        {
            IsBusy = false;
        }
    }

    [RelayCommand]
    private void CopyPasskeyLink()
    {
        if (PasskeyUrl is null) return;
        Copied = _copy(PasskeyUrl);
    }

    private void ShowPasskeyLink(string url)
    {
        try
        {
            PasskeyQr = Desktop.Qr(url);
        }
        catch (Exception)
        {
            // A QR that cannot be drawn still leaves the link to copy
            PasskeyQr = null;
        }

        PasskeyUrl = url;
        Copied = false;
        _linkEnds = DateTime.UtcNow.AddSeconds(PasskeyLinkSeconds);
        _countdown ??= new DispatcherTimer { Interval = TimeSpan.FromSeconds(1) };
        _countdown.Tick -= OnCountdownTick;
        _countdown.Tick += OnCountdownTick;
        _countdown.Start();
        UpdateCountdown();
    }

    private void OnCountdownTick(object? sender, EventArgs e) => UpdateCountdown();

    private void UpdateCountdown()
    {
        var left = _linkEnds - DateTime.UtcNow;
        if (left <= TimeSpan.Zero)
        {
            ClearPasskey();
            Status = L.T("admin.vps.passkey_expired");
            return;
        }

        PasskeyCountdown = L.T("admin.vps.passkey_left", left.ToString(@"m\:ss"));
    }

    private void ClearPasskey()
    {
        _countdown?.Stop();
        PasskeyUrl = null;
        PasskeyQr = null;
        PasskeyCountdown = "";
        Copied = false;
    }

    /// <summary>The tunnel's latest connect or disconnect event, or null when none is logged or the database cannot be read.</summary>
    private static EventType? LastTunnelEvent()
    {
        try
        {
            using var connection = DatabaseManager.CreateConnection();
            using var cmd = connection.CreateCommand();
            cmd.CommandText = "SELECT event_type FROM events WHERE event_type IN ('VPS_CONNECTED', 'VPS_DISCONNECTED') ORDER BY timestamp DESC LIMIT 1";
            return cmd.ExecuteScalar() is string name && Enum.TryParse<EventType>(name, out var type) ? type : null;
        }
        catch (Exception e) when (e is SqliteException or IOException or UnauthorizedAccessException)
        {
            return null;
        }
    }

    /// <summary>Maps a pairing error code to a string key. Raw exception text is never shown.</summary>
    public static string PairErrorKey(string? error) => error switch
    {
        "bad_url" => "admin.vps.err_url",
        "bad_code" => "admin.vps.need_code",
        "rejected" => "admin.vps.err_code",
        "rate_limited" => "admin.vps.err_rate",
        "network" => "admin.vps.err_network",
        _ => "admin.vps.err_response",
    };

    /// <summary>Maps an enrolment error code to a string key.</summary>
    public static string EnrollErrorKey(string? error) => error switch
    {
        "unauthorized" => "admin.vps.err_secret",
        "rate_limited" => "admin.vps.err_rate",
        "network" => "admin.vps.err_network",
        "bad_response" => "admin.vps.err_response",
        _ => "admin.vps.err_enroll",
    };

    private static async Task<PairResult> PairWithVps(string address, string code)
    {
        using var http = VpsPairing.CreateHttpClient(address);
        return await VpsPairing.PairAsync(http, address, code, Environment.MachineName, CancellationToken.None);
    }

    private static async Task<EnrollOutcome> EnrollWithVps(string baseUrl, string secret)
    {
        using var http = VpsPairing.CreateHttpClient(baseUrl);
        using var request = new HttpRequestMessage(HttpMethod.Post, baseUrl.TrimEnd('/') + EnrollPath);
        request.Headers.Authorization = new AuthenticationHeaderValue("Bearer", secret);
        try
        {
            using var response = await http.SendAsync(request, CancellationToken.None);
            var status = (int)response.StatusCode;
            if (status == 401) return new EnrollOutcome(null, "unauthorized");
            if (status == 429) return new EnrollOutcome(null, "rate_limited");
            if (!response.IsSuccessStatusCode) return new EnrollOutcome(null, "rejected");

            var reply = await response.Content.ReadFromJsonAsync<EnrollReply>(VpsProtocol.Json, CancellationToken.None);
            if (string.IsNullOrEmpty(reply?.Url) || !Uri.TryCreate(reply.Url, UriKind.Absolute, out _))
                return new EnrollOutcome(null, "bad_response");
            return new EnrollOutcome(reply.Url, null);
        }
        catch (Exception e) when (e is HttpRequestException or TaskCanceledException or JsonException)
        {
            return new EnrollOutcome(null, "network");
        }
    }

    private sealed record EnrollReply(string? Url);
}
