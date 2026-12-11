using System.Diagnostics;
using System.Text.Json;
using ParentalControl.Core.Models;
using ParentalControl.Tests.Phase2c;

namespace ParentalControl.Tests.Phase3;

/// <summary>Project 3 rules that are easy to break later.</summary>
internal static class GuardChecks3
{
    public static void Run()
    {
        var root = TestPaths.RepoRoot();
        foreach (var lang in new[] { "id", "en" })
        {
            var keys = JsonDocument.Parse(File.ReadAllText($"{root}/src/ParentalControl.Service/wwwroot/i18n/{lang}.json")).RootElement;
            foreach (var f in typeof(ErrorCodes).GetFields())
                Debug.Assert(keys.TryGetProperty("error." + (string)f.GetValue(null)!, out _), $"{lang}: no text for {f.GetValue(null)}");
        }
        var web = string.Join("\n", Directory.EnumerateFiles($"{root}/src/ParentalControl.Service/wwwroot/js", "*.js", SearchOption.AllDirectories).Select(File.ReadAllText));
        Debug.Assert(!web.Contains("value: localIso(1)") && !web.Contains("addDays(state.today, 1)"), "No tomorrow default");
        Console.WriteLine("✅ Project 3 Guards Passed.");
    }
}
