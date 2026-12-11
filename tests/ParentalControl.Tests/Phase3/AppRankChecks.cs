using System.Diagnostics;
using ParentalControl.Core.Data;

namespace ParentalControl.Tests.Phase3;

/// <summary>Frequently used apps: 7 and 30 day windows, case merged, newest name and title.</summary>
internal static class AppRankChecks
{
    public static void Run()
    {
        UserRepository.DeleteBySid("S-1-5-21-999999999-999999999-999999999-7002");
        var kid = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-7002", "AppKid", true);
        var today = DateOnly.FromDateTime(DateTime.Now);
        AppUsageRepository.AddMinutes(kid.Id, today.AddDays(-20), "RobloxPlayerBeta", "Old title", 300);
        AppUsageRepository.AddMinutes(kid.Id, today.AddDays(-6), "chrome", "A", 40);
        AppUsageRepository.AddMinutes(kid.Id, today.AddDays(-7), "chrome", "B", 5);
        AppUsageRepository.AddMinutes(kid.Id, today, "Chrome", "Newest", 10);
        AppUsageRepository.AddMinutes(kid.Id, today.AddDays(-30), "ancient", "", 999);
        var ranks = AppUsageRepository.GetRanking(kid.Id, today);
        Debug.Assert(ranks.Count == 2, "Case merged; day 31 excluded");
        Debug.Assert(ranks[0].ProcessName == "RobloxPlayerBeta" && ranks[0] is { Minutes7: 0, Minutes30: 300 } && ranks[0].LastUsed == today.AddDays(-20), "Unused this week");
        Debug.Assert(ranks[1] is { Minutes7: 50, Minutes30: 55, WindowTitle: "Newest" } && ranks[1].LastUsed == today, "Windows of 7 and 30 days");
        UserRepository.DeleteBySid("S-1-5-21-999999999-999999999-999999999-7002");
        Console.WriteLine("✅ App Ranking Passed.");
    }
}
