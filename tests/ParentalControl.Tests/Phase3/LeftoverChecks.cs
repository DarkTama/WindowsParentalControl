using System.Diagnostics;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;

namespace ParentalControl.Tests.Phase3;

/// <summary>Leftovers: minutes actually taken.</summary>
internal static class LeftoverChecks
{
    public static void Run()
    {
        var kid = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-7001", "TakeKid", true);
        var noon = DateTime.Today.AddHours(12);
        var day = DateOnly.FromDateTime(noon);
        LimitRepository.Upsert(new LimitConfig { UserId = kid.Id, DailyMinutes = 120, ScheduleStart = new TimeOnly(8, 0), ScheduleEnd = new TimeOnly(22, 0) });
        UsageRepository.SetUsage(kid.Id, day, 115);
        Debug.Assert(BonusGrant.Take(kid.Id, 15, noon).TakenMinutes == 5, "Only the 5 minutes left are taken");
        Debug.Assert(BonusGrant.Take(kid.Id, 15, noon).TakenMinutes == 0, "Nothing left to take");
        Debug.Assert(BonusGrant.Grant(kid.Id, 30, noon).TakenMinutes == 0, "Granting takes nothing");
        Debug.Assert(BonusGrant.Take(kid.Id, 15, noon).TakenMinutes == 15, "A full take");
        Console.WriteLine("✅ Taken Minutes Passed.");
    }
}
