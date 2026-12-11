using System.Diagnostics;
using System.Text.RegularExpressions;
using System.Xml.Linq;
using ParentalControl.Core;

namespace ParentalControl.Tests.Phase2c;

internal static class UiChecks
{
    public static void Run()
    {
        var css = File.ReadAllText(Path.Combine(TestPaths.RepoRoot(), "src/ParentalControl.Service/wwwroot/css/tokens.css"));
        var dark = TestPaths.CssVars(css, ":root").Where(v => v.Value.StartsWith('#')).ToDictionary(v => v.Key, v => v.Value);
        var light = TestPaths.CssVars(css, ":root[data-theme=light]");
        XNamespace x = "http://schemas.microsoft.com/winfx/2006/xaml";
        XDocument Shared(string name) => XDocument.Load(Path.Combine(TestPaths.RepoRoot(), "src/Shared", name));

        foreach (var (file, expected) in new[] {
            ("Tokens.Dark.xaml", dark),
            ("Tokens.Light.xaml", dark.ToDictionary(v => v.Key, v => light.GetValueOrDefault(v.Key, v.Value))) })
        {
            var brushes = Shared(file).Descendants().Where(e => e.Name.LocalName == "SolidColorBrush")
                .ToDictionary(e => (string)e.Attribute(x + "Key")!, e => ((string)e.Attribute("Color")!).ToUpperInvariant());
            Debug.Assert(brushes.Keys.Order().SequenceEqual(expected.Keys.Order()), $"{file}: token names differ from tokens.css");
            foreach (var (name, value) in expected) Debug.Assert(brushes[name] == value, $"{file}: {name} is {brushes[name]}, CSS says {value}");
            Debug.Assert(Shared(file).Descendants().Any(e => e.Name.LocalName == "DropShadowEffect" && (string?)e.Attribute(x + "Key") == "--shadow-elevated"), $"{file}: shadow");
        }

        Dictionary<string, string> Strings(string file) => Shared(file).Root!.Elements().ToDictionary(e => (string)e.Attribute(x + "Key")!, e => e.Value);
        var sid = Strings("Strings.id.xaml");
        var sen = Strings("Strings.en.xaml");
        Debug.Assert(sid.Keys.Order().SequenceEqual(sen.Keys.Order()), "Strings.id and Strings.en need the same keys");
        string Slots(string s) => string.Join(",", Regex.Matches(s, @"\{\d\}").Select(m => m.Value).Distinct().Order());
        foreach (var key in sid.Keys) Debug.Assert(Slots(sid[key]) == Slots(sen[key]) && sid[key].Length > 0 && sen[key].Length > 0, $"Slots or blank: {key}");
        foreach (var v in sid.Values.Concat(sen.Values)) Debug.Assert(!Regex.IsMatch(v, @"\b(grace|bonus|extension)\b", RegexOptions.IgnoreCase), $"Old term in: {v}");

        Debug.Assert(ThemeChoice.Normalize(null) == "system" && ThemeChoice.Normalize("DARK") == "dark" && ThemeChoice.Normalize("x") == "system", "Theme mode");
        Debug.Assert(ThemeChoice.IsLight("light", 0) && !ThemeChoice.IsLight("dark", 1) && !ThemeChoice.IsLight("system", 0) && ThemeChoice.IsLight("system", null), "Theme resolve");
        var prefs = Path.Combine(Path.GetTempPath(), $"pc-ui-{Guid.NewGuid():N}.json");
        Debug.Assert(UiPreferences.Load(prefs) == new UiPreferences(), "Missing file gives defaults");
        new UiPreferences("dark", "en").Save(prefs);
        Debug.Assert(UiPreferences.Load(prefs) == new UiPreferences("dark", "en"), "Round trip");
        File.WriteAllText(prefs, "{oops");
        Debug.Assert(UiPreferences.Load(prefs) == new UiPreferences(), "Broken file gives defaults");
        File.Delete(prefs);
        Console.WriteLine("✅ WPF Tokens, Strings & Theme Passed.");
    }
}
