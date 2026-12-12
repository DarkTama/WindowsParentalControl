using System.Globalization;
using System.Text.Json;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Services;
using ParentalControl.Core.Vps;

namespace ParentalControl.Service.Tunnel;

/// <summary>
/// Watches the VPS from the PC and sends at most one Telegram alert when it stays unreachable past
/// <c>vps_alert_minutes</c>, plus one recovery message with the outage duration when it comes back.
/// </summary>
public sealed class VpsHealthMonitor : BackgroundService
{
    public static TimeSpan CheckInterval = TimeSpan.FromSeconds(60);
    private static readonly TimeSpan HealthTimeout = TimeSpan.FromSeconds(5);

    public sealed record OutageInfo(string Since);

    private readonly TelegramBotService? _telegram;
    private readonly Serilog.ILogger? _logger;
    private readonly Func<DateTime> _now;
    private readonly Func<Task<bool>> _health;
    private readonly Func<bool> _tunnelUp;
    private readonly Func<Task<bool>> _hasInternet;
    private readonly Func<string, Task<bool>> _sendTelegram;

    private string? _cachedBaseUrl;
    private HttpClient? _httpClient;

    [ActivatorUtilitiesConstructor]
    public VpsHealthMonitor(TelegramBotService telegram, Serilog.ILogger logger)
    {
        _telegram = telegram;
        _logger = logger;
        _now = () => DateTime.Now;
        _health = () => ProbeHealthAsync(CancellationToken.None);
        _tunnelUp = () => TunnelWorker.Current?.Connected ?? false;
        _hasInternet = TelegramBotService.CheckConnectivityAsync;
        _sendTelegram = async text =>
        {
            var chatId = SettingsRepository.Get(SettingsRepository.KeyTelegramChatId);
            if (string.IsNullOrWhiteSpace(chatId)) return false;
            return await telegram.SendTextMessageAsync(chatId, text);
        };
    }

    public VpsHealthMonitor(
        Func<DateTime>? now = null,
        Func<Task<bool>>? health = null,
        Func<bool>? tunnelUp = null,
        Func<Task<bool>>? hasInternet = null,
        Func<string, Task<bool>>? sendTelegram = null,
        Serilog.ILogger? logger = null)
    {
        _logger = logger;
        _now = now ?? (() => DateTime.Now);
        _health = health ?? (() => ProbeHealthAsync(CancellationToken.None));
        _tunnelUp = tunnelUp ?? (() => TunnelWorker.Current?.Connected ?? false);
        _hasInternet = hasInternet ?? TelegramBotService.CheckConnectivityAsync;
        _sendTelegram = sendTelegram ?? (_ => Task.FromResult(false));
    }

    /// <summary>Current open VPS outage for the Beranda strip, or null when healthy or disabled.</summary>
    public static OutageInfo? CurrentOutage()
    {
        if (!SettingsRepository.IsVpsEnabled()) return null;
        var sinceStr = SettingsRepository.Get(SettingsRepository.KeyVpsOutageSince);
        if (string.IsNullOrWhiteSpace(sinceStr)) return null;
        if (!DateTime.TryParse(sinceStr, CultureInfo.InvariantCulture, DateTimeStyles.RoundtripKind, out var since))
            return null;
        return new OutageInfo(since.ToString("HH:mm", CultureInfo.InvariantCulture));
    }

    protected override async Task ExecuteAsync(CancellationToken stoppingToken)
    {
        using var timer = new PeriodicTimer(CheckInterval);
        while (await timer.WaitForNextTickAsync(stoppingToken))
        {
            try
            {
                await CheckOnceAsync(stoppingToken);
            }
            catch (OperationCanceledException) when (stoppingToken.IsCancellationRequested)
            {
                break;
            }
            catch (Exception ex)
            {
                _logger?.Warning(ex, "VPS health monitor tick failed");
            }
        }
    }

