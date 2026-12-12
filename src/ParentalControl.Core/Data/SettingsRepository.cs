using Microsoft.Data.Sqlite;

namespace ParentalControl.Core.Data;

public static class SettingsRepository
{
    public const string KeyTelegramBotToken = "telegram_bot_token";
    public const string KeyTelegramChatId = "telegram_chat_id";
    public const string KeyTelegramNotifySignIn = "telegram_notify_sign_in";
    public const string KeyTelegramNotifySignOut = "telegram_notify_sign_out";
    public const string KeyTelegramNotifyAdminLogon = "telegram_notify_admin_logon";
    public const string KeyTotpSecret = "totp_secret";
    public const string KeyTotpEnabled = "totp_enabled";
    public const string KeyAlertIntervals = "alert_intervals"; // e.g. "15,5,1"
    public const string KeyMaxDailyRequests = "max_daily_requests"; // default: 1
    public const string KeyLanguagePreset = "language_preset"; // "id" or "en"
    public const string KeyAdminDisplayName = "admin_display_name"; // what the child sees instead of "parent"; empty until set
    public const string KeyPromptResponsePresets = "prompt_response_presets";
    public const string DefaultPromptResponsePresets = "Sebentar lagi selesai game\nSedang tugas sekolah\nOke, segera logout\nTanggung, minta waktu 5 menit lagi";

    // VPS tunnel (project 4). vps_secret holds a DPAPI blob, never the plain secret.
    public const string KeyVpsEnabled = "vps_enabled";
    public const string KeyVpsUrl = "vps_url";
    public const string KeyVpsSecret = "vps_secret";
    public const string KeyVpsNotifyNewSession = "vps_notify_new_session"; // default: true
    public const string KeyLinkRequiresApproval = "link_requires_approval"; // default: false
    public const string KeyVpsAlertMinutes = "vps_alert_minutes"; // default: 5, 0 = off
    public const string KeyVpsOutageSince = "vps_outage_since"; // ISO local time; empty when no outage
    public const string KeyVpsOutageAlerted = "vps_outage_alerted"; // "true" once an outage alert was sent

    // Mandatory phone link (project 5). link_mode_<sid> is required|remind|off, default required.
    public const string KeyLinkModePrefix = "link_mode_";
    public const string KeyLinkFreeMinutes = "link_free_minutes"; // default: 15
    public const string KeyLinkCoverIdleMinutes = "link_cover_idle_minutes"; // default: 3
    public const string KeyLinkReopenMinutes = "link_reopen_minutes"; // default: 10
    public const string KeyLinkFailopenNotice = "link_failopen_notice"; // date of the last "no limit, VPS down" event

    public const string KeyTurnWrapUpMinutes = "turn_wrapup_minutes"; // default: 10

    // Customizable message keys
    public const string KeyMsgLimitWarn = "msg_limit_warn";
    public const string KeyMsgCurfewWarn = "msg_curfew_warn";
    public const string KeyMsgLimitReached = "msg_limit_reached";
    public const string KeyMsgCurfewReached = "msg_curfew_reached";
    public const string KeyMsgLoginDeniedLimit = "msg_login_denied_limit";
    public const string KeyMsgLoginDeniedCurfew = "msg_login_denied_curfew";
    public const string KeyMsgRemoteLock = "msg_remote_lock";
    public const string KeyMsgBonusGranted = "msg_bonus_granted";
    public static string Get(string key, string defaultValue = "")
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = "SELECT value FROM app_settings WHERE key = @key";
        cmd.Parameters.AddWithValue("@key", key);

