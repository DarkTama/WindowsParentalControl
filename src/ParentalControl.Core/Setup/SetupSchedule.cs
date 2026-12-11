namespace ParentalControl.Core.Setup;

public enum ScheduleError { None, Minutes, Time, Window }

/// <summary>The base schedule the wizard writes for a child. Preset numbers match the web schedule editor.</summary>
public sealed record SetupSchedule(int DailyMinutes, TimeOnly Start, TimeOnly End, bool LongWeekend = false)
{
    public static SetupSchedule Default { get; } = new(120, new TimeOnly(8, 0), new TimeOnly(22, 0));

    public static SetupSchedule Preset(string id) => id switch
    {
        "school" => new(90, new TimeOnly(15, 0), new TimeOnly(20, 0)),
        "weekend" => new(90, new TimeOnly(15, 0), new TimeOnly(20, 0), LongWeekend: true),
        "holiday" => new(240, new TimeOnly(8, 0), new TimeOnly(22, 0)),
        _ => Default
    };

    /// <summary>On an error <paramref name="schedule"/> is <see cref="Default"/> and must not be saved.</summary>
    public static ScheduleError TryParse(string minutes, string start, string end, bool longWeekend, out SetupSchedule schedule)
    {
        schedule = Default;
        if (!int.TryParse(minutes, out var daily) || daily is < 1 or > 1440) return ScheduleError.Minutes;
        if (!TimeInput.TryParse(start, out var from) || !TimeInput.TryParse(end, out var until)) return ScheduleError.Time;
        if (from >= until) return ScheduleError.Window;

        schedule = new(daily, from, until, longWeekend);
        return ScheduleError.None;
    }
}
