namespace ParentalControl.Core.Models;

/// <summary>
/// A child's standard schedule as the schedule editor shows it. Without a configured limit the values
/// are only the editor's starting point (HasLimit false) until the parent saves them.
/// </summary>
public sealed record BaseSchedule(bool HasLimit, int DailyMinutes, string Start, string End)
{
    public static BaseSchedule From(LimitConfig? limit) => limit == null
        ? new BaseSchedule(false, 120, "08:00", "22:00")
        : new BaseSchedule(true, limit.DailyMinutes, limit.ScheduleStart.ToString("HH:mm"), limit.ScheduleEnd.ToString("HH:mm"));
}
