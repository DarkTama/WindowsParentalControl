using System.Text.Json;
using ParentalControl.Core.Data;

namespace ParentalControl.Core.Setup;

public static class TelegramSetup
{
    /// <summary>Finds the sender of the newest message in a getUpdates reply.</summary>
    public static bool TryParseChat(string getUpdatesJson, out string id, out string name)
    {
        id = name = "";
        try
        {
            using var doc = JsonDocument.Parse(getUpdatesJson);
            foreach (var update in doc.RootElement.GetProperty("result").EnumerateArray().Reverse())
            {
                if (!update.TryGetProperty("message", out var message) || !message.TryGetProperty("from", out var from)) continue;

                id = from.GetProperty("id").GetInt64().ToString();
                if (from.TryGetProperty("username", out var user) || from.TryGetProperty("first_name", out user))
                    name = user.GetString() ?? "";
                return true;
            }
        }
        // Not JSON, or not the shape Telegram documents.
        catch (Exception ex) when (ex is JsonException or InvalidOperationException or KeyNotFoundException or FormatException)
        {
            id = name = "";
        }
        return false;
    }

    /// <returns>Null when a test message can be sent, else the string key that says why not.</returns>
    public static string? TestInputError(string token, string chatId)
    {
        if (string.IsNullOrWhiteSpace(token) || string.IsNullOrWhiteSpace(chatId)) return "admin.telegram.need_both";
        return long.TryParse(chatId.Trim(), out _) ? null : "admin.telegram.numeric";
    }

    public static void Save(string token, string chatId)
    {
        SettingsRepository.Set(SettingsRepository.KeyTelegramBotToken, token.Trim());
        SettingsRepository.Set(SettingsRepository.KeyTelegramChatId, chatId.Trim());
    }
}
