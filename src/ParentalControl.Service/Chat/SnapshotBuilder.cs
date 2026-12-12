using System.Globalization;
using ParentalControl.Core.Data;
using ParentalControl.Core.Links;
using ParentalControl.Core.Models;

namespace ParentalControl.Service.Chat;

/// <summary>One day of a child's schedule, as the chat shows it.</summary>
public sealed record SnapshotDay(string Date, int Minutes, string Start, string End, bool IsException);

public sealed record SnapshotChild(
    string Sid, string Name, int RemainingMin, int UsedMin, int TotalMin, SnapshotDay Today, List<SnapshotDay> Week,
    bool Active, bool Locked, string LinkMode, bool Capped);

/// <summary>The <c>fam.snapshot</c> arguments (wire shape fixed by server/internal/family/testdata/rpc/fam.snapshot.json).</summary>
public sealed record FamSnapshot(List<SnapshotChild> Children, long AsOf);

/// <summary>Builds the PC state the VPS keeps for the chat: per child allowance, schedule for a week, signed in or locked.</summary>
public static class SnapshotBuilder
{
    public const int WeekDays = 7;

    public static FamSnapshot Build(IEnumerable<ActiveSession> sessions, DateTime now)
    {
        var list = sessions.ToList();
        var children = UserRepository.GetAll().Where(u => u.IsRestricted)
            .OrderBy(u => u.Sid, StringComparer.Ordinal)
            .Select(u => BuildChild(u, list.Where(s => s.UserSid == u.Sid).ToList(), now))
            .ToList();
        return new FamSnapshot(children, new DateTimeOffset(now.ToUniversalTime()).ToUnixTimeSeconds());
    }

    /// <summary>What changed-detection compares: the snapshot without its clock.</summary>
    public static string Key(FamSnapshot s) => System.Text.Json.JsonSerializer.Serialize(s with { AsOf = 0 }, ParentalControl.Core.Vps.VpsProtocol.Json);

    private static SnapshotChild BuildChild(User user, List<ActiveSession> sessions, DateTime now)
    {
        var today = DateOnly.FromDateTime(now);
        var limit = ScheduleRepository.GetEffectiveLimit(user.Id, today.DayOfWeek, today);
        var usage = UsageRepository.GetUsage(user.Id, today);
        var (status, capped) = ChildAllowance.Compute(user, limit, usage);

        var week = Enumerable.Range(0, WeekDays).Select(i => Day(user, today.AddDays(i))).ToList();
        var picked = ChildStatus.PickSession(sessions, s => s.IsLocked);
        return new SnapshotChild(user.Sid, user.Username, status.RemainingMinutes, status.UsedMinutes, status.TotalAllowed,
            week[0], week, picked != null, picked?.IsLocked ?? false,
            SettingsRepository.GetLinkMode(user.Sid).ToString().ToLowerInvariant(), capped);
    }

    private static SnapshotDay Day(User user, DateOnly date)
    {
        var limit = ScheduleRepository.GetEffectiveLimit(user.Id, date.DayOfWeek, date);
        var isException = ScheduleExceptionRepository.GetForDate(user.Id, date) != null;
        var key = date.ToString("yyyy-MM-dd", CultureInfo.InvariantCulture);
        return limit == null
            ? new SnapshotDay(key, 0, "", "", isException)
            : new SnapshotDay(key, limit.DailyMinutes, limit.ScheduleStart.ToString("HH:mm", CultureInfo.InvariantCulture),
                limit.ScheduleEnd.ToString("HH:mm", CultureInfo.InvariantCulture), isException);
    }
}
