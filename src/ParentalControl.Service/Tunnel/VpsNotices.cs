using System.Text.Json;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Services;

namespace ParentalControl.Service.Tunnel;

/// <summary>What the PC does when the VPS tells it something happened (calls VPS to PC).</summary>
public static class VpsNotices
{
    public const string DeviceLinked = "device.linked";
    public const string DeviceRevoked = "device.revoked";
    public const string AdminSessionStarted = "admin.session.started";

    /// <summary>Handles one call. Returns false for an op this PC does not know.</summary>
    public static async Task<bool> HandleAsync(string op, JsonElement? args, TelegramBotService telegram, Serilog.ILogger logger)
    {
        var a = args is { ValueKind: JsonValueKind.Object } obj ? obj : default;
        switch (op)
        {
            case DeviceLinked:
            {
                var sid = Text(a, "childSid");
                var child = Text(a, "childName") is { Length: > 0 } n ? n : UserRepository.GetBySid(sid)?.Username ?? "?";
                var device = Text(a, "deviceName");
                var pending = a.ValueKind == JsonValueKind.Object && a.TryGetProperty("pending", out var p) && p.ValueKind == JsonValueKind.True;
                EventRepository.LogEvent(sid, EventType.DEVICE_LINKED, Clean(device));
                // A phone that is waiting for approval does not link the child yet.
                if (!pending) LinkEnforcement.OnLinked(sid);
                await NotifyAsync(telegram, SettingsText(
                    $"HP baru terhubung ke akun {Clean(child)}: {Clean(device)}{(pending ? " (menunggu persetujuan)" : "")}",
                    $"New phone linked to {Clean(child)}'s account: {Clean(device)}{(pending ? " (waiting for approval)" : "")}"), logger);
                return true;
            }
            case DeviceRevoked:
                EventRepository.LogEvent(Text(a, "childSid"), EventType.DEVICE_REVOKED, Clean(Text(a, "deviceName")));
                return true;
            case AdminSessionStarted:
                EventRepository.LogEvent("", EventType.ADMIN_VPS_SESSION,
                    $"remember={(a.ValueKind == JsonValueKind.Object && a.TryGetProperty("remember", out var r) && r.ValueKind == JsonValueKind.True)}");
                if (SettingsRepository.IsVpsNotifyNewSessionEnabled())
                    await NotifyAsync(telegram, SettingsText(
                        "Sesi admin baru dibuka lewat VPS. Jika bukan Anda, putuskan VPS di PC.",
                        "A new admin session was opened through the VPS. If this was not you, disconnect the VPS on the PC."), logger);
                return true;
            default:
                return false;
        }
    }

    /// <summary>Strip what Markdown would read as formatting and what a name should not carry.</summary>
    private static string Clean(string s)
    {
        var t = new string(s.Where(c => !char.IsControl(c) && c is not ('*' or '_' or '`' or '[' or ']')).ToArray());
        return t.Length > 60 ? t[..60] : t;
    }

    private static string SettingsText(string id, string en) =>
        SettingsRepository.Get(SettingsRepository.KeyLanguagePreset, "id") == "en" ? en : id;

    private static string Text(JsonElement a, string name) =>
        a.ValueKind == JsonValueKind.Object && a.TryGetProperty(name, out var v) && v.ValueKind == JsonValueKind.String ? v.GetString() ?? "" : "";

    /// <summary>Sends to Telegram, or keeps the message for the next time the internet is back.</summary>
    private static async Task NotifyAsync(TelegramBotService telegram, string text, Serilog.ILogger logger)
    {
        var chatId = SettingsRepository.Get(SettingsRepository.KeyTelegramChatId);
        var sent = false;
        try
        {
            sent = !string.IsNullOrWhiteSpace(chatId) && await TelegramBotService.CheckConnectivityAsync() && await telegram.SendTextMessageAsync(chatId, text);
        }
        catch (Exception e)
        {
            logger.Warning(e, "VPS notice could not be sent");
        }
        // No Telegram set up: nothing to deliver now or later.
        if (!sent && !string.IsNullOrWhiteSpace(chatId)) PendingNotificationRepository.Enqueue("VPS_NOTICE", JsonSerializer.Serialize(new { text }), DateTime.Now);
    }
}
