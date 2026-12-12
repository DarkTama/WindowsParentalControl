using ParentalControl.Core.Links;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;

namespace ParentalControl.Core.Turns;

/// <summary>Whether a child can use the PC now, and when today's window opened.</summary>
public sealed record Slot(bool CanUse, TimeOnly Start);

public static class TurnRules
{
    public static Slot SlotFor(LimitConfig? limit, UsageRecord? usage, TimeOnly now, User? user = null)
    {
        if (limit == null) return new Slot(true, TimeOnly.MinValue);
        // The same window edges as the curfew check in the service.
        var open = now >= limit.ScheduleStart && now < limit.ScheduleEnd;
        return new Slot(open && (user == null ? ChildStatus.Compute(limit, usage) : ChildAllowance.Compute(user, limit, usage).Status).RemainingMinutes > 0, limit.ScheduleStart);
    }

    public static Slot SlotNow(int userId, DateTime now)
    {
        var date = DateOnly.FromDateTime(now);
        return SlotFor(
            ScheduleRepository.GetEffectiveLimit(userId, date.DayOfWeek, date),
            UsageRepository.GetUsage(userId, date),
            TimeOnly.FromDateTime(now),
            UserRepository.GetById(userId));
    }

    /// <summary>The later-starting window owns an overlap; on a tie the holder keeps the choice.</summary>
    public static bool IsRequesterSlot(Slot requester, Slot holder) =>
        requester.CanUse && (!holder.CanUse || requester.Start > holder.Start);
}
