using System.Globalization;
using System.Text.Json;
using ParentalControl.Core.Data;

namespace ParentalControl.Core.Models;

/// <summary>Validation of the settings the web admin can change.</summary>
public static class SettingsInput
{
    /// <summary>Comma-separated whole minutes 1-1440; stored distinct and descending. Blank means "no warnings".</summary>
    public static bool TryNormalizeAlertIntervals(string? raw, out string normalized)
    {
        normalized = "";
        if (string.IsNullOrWhiteSpace(raw)) return true;

        var minutes = new SortedSet<int>();
        foreach (var part in raw.Split(',', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries))
        {
            if (!int.TryParse(part, NumberStyles.None, CultureInfo.InvariantCulture, out var value) || value is < 1 or > 1440)
                return false;
            minutes.Add(value);
        }

        normalized = string.Join(",", minutes.Reverse());
        return true;
    }

    public static bool IsValidMaxDailyRequests(int value) => value is >= 0 and <= 100;

    public static bool IsValidLanguagePreset(string? value) => value is "id" or "en";

    public const int MaxMessageLength = 500;

    /// <summary>The child messages: API name to settings key, in the order the editor lists them.</summary>
    public static IReadOnlyDictionary<string, string> MessageNames { get; } = new Dictionary<string, string>
    {
        ["limitWarn"] = SettingsRepository.KeyMsgLimitWarn,
        ["curfewWarn"] = SettingsRepository.KeyMsgCurfewWarn,
        ["limitReached"] = SettingsRepository.KeyMsgLimitReached,
        ["curfewReached"] = SettingsRepository.KeyMsgCurfewReached,
        ["loginDeniedLimit"] = SettingsRepository.KeyMsgLoginDeniedLimit,
        ["loginDeniedCurfew"] = SettingsRepository.KeyMsgLoginDeniedCurfew,
        ["remoteLock"] = SettingsRepository.KeyMsgRemoteLock,
        ["bonusGranted"] = SettingsRepository.KeyMsgBonusGranted
    };