        var result = cmd.ExecuteScalar();
        return result?.ToString() ?? defaultValue;
    }

    /// <summary>The admin's display name, or <paramref name="fallback"/> while none is stored.</summary>
    public static string GetAdminName(string fallback = "admin")
    {
        var name = Get(KeyAdminDisplayName).Trim();
        return name.Length == 0 ? fallback : name;
    }

    /// <summary>Stores the name the first time only (the Admin app does this on start); false when one is already there or the name is empty.</summary>
    public static bool SeedAdminName(string? detected)
    {
        var name = (detected ?? "").Trim();
        if (name.Length == 0 || Get(KeyAdminDisplayName).Trim().Length > 0) return false;
        if (!Models.SettingsInput.TryCleanAdminName(name, out var clean)) return false;
        Set(KeyAdminDisplayName, clean);
        return true;
    }

    public static int GetMaxDailyRequests()
    {
        var val = Get(KeyMaxDailyRequests, "1");
        return int.TryParse(val, out var max) && max >= 0 ? max : 1;
    }

    /// <summary>Minutes left to the holder when a turn is forced or approved by the parent, 1-60.</summary>
    public static int GetTurnWrapUpMinutes() =>
        int.TryParse(Get(KeyTurnWrapUpMinutes), out var minutes) ? Math.Clamp(minutes, 1, 60) : 10;

    public static Links.LinkMode GetLinkMode(string sid) => Get(KeyLinkModePrefix + sid, "required") switch
    {
        "remind" => Links.LinkMode.Remind,
        "off" => Links.LinkMode.Off,
        _ => Links.LinkMode.Required,
    };

    public static void SetLinkMode(string sid, Links.LinkMode mode) =>
        Set(KeyLinkModePrefix + sid, mode.ToString().ToLowerInvariant());

    public static int GetLinkFreeMinutes() => GetClamped(KeyLinkFreeMinutes, 15, 1, 240);
    public static int GetLinkCoverIdleMinutes() => GetClamped(KeyLinkCoverIdleMinutes, 3, 1, 60);
    public static int GetLinkReopenMinutes() => GetClamped(KeyLinkReopenMinutes, 10, 1, 120);

    private static int GetClamped(string key, int fallback, int min, int max) =>
        int.TryParse(Get(key), out var v) ? Math.Clamp(v, min, max) : fallback;

    public static bool IsVpsEnabled() => Get(KeyVpsEnabled, "false") == "true";

    public static bool IsVpsNotifyNewSessionEnabled() => Get(KeyVpsNotifyNewSession, "true") == "true";

    public static bool IsLinkApprovalRequired() => Get(KeyLinkRequiresApproval, "false") == "true";

    public static int GetVpsAlertMinutes() =>
        int.TryParse(Get(KeyVpsAlertMinutes), out var v) ? Math.Clamp(v, 0, 120) : 5;

    public static bool IsTelegramNotifySignInEnabled()
    {
        return Get(KeyTelegramNotifySignIn, "true") == "true";
    }

    public static bool IsTelegramNotifySignOutEnabled()
    {
        return Get(KeyTelegramNotifySignOut, "true") == "true";
    }

    public static bool IsTelegramNotifyAdminLogonEnabled()
    {
        return Get(KeyTelegramNotifyAdminLogon, "true") == "true";
    }

    public static List<string> GetPromptResponsePresets()
    {
        var raw = Get(KeyPromptResponsePresets, DefaultPromptResponsePresets);
        return raw.Split(new[] { '\r', '\n' }, StringSplitOptions.RemoveEmptyEntries)
                  .Select(s => s.Trim())
                  .Where(s => !string.IsNullOrEmpty(s))
                  .ToList();
    }

    public static void Set(string key, string value)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = """
            INSERT INTO app_settings (key, value)
            VALUES (@key, @value)
            ON CONFLICT(key) DO UPDATE SET value = @value
            """;
        cmd.Parameters.AddWithValue("@key", key);
        cmd.Parameters.AddWithValue("@value", value ?? string.Empty);
        cmd.ExecuteNonQuery();
    }

    public static Dictionary<string, string> GetAll()
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = "SELECT key, value FROM app_settings";

        var dict = new Dictionary<string, string>();
        using var reader = cmd.ExecuteReader();
        while (reader.Read())
        {
            dict[reader.GetString(0)] = reader.GetString(1);
        }
        return dict;
    }

    /// <summary>The built-in child messages of one language, keyed by the KeyMsg* constants.</summary>
    public static IReadOnlyDictionary<string, string> DefaultMessages(string lang) =>
        string.Equals(lang, "en", StringComparison.OrdinalIgnoreCase)
            ? new Dictionary<string, string>
            {
                [KeyMsgLimitWarn] = "You have {minutes} minutes of daily screen time remaining. Please save your work.",
                [KeyMsgCurfewWarn] = "Allowed usage time ends at {curfew_end} ({minutes} minutes remaining). Please save your work.",
                [KeyMsgLimitReached] = "Your daily screen time limit has been reached. Your session will close now.",
                [KeyMsgCurfewReached] = "Allowed usage time has ended (curfew). Your session will close now.",
                [KeyMsgLoginDeniedLimit] = "Sign-in denied: Daily screen time limit has already been reached.",
                [KeyMsgLoginDeniedCurfew] = "Sign-in denied: Outside allowed schedule hours.",
                [KeyMsgRemoteLock] = "Time for a break. Computer will be locked by administrator shortly.",
                [KeyMsgBonusGranted] = "Administrator has granted you +{minutes} minutes of screen time!"
            }
            : new Dictionary<string, string>
            {
                [KeyMsgLimitWarn] = "Sisa waktu layar harian Anda tinggal {minutes} menit lagi. Harap simpan semua pekerjaan Anda.",
                [KeyMsgCurfewWarn] = "Waktu penggunaan yang diizinkan akan berakhir pada pukul {curfew_end} ({minutes} menit lagi). Harap simpan pekerjaan Anda.",
                [KeyMsgLimitReached] = "Batas waktu layar harian Anda telah habis. Sesi Anda akan ditutup sekarang.",
                [KeyMsgCurfewReached] = "Waktu penggunaan yang diizinkan telah berakhir (jam malam). Sesi Anda akan ditutup sekarang.",
                [KeyMsgLoginDeniedLimit] = "Login ditolak: Batas waktu layar harian telah tercapai.",
                [KeyMsgLoginDeniedCurfew] = "Login ditolak: Di luar jadwal jam yang diizinkan.",
                [KeyMsgRemoteLock] = "Waktunya istirahat. Komputer akan segera dikunci oleh administrator.",
                [KeyMsgBonusGranted] = "Administrator telah menambahkan +{minutes} menit waktu layar untuk Anda!"
            };

    public static void ApplyLanguagePreset(string lang)
    {
        var preset = lang.Equals("en", StringComparison.OrdinalIgnoreCase) ? "en" : "id";
        Set(KeyLanguagePreset, preset);
        foreach (var (key, text) in DefaultMessages(preset)) Set(key, text);
    }

    public static string GetMessage(string key, Dictionary<string, string>? placeholders = null)
    {
        var msg = Get(key);
        // A blank message falls back to its own default; nothing is written, so the other seven stay.
        if (string.IsNullOrWhiteSpace(msg))
            msg = DefaultMessages(Get(KeyLanguagePreset, "id")).GetValueOrDefault(key, "");

        if (placeholders != null && !string.IsNullOrWhiteSpace(msg))
        {
            foreach (var (k, v) in placeholders)
            {
                msg = msg.Replace($"{{{k}}}", v);
            }
        }

        return msg ?? string.Empty;
}
    }
