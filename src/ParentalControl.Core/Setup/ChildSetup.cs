using ParentalControl.Core.Data;
using ParentalControl.Core.Models;

namespace ParentalControl.Core.Setup;

public static class ChildSetup
{
    /// <summary>
    /// Marks the account as a child. A null schedule keeps what exists and writes the default only when
    /// there is no limit yet. Day schedules and exceptions are never removed here.
    /// </summary>
    public static void Add(int userId, SetupSchedule? schedule)
    {
        UserRepository.SetRestricted(userId, true);

        var write = schedule ?? (LimitRepository.GetByUserId(userId) == null ? SetupSchedule.Default : null);
        if (write == null) return;

        LimitRepository.Upsert(new LimitConfig
        {
            UserId = userId,
            DailyMinutes = write.DailyMinutes,
            ScheduleStart = write.Start,
            ScheduleEnd = write.End
        });

        if (!write.LongWeekend) return;
        foreach (var day in new[] { DayOfWeek.Saturday, DayOfWeek.Sunday })
        {
            ScheduleRepository.SaveDaySchedule(new DaySchedule
            {
                UserId = userId,
                DayOfWeek = day,
                DailyMinutes = 240,
                ScheduleStart = new TimeOnly(8, 0),
                ScheduleEnd = new TimeOnly(22, 0)
            });
        }
    }

    /// <summary>Removes the limit and weekly schedule and unmarks the account. Exceptions stay.</summary>
    public static void Remove(int userId)
    {
        LimitRepository.Delete(userId);
        ScheduleRepository.DeleteForUser(userId);
        UserRepository.SetRestricted(userId, false);
    }
}