    /// <summary>
    /// Saves the settings present in <paramref name="root"/>; each one is optional. Every supplied value is
    /// checked before any is written, so a rejected payload changes nothing.
    /// </summary>
    public static bool TryApply(JsonElement root, out string error)
    {
        error = "";
        if (root.ValueKind != JsonValueKind.Object)
        {
            error = "Invalid payload";
            return false;
        }

        var writes = new List<(string Key, string Value)>();
        string? language = null;

        foreach (var (name, key) in new[]
        {
            ("telegramNotifySignIn", SettingsRepository.KeyTelegramNotifySignIn),
            ("telegramNotifySignOut", SettingsRepository.KeyTelegramNotifySignOut),
            ("telegramNotifyAdminLogon", SettingsRepository.KeyTelegramNotifyAdminLogon),
            ("chatEnabled", "chat_enabled")
        })
        {
            if (!root.TryGetProperty(name, out var flag)) continue;
            if (flag.ValueKind is not (JsonValueKind.True or JsonValueKind.False))
            {
                error = $"{name} must be true or false.";
                return false;
            }
            writes.Add((key, flag.GetBoolean() ? "true" : "false"));
        }

        if (root.TryGetProperty("adminName", out var adminEl))
        {
            if (adminEl.ValueKind != JsonValueKind.String || !TryCleanAdminName(adminEl.GetString(), out var adminName))
            {
                error = "adminName must be 1-40 characters without control characters.";
                return false;
            }
            writes.Add((SettingsRepository.KeyAdminDisplayName, adminName));
        }

        if (root.TryGetProperty("promptResponsePresets", out var presets))
        {
            if (presets.ValueKind is not (JsonValueKind.String or JsonValueKind.Null))
            {
                error = "promptResponsePresets must be text.";
                return false;
            }
            writes.Add((SettingsRepository.KeyPromptResponsePresets, presets.GetString() ?? SettingsRepository.DefaultPromptResponsePresets));
        }

        if (root.TryGetProperty("alertIntervals", out var intervals))
        {
            if (intervals.ValueKind != JsonValueKind.String || !TryNormalizeAlertIntervals(intervals.GetString(), out var normalized))
            {
                error = "alertIntervals must be minutes from 1 to 1440, separated by commas.";
                return false;
            }
            writes.Add((SettingsRepository.KeyAlertIntervals, normalized));
        }

        if (root.TryGetProperty("maxDailyRequests", out var max))
        {
            if (max.ValueKind != JsonValueKind.Number || !max.TryGetInt32(out var value) || !IsValidMaxDailyRequests(value))
            {
                error = "maxDailyRequests must be a whole number from 0 to 100.";
                return false;
            }
            writes.Add((SettingsRepository.KeyMaxDailyRequests, value.ToString(CultureInfo.InvariantCulture)));
        }

        if (root.TryGetProperty("turnWrapUpMinutes", out var wrapUp))
        {
            if (wrapUp.ValueKind != JsonValueKind.Number || !wrapUp.TryGetInt32(out var value) || value is < 1 or > 60)
            {
                error = "turnWrapUpMinutes must be a whole number from 1 to 60.";
                return false;
            }
            writes.Add((SettingsRepository.KeyTurnWrapUpMinutes, value.ToString(CultureInfo.InvariantCulture)));
        }

        if (root.TryGetProperty("languagePreset", out var lang))
        {
            language = lang.ValueKind == JsonValueKind.String ? lang.GetString() : null;
            if (!IsValidLanguagePreset(language))
            {
                error = "languagePreset must be \"id\" or \"en\".";
                return false;
            }
        }

        var messageWrites = new List<(string Key, string Value)>();
        if (root.TryGetProperty("messages", out var messages))
        {
            if (messages.ValueKind != JsonValueKind.Object)
            {
                error = "messages must be an object.";
                return false;
            }
            foreach (var message in messages.EnumerateObject())
            {
                var text = message.Value.ValueKind == JsonValueKind.String ? message.Value.GetString()!.Trim() : null;
                if (!MessageNames.TryGetValue(message.Name, out var key) || text == null || text.Length > MaxMessageLength)
                {
                    error = $"Each message must be a known name with text of at most {MaxMessageLength} characters.";
                    return false;
                }
                messageWrites.Add((key, text));
            }
        }

        if (root.TryGetProperty("linkFreeMinutes", out var linkFree))
        {
            if (linkFree.ValueKind != JsonValueKind.Number || !linkFree.TryGetInt32(out var value) || value is < 1 or > 240)
            {
                error = "linkFreeMinutes must be a whole number from 1 to 240.";
                return false;
            }
            writes.Add((SettingsRepository.KeyLinkFreeMinutes, value.ToString(CultureInfo.InvariantCulture)));
        }

        if (root.TryGetProperty("linkCoverIdleMinutes", out var linkIdle))
        {
            if (linkIdle.ValueKind != JsonValueKind.Number || !linkIdle.TryGetInt32(out var value) || value is < 1 or > 60)
            {
                error = "linkCoverIdleMinutes must be a whole number from 1 to 60.";
                return false;
            }
            writes.Add((SettingsRepository.KeyLinkCoverIdleMinutes, value.ToString(CultureInfo.InvariantCulture)));
        }

        if (root.TryGetProperty("vpsAlertMinutes", out var vpsAlert))
        {
            if (vpsAlert.ValueKind != JsonValueKind.Number || !vpsAlert.TryGetInt32(out var value) || value is < 0 or > 120)
            {
                error = "vpsAlertMinutes must be a whole number from 0 to 120.";
                return false;
            }
            writes.Add(("vps_alert_minutes", value.ToString(CultureInfo.InvariantCulture)));
        }

        if (root.TryGetProperty("linkModes", out var linkModes))
        {
            if (linkModes.ValueKind != JsonValueKind.Object)
            {
                error = "linkModes must be an object.";
                return false;
            }
            foreach (var entry in linkModes.EnumerateObject())
            {
                var mode = entry.Value.ValueKind == JsonValueKind.String ? entry.Value.GetString()?.Trim().ToLowerInvariant() : null;
                if (string.IsNullOrWhiteSpace(entry.Name) || mode is not ("required" or "remind" or "off"))
                {
                    error = "Each linkMode must be \"required\", \"remind\", or \"off\".";
                    return false;
                }
                writes.Add((SettingsRepository.KeyLinkModePrefix + entry.Name, mode));
            }
        }

        if (root.TryGetProperty("dayoffTemplate", out var dayoff))
        {
            if (dayoff.ValueKind != JsonValueKind.Object
                || !dayoff.TryGetProperty("minutes", out var mEl) || mEl.ValueKind != JsonValueKind.Number || !mEl.TryGetInt32(out var mins) || mins is < 1 or > 1440
                || !dayoff.TryGetProperty("start", out var sEl) || sEl.ValueKind != JsonValueKind.String || !TimeOnly.TryParseExact(sEl.GetString(), "HH:mm", CultureInfo.InvariantCulture, DateTimeStyles.None, out var start)
                || !dayoff.TryGetProperty("end", out var eEl) || eEl.ValueKind != JsonValueKind.String || !TimeOnly.TryParseExact(eEl.GetString(), "HH:mm", CultureInfo.InvariantCulture, DateTimeStyles.None, out var end)
                || start >= end)
            {
                error = "dayoffTemplate must have minutes (1-1440) and start < end (HH:mm).";
                return false;
            }
            writes.Add(("dayoff_template", $"{mins.ToString(CultureInfo.InvariantCulture)},{start:HH:mm},{end:HH:mm}"));
        }

        foreach (var (key, value) in writes) SettingsRepository.Set(key, value);

        // Applying a preset rewrites the child message templates, so only do it when the language really changes.
        if (language != null && language != SettingsRepository.Get(SettingsRepository.KeyLanguagePreset, "id"))
            SettingsRepository.ApplyLanguagePreset(language);

        // After the preset, so a message sent together with a language change is kept.
        foreach (var (key, value) in messageWrites) SettingsRepository.Set(key, value);

        return true;
    }

