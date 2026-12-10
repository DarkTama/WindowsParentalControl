using System.Buffers.Binary;
using System.Diagnostics;
using System.Security.Cryptography;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Security;
using ParentalControl.Core.Setup;

namespace ParentalControl.Tests.Phase2c;

internal static class SetupChecks
{
    public static void Run()
    {
        Debug.Assert(SetupState.NeedsWizard(0, true, "ABC") && SetupState.NeedsWizard(1, false, "ABC") && SetupState.NeedsWizard(1, true, " ") && !SetupState.NeedsWizard(1, true, "ABC"), "First run rule");
        Debug.Assert(SetupSchedule.TryParse("120", "0800", "17:00", false, out var ok) == ScheduleError.None && ok.End == new TimeOnly(17, 0), "Parses");
        Debug.Assert(SetupSchedule.TryParse("0", "0800", "1700", false, out _) == ScheduleError.Minutes && SetupSchedule.TryParse("", "0800", "1700", false, out _) == ScheduleError.Minutes, "Minutes");
        Debug.Assert(SetupSchedule.TryParse("60", "25:00", "1700", false, out _) == ScheduleError.Time && SetupSchedule.TryParse("60", "1700", "1700", false, out _) == ScheduleError.Window, "Times");

        var kid = UserRepository.Upsert("S-1-5-21-2c-1", "SetupKid", false);
        ChildSetup.Add(kid.Id, null);
        Debug.Assert(UserRepository.GetById(kid.Id)!.IsRestricted && LimitRepository.GetByUserId(kid.Id)!.DailyMinutes == 120, "Default limit for a new child");
        ChildSetup.Add(kid.Id, SetupSchedule.Preset("weekend"));
        Debug.Assert(LimitRepository.GetByUserId(kid.Id)!.DailyMinutes == 90 && ScheduleRepository.GetWeeklySchedule(kid.Id).Count() == 2, "Longer weekends");
        var holiday = DateOnly.FromDateTime(DateTime.Now).AddDays(3);
        ScheduleExceptionRepository.Upsert(new ScheduleException { UserId = kid.Id, ExceptionDate = holiday, DailyMinutes = 300, ScheduleStart = new(7, 0), ScheduleEnd = new(23, 0), CreatedAt = DateTime.Now });
        ChildSetup.Add(kid.Id, null);
        Debug.Assert(LimitRepository.GetByUserId(kid.Id)!.DailyMinutes == 90 && ScheduleRepository.GetWeeklySchedule(kid.Id).Count() == 2, "Re-running setup keeps the schedule");
        Debug.Assert(ScheduleExceptionRepository.GetForDate(kid.Id, holiday) is { DailyMinutes: 300 }, "Re-running setup keeps exceptions");
        UserSync.Apply([new WindowsAccount(kid.Sid, "SetupKidRenamed", false)]);
        Debug.Assert(UserRepository.GetBySid(kid.Sid) is { IsRestricted: true, Username: "SetupKidRenamed" }, "Sync keeps the flag");
        ChildSetup.Remove(kid.Id);
        Debug.Assert(!UserRepository.GetById(kid.Id)!.IsRestricted && LimitRepository.GetByUserId(kid.Id) == null && !ScheduleRepository.GetWeeklySchedule(kid.Id).Any(), "Unmark");
        Debug.Assert(ScheduleExceptionRepository.GetForDate(kid.Id, holiday) != null, "Unmark keeps exceptions");
        UserSync.Apply([new WindowsAccount(kid.Sid, "SetupKidRenamed", true)]);
        Debug.Assert(UserRepository.GetBySid(kid.Sid) == null, "A promoted account is removed");

        SettingsRepository.Set(SettingsRepository.KeyTotpSecret, "OLDSECRET");
        SettingsRepository.Set(SettingsRepository.KeyTotpEnabled, "false");
        Debug.Assert(!TotpSetup.TryEnable(TotpService.GenerateSecret(), "12345") && SettingsRepository.Get(SettingsRepository.KeyTotpSecret) == "OLDSECRET"
            && SettingsRepository.Get(SettingsRepository.KeyTotpEnabled) == "false", "Wrong code changes nothing");

        // 32 x 'A' is a key of twenty zero bytes, so the current code can be computed here.
        var zeroKey = new string('A', 32);
        Debug.Assert(TotpSetup.TryEnable(zeroKey, CurrentCode(new byte[20])) && SettingsRepository.Get(SettingsRepository.KeyTotpSecret) == zeroKey
            && SettingsRepository.Get(SettingsRepository.KeyTotpEnabled) == "true", "Right code turns it on");
        var child = UserRepository.Upsert("S-1-5-21-2c-2", "StateKid", true);
        Debug.Assert(!SetupState.NeedsWizard(), "Configured install opens the status page");
        TotpSetup.Disable();
        Debug.Assert(SetupState.NeedsWizard() && SettingsRepository.Get(SettingsRepository.KeyTotpEnabled) == "false"
            && SettingsRepository.Get(SettingsRepository.KeyTotpSecret) == zeroKey, "Turning off keeps the key");
        UserRepository.DeleteBySid(child.Sid);

        Debug.Assert(TelegramSetup.TryParseChat("""{"result":[{"message":{"from":{"id":5,"first_name":"A"}}},{"edited_message":{}}]}""", out var chatId, out var chatName) && chatId == "5" && chatName == "A", "Chat found");
        Debug.Assert(!TelegramSetup.TryParseChat("""{"result":[]}""", out _, out _) && !TelegramSetup.TryParseChat("nope", out _, out _), "No chat");
        Debug.Assert(!TelegramSetup.TryParseChat("""{"result":{}}""", out _, out _) && !TelegramSetup.TryParseChat("""{"result":[5]}""", out _, out _) && !TelegramSetup.TryParseChat("[]", out _, out _), "Wrong shape");
        Debug.Assert(TelegramSetup.TestInputError("t", "") == "admin.telegram.need_both" && TelegramSetup.TestInputError("t", "@me") == "admin.telegram.numeric" && TelegramSetup.TestInputError("t", "-100") == null, "Test input");

        var token = SettingsRepository.Get(SettingsRepository.KeyTelegramBotToken);
        var chat = SettingsRepository.Get(SettingsRepository.KeyTelegramChatId);
        TelegramSetup.Save("  123:abc  ", " -100 ");
        Debug.Assert(SettingsRepository.Get(SettingsRepository.KeyTelegramBotToken) == "123:abc" && SettingsRepository.Get(SettingsRepository.KeyTelegramChatId) == "-100", "Saved trimmed");
        TelegramSetup.Save(token, chat);
        Console.WriteLine("✅ Setup Rules Passed.");
    }

    private static string CurrentCode(byte[] key)
    {
        var step = new byte[8];
        BinaryPrimitives.WriteInt64BigEndian(step, DateTimeOffset.UtcNow.ToUnixTimeSeconds() / 30);
        var hash = HMACSHA1.HashData(key, step);
        var number = BinaryPrimitives.ReadInt32BigEndian(hash.AsSpan(hash[^1] & 0x0F)) & 0x7FFFFFFF;
        return (number % 1_000_000).ToString("D6");
    }
}
