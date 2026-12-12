using ParentalControl.Core.Models;

namespace ParentalControl.Core.Links;

/// <summary>
/// A child's allowance with the phone-link cap applied: <c>min(ChildStatus.Total, free)</c> while capped. A bonus raises the real
/// total but the cap still wins until the phone is linked. The admin dashboard keeps <see cref="ChildStatus"/> and shows a flag.
/// </summary>
public static class ChildAllowance
{
    public static (int Total, bool Capped) Total(User user, int dailyMinutes, UsageRecord? usage, LinkGateResult gate)
    {
        var real = ChildStatus.Total(dailyMinutes, usage);
        return gate.IsCapped ? (Math.Min(real, gate.FreeMinutes), true) : (real, false);
    }

    public static (ChildStatus Status, bool Capped) Compute(User user, LimitConfig? limit, UsageRecord? usage, LinkGateResult gate)
    {
        if (limit == null) return (ChildStatus.Compute(null, usage), false);
        var (total, capped) = Total(user, limit.DailyMinutes, usage, gate);
        var used = usage?.MinutesUsed ?? 0;
        return (new ChildStatus(true, Math.Max(0, total - used), used, total), capped);
    }

    // Call-site forms: the gate comes from this PC's runtime state.
    public static (int Total, bool Capped) Total(User user, int dailyMinutes, UsageRecord? usage) =>
        Total(user, dailyMinutes, usage, LinkRuntime.Gate(user, usage?.MinutesUsed ?? 0));

    public static (ChildStatus Status, bool Capped) Compute(User user, LimitConfig? limit, UsageRecord? usage) =>
        Compute(user, limit, usage, LinkRuntime.Gate(user, usage?.MinutesUsed ?? 0));
}