    /// <summary>The admin's display name: trimmed, 1 to 40 characters, no control characters.</summary>
    public static bool TryCleanAdminName(string? raw, out string clean)
    {
        clean = (raw ?? "").Trim();
        return clean.Length is >= 1 and <= 40 && !clean.Any(char.IsControl);
    }

    public static int GetVpsAlertMinutes() =>
        int.TryParse(SettingsRepository.Get("vps_alert_minutes", "5"), NumberStyles.None, CultureInfo.InvariantCulture, out var v)
            ? Math.Clamp(v, 0, 120)
            : 5;

    public static (int Minutes, string Start, string End) GetDayoffTemplate()
    {
        var raw = SettingsRepository.Get("dayoff_template", "480,07:00,22:00");
        var parts = raw.Split(',', StringSplitOptions.TrimEntries);
        if (parts.Length == 3
            && int.TryParse(parts[0], NumberStyles.None, CultureInfo.InvariantCulture, out var mins) && mins is >= 1 and <= 1440
            && TimeOnly.TryParseExact(parts[1], "HH:mm", CultureInfo.InvariantCulture, DateTimeStyles.None, out var start)
            && TimeOnly.TryParseExact(parts[2], "HH:mm", CultureInfo.InvariantCulture, DateTimeStyles.None, out var end)
            && start < end)
        {
            return (mins, start.ToString("HH:mm", CultureInfo.InvariantCulture), end.ToString("HH:mm", CultureInfo.InvariantCulture));
        }
        return (480, "07:00", "22:00");
    }
}