    public async Task CheckOnceAsync(CancellationToken ct = default)
    {
        if (!SettingsRepository.IsVpsEnabled()) return;

        var reachable = _tunnelUp() || await _health();
        if (!reachable && !await _hasInternet()) return;

        var sinceStr = SettingsRepository.Get(SettingsRepository.KeyVpsOutageSince);
        var alerted = SettingsRepository.Get(SettingsRepository.KeyVpsOutageAlerted) == "true";
        var hasSince = DateTime.TryParse(sinceStr, CultureInfo.InvariantCulture, DateTimeStyles.RoundtripKind, out var since);

        if (reachable)
        {
            if (string.IsNullOrWhiteSpace(sinceStr)) return;

            SettingsRepository.Set(SettingsRepository.KeyVpsOutageSince, "");
            SettingsRepository.Set(SettingsRepository.KeyVpsOutageAlerted, "false");

            if (alerted && hasSince)
            {
                var now = _now();
                var durationMinutes = Math.Max(1, (int)Math.Round((now - since).TotalMinutes));
                EventRepository.LogEvent("", EventType.VPS_RECOVERED, $"duration={durationMinutes}m");
                var text = FormatText(
                    $"VPS kembali terjangkau (gangguan selama {durationMinutes} menit, sejak {since:HH:mm}).",
                    $"VPS is reachable again (outage lasted {durationMinutes} minutes, since {since:HH:mm}).");
                await NotifyAsync(text, now);
            }
            return;
        }

        var currentTime = _now();
        if (!hasSince || string.IsNullOrWhiteSpace(sinceStr))
        {
            since = currentTime;
            SettingsRepository.Set(SettingsRepository.KeyVpsOutageSince, since.ToString("O", CultureInfo.InvariantCulture));
            SettingsRepository.Set(SettingsRepository.KeyVpsOutageAlerted, "false");
            return;
        }

        var alertMinutes = SettingsRepository.GetVpsAlertMinutes();
        if (alertMinutes <= 0 || alerted) return;

        var elapsed = currentTime - since;
        if (elapsed < TimeSpan.FromMinutes(alertMinutes)) return;

        SettingsRepository.Set(SettingsRepository.KeyVpsOutageAlerted, "true");
        EventRepository.LogEvent("", EventType.VPS_OUTAGE_ALERTED, $"since={since:HH:mm}");
        var elapsedMinutes = Math.Max(1, (int)Math.Floor(elapsed.TotalMinutes));
        var alertText = FormatText(
            $"VPS tidak terjangkau sejak {since:HH:mm} ({elapsedMinutes} menit).",
            $"VPS unreachable since {since:HH:mm} ({elapsedMinutes} minutes).");
        await NotifyAsync(alertText, currentTime);
    }

    private async Task<bool> ProbeHealthAsync(CancellationToken ct)
    {
        if (!VpsPairing.TryNormalizeUrl(SettingsRepository.Get(SettingsRepository.KeyVpsUrl), out var baseUrl))
            return false;

        try
        {
            var client = GetOrCreateClient(baseUrl);
            using var timeoutCts = CancellationTokenSource.CreateLinkedTokenSource(ct);
            timeoutCts.CancelAfter(HealthTimeout);
            using var response = await client.GetAsync(baseUrl + "/healthz?deep=1", timeoutCts.Token);
            return response.IsSuccessStatusCode;
        }
        catch (Exception e) when (e is HttpRequestException or TaskCanceledException or OperationCanceledException)
        {
            return false;
        }
    }

    private HttpClient GetOrCreateClient(string baseUrl)
    {
        if (_httpClient != null && string.Equals(_cachedBaseUrl, baseUrl, StringComparison.Ordinal))
            return _httpClient;

        _httpClient?.Dispose();
        var client = VpsPairing.CreateHttpClient(baseUrl);
        client.Timeout = HealthTimeout;
        _cachedBaseUrl = baseUrl;
        _httpClient = client;
        return client;
    }

    private async Task NotifyAsync(string text, DateTime now)
    {
        var sent = false;
        try
        {
            sent = await _sendTelegram(text);
        }
        catch (Exception e)
        {
            _logger?.Warning(e, "VPS health monitor could not send Telegram message");
        }

        if (!sent && (_telegram == null || !string.IsNullOrWhiteSpace(SettingsRepository.Get(SettingsRepository.KeyTelegramChatId))))
        {
            PendingNotificationRepository.Enqueue("VPS_NOTICE", JsonSerializer.Serialize(new { text }), now);
        }
    }

    private static string FormatText(string id, string en) =>
        SettingsRepository.Get(SettingsRepository.KeyLanguagePreset, "id") == "en" ? en : id;

    public override void Dispose()
    {
        _httpClient?.Dispose();
        base.Dispose();
    }
}
