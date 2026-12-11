using System.Diagnostics;
using ParentalControl.Core.Data;
using ParentalControl.Tests.Phase2c;

namespace ParentalControl.Tests.Phase3;

internal static class ExceptionChecks
{
    public static void Run()
    {
        var kid = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-7003", "HolidayKid", true);
        var today = DateOnly.FromDateTime(DateTime.Now);
        var end = new DateOnly(today.Year + 1, 1, 3);
        UsageRepository.SetBonusAndExtension(kid.Id, today, 30, new TimeOnly(23, 0));
        ScheduleExceptionRepository.UpsertRange(kid.Id, today, today.AddDays(1), 60, new TimeOnly(9, 0), new TimeOnly(10, 0));
        UsageRepository.SetBonusAndExtension(kid.Id, today, 30, new TimeOnly(23, 0));
        var written = ScheduleExceptionRepository.UpsertRange(kid.Id, today, end, 240, new TimeOnly(8, 0), new TimeOnly(22, 0));
        var all = ScheduleExceptionRepository.GetUpcomingForUser(kid.Id, today);
        Debug.Assert(written == end.DayNumber - today.DayNumber + 1 && all.Count == written && all.All(e => e.DailyMinutes == 240), "Replaced, one per day");
        Debug.Assert(UsageRepository.GetUsage(kid.Id, today)!.ScheduleEndExtended == null, "Old extension cleared");
        Debug.Assert(UsageRepository.GetUsage(kid.Id, today)!.BonusMinutes == 30, "Extra minutes kept");
        Debug.Assert(ScheduleExceptionRepository.DeleteRange(kid.Id, today, today.AddDays(1)) == 2, "Range delete");

        UsageRepository.SetBonusAndExtension(kid.Id, today, 0, new TimeOnly(23, 0));
        ScheduleExceptionRepository.UpsertRange(kid.Id, today.AddDays(1), today.AddDays(2), 60, new TimeOnly(9, 0), new TimeOnly(10, 0));
        Debug.Assert(UsageRepository.GetUsage(kid.Id, today)!.ScheduleEndExtended == new TimeOnly(23, 0), "A later range leaves today alone");

        var portal = File.ReadAllText(Path.Combine(TestPaths.RepoRoot(), "src/ParentalControl.Service/wwwroot/js/request.js"));
        Debug.Assert(portal.Contains("date.value = state.today"), "Portal defaults to today");
        Console.WriteLine("✅ Schedule Exception Range Passed.");
    }
}
