using ParentalControl.Core.Data;

namespace ParentalControl.Core.Models;

public sealed record BonusGrantResult(int TotalBonusMinutes, TimeOnly? ScheduleEndExtendedTo, int TakenMinutes = 0)
{
    /// <summary>" (boleh sampai HH:mm)" when the window end moved, else empty. For confirmation messages.</summary>
    public string UntilText => ScheduleEndExtendedTo is { } e
        ? $" (boleh sampai {e.ToString("HH:mm", System.Globalization.CultureInfo.InvariantCulture)})"
        : "";
}

/// <summary>
/// Granting or taking time. "+N" gives the user N minutes more than they had left: what they had left ends
/// at the earlier of the window end and the moment the allowance runs out (or now, when the window already
/// ended); that moment moves N minutes later. The allowance grows by N, and if the new moment is past the
/// window end, today's window end moves to it (rounded up to the minute, at most 23:59, that day only).
/// "-N" lowers the bonus (never below nothing left) and pulls a previous extension back, never earlier than
/// the configured end. A stored deduction deeper than today's limit (the limit shrank after it was made)
/// counts as "nothing left", so the next "+N" still gives N minutes. Ported from ituzlukov/WindowsParentalControl (MIT).
/// </summary>
public static class BonusGrant
{
    private const double LastMinute = 23 * 60 + 59;

    /// <param name="effective">Today's limit including any extension.</param>
    /// <param name="baseEnd">Today's configured window end, without extension.</param>
    /// <param name="deltaMinutes">Positive grants, negative takes.</param>
    public static BonusGrantResult Compute(LimitConfig effective, TimeOnly baseEnd, int minutesUsed, int bonusMinutes, int deltaMinutes, TimeOnly now)
    {
        var end = Minutes(effective.ScheduleEnd);
        TimeOnly? currentExt = effective.ScheduleEnd > baseEnd ? effective.ScheduleEnd : null;

        var floor = minutesUsed - effective.DailyMinutes; // bonus at which nothing is left

        if (deltaMinutes < 0)
        {
            var take = -deltaMinutes;
            bonusMinutes = Math.Max(bonusMinutes, -effective.DailyMinutes); // total never below 0
            var newBonus = Math.Min(bonusMinutes, Math.Max(bonusMinutes - take, floor));
            TimeOnly? newExt = null;
            if (currentExt is { } ext)
            {
                var pulled = Minutes(ext) - take;
                if (pulled > Minutes(baseEnd)) newExt = FromMinutes(pulled);
            }
            return new BonusGrantResult(newBonus, newExt);
        }

        bonusMinutes = Math.Max(bonusMinutes, floor);
        var nowM = Minutes(now);
        var total = bonusMinutes + deltaMinutes;
        if (now < effective.ScheduleStart) return new BonusGrantResult(total, currentExt);

        var remaining = Math.Max(0, effective.DailyMinutes + bonusMinutes - minutesUsed);
        var stopAt = nowM >= end ? nowM : Math.Min(end, nowM + remaining);
        var newStop = stopAt + deltaMinutes;
        if (newStop <= end) return new BonusGrantResult(total, currentExt);

        return new BonusGrantResult(total, FromMinutes(Math.Min(Math.Ceiling(newStop), LastMinute)));
    }

    public static BonusGrantResult Grant(int userId, int minutes, DateTime now) => Apply(userId, minutes, now);

    /// <param name="minutes">Minutes to take away, positive.</param>
    public static BonusGrantResult Take(int userId, int minutes, DateTime now) => Apply(userId, -minutes, now);

    private static BonusGrantResult Apply(int userId, int delta, DateTime now)
    {
        var date = DateOnly.FromDateTime(now);
        var usage = UsageRepository.GetUsage(userId, date);
        var used = usage?.MinutesUsed ?? 0;
        var bonus = usage?.BonusMinutes ?? 0;

        var effective = ScheduleRepository.GetEffectiveLimit(userId, date.DayOfWeek, date);
        var baseLimit = ScheduleRepository.GetEffectiveLimit(userId, date.DayOfWeek, date, applyExtension: false);

        BonusGrantResult result;
        if (effective == null || baseLimit == null)
        {
            // No limit, so no allowance to take from: never store a debt.
            var newBonus = Math.Max(0, Math.Max(0, bonus) + delta);
            var takenNoLimit = delta < 0 ? Math.Max(0, bonus) - newBonus : 0;
            result = new BonusGrantResult(newBonus, usage?.ScheduleEndExtended, takenNoLimit);
        }
        else
        {
            var computed = Compute(effective, baseLimit.ScheduleEnd, used, bonus, delta, TimeOnly.FromDateTime(now));
            // Taken = today's allowance before minus after, so a take that finds nothing left reports 0.
            var taken = delta < 0
                ? Allowance(effective.DailyMinutes, bonus) - Allowance(effective.DailyMinutes, computed.TotalBonusMinutes)
                : 0;
            result = computed with { TakenMinutes = Math.Max(0, taken) };
        }

        UsageRepository.SetBonusAndExtension(userId, date, result.TotalBonusMinutes, result.ScheduleEndExtendedTo);
        return result;
    }

    private static int Allowance(int dailyMinutes, int bonusMinutes) =>
        ChildStatus.Total(dailyMinutes, new UsageRecord { BonusMinutes = bonusMinutes });

    private static double Minutes(TimeOnly t) => t.ToTimeSpan().TotalMinutes;
    private static TimeOnly FromMinutes(double m) => TimeOnly.FromTimeSpan(TimeSpan.FromMinutes(m));
}
