namespace ParentalControl.Core.Models;

/// <summary>A child's screen time for one day. Without a configured limit nothing is "remaining".</summary>
public sealed record ChildStatus(bool HasLimit, int RemainingMinutes, int UsedMinutes, int TotalAllowed)
{
    public static ChildStatus Compute(LimitConfig? limit, UsageRecord? usage)
    {
        var used = usage?.MinutesUsed ?? 0;
        if (limit == null) return new ChildStatus(false, 0, used, 0);

        var total = Total(limit.DailyMinutes, usage);
        return new ChildStatus(true, Math.Max(0, total - used), used, total);
    }

    /// <summary>
    /// Today's allowance, never below 0. The stored bonus can be a larger deduction than today's limit:
    /// time taken under a longer limit (an exception since deleted) stays in the row. Always read it here.
    /// </summary>
    public static int Total(int dailyMinutes, UsageRecord? usage) =>
        Math.Max(0, dailyMinutes + (usage?.BonusMinutes ?? 0));

    /// <summary>With several sessions for one child, the unlocked one is the one in use.</summary>
    public static T? PickSession<T>(IEnumerable<T> sessions, Func<T, bool> isLocked) where T : class =>
        sessions.OrderBy(isLocked).FirstOrDefault();
}
