using System.Diagnostics;
using System.Text.RegularExpressions;
using System.Xml.Linq;

namespace ParentalControl.Tests.Phase2c;

/// <summary>Source scans that keep the phase 2c rules true.</summary>
internal static class GuardChecks
{
    public static void Run()
    {
        var src = Path.Combine(TestPaths.RepoRoot(), "src");
        var files = new[] { "ParentalControl.Admin", "ParentalControl.Agent", "Shared" }
            .SelectMany(d => Directory.EnumerateFiles(Path.Combine(src, d), "*.*", SearchOption.AllDirectories))
            .Where(p => (p.EndsWith(".xaml") || p.EndsWith(".cs")) && !Regex.IsMatch(p, @"[\\/](obj|bin)[\\/]"))
            .Where(p => !Regex.IsMatch(Path.GetFileName(p), @"^(Tokens|Strings)\.")).ToList();
        foreach (var f in files)
        {
            var text = File.ReadAllText(f);
            Debug.Assert(!Regex.IsMatch(text, @"""#[0-9a-fA-F]{6,8}""|\bBrushes\.|Color\.From(A?)rgb|MaterialDesign|BlurEffect|GradientBrush"), $"Hard-coded colour or banned effect: {f}");
            if (f.EndsWith(".xaml"))
                Debug.Assert(!Regex.IsMatch(text, @"\s(Text|Content|Title|ToolTip|Header)=""[^""{]*[A-Za-z]{3,}[^""]*"""), $"Literal user text: {f}");
        }

        // Muted text never on the raised surface: not on one element, not in one style, not on a descendant
        foreach (var f in files.Where(p => p.EndsWith(".xaml")))
        {
            var doc = XDocument.Load(f);
            bool Uses(XElement e, string property, string token) =>
                e.Attributes().Any(a => a.Name.LocalName.EndsWith(property) && a.Value.Contains($"DynamicResource {token}}}"))
                || (e.Name.LocalName == "Setter" && (string?)e.Attribute("Property") == property && ((string?)e.Attribute("Value"))?.Contains($"DynamicResource {token}}}") == true);
            foreach (var raised in doc.Descendants().Where(e => Uses(e, "Background", "--raised")))
            {
                var scope = raised.Name.LocalName == "Setter" ? raised.Parent! : raised;
                Debug.Assert(!scope.DescendantsAndSelf().Any(e => Uses(e, "Foreground", "--fg-muted") || ((string?)e.Attribute("Style"))?.Contains("Text.Hint") == true), $"Muted text on raised: {f}");
            }
        }

        XNamespace x = "http://schemas.microsoft.com/winfx/2006/xaml";
        var keys = XDocument.Load(Path.Combine(src, "Shared/Strings.id.xaml")).Root!.Elements().Select(e => (string)e.Attribute(x + "Key")!).ToHashSet();
        var all = string.Join("\n", files.Concat(Directory.EnumerateFiles(Path.Combine(src, "ParentalControl.Core/Setup"), "*.cs")).Select(File.ReadAllText));
        var used = Regex.Matches(all, @"\b(?:admin|agent)\.[a-z0-9_]+(?:\.[a-z0-9_]+)*\b").Select(m => m.Value).ToHashSet();
        Debug.Assert(!used.Except(keys).Any(), "Missing strings: " + string.Join(", ", used.Except(keys)));
        Debug.Assert(!keys.Except(used).Any(), "Unused strings: " + string.Join(", ", keys.Except(used)));

        // The agent follows the language the status API sends, and uses the same port rule as the web host
        var agent = File.ReadAllText(Path.Combine(src, "ParentalControl.Agent/AgentController.cs"));
        Debug.Assert(agent.Contains("string? language = null") && agent.Contains("ApplyLanguage(status.language);") && agent.Contains("L.Load(_app, language);"), "Agent follows the status language");
        Debug.Assert(agent.Contains("WebAddress.Port(Environment.GetEnvironmentVariable(\"PARENTAL_CONTROL_WEB_PORT\"))") && !agent.Contains("5050"), "Agent port comes from WebAddress");

        // The installer opens the web port on private networks only, and takes the rule away again
        var iss = File.ReadAllText(Path.Combine(TestPaths.RepoRoot(), "installer/ParentalControl.iss"));
        Debug.Assert(iss.Contains("#define WebPort        \"5050\"") && iss.Contains("dir=in action=allow protocol=TCP localport={#WebPort} profile=private"), "Firewall rule: inbound TCP, private profile");
        Debug.Assert(!Regex.IsMatch(iss, @"profile=(public|domain|any)"), "Firewall rule is private only");
        Debug.Assert(iss.Contains("AddFirewallRule();") && iss.Contains("RunOnceId: \"DeleteFirewallRule\""), "Firewall rule is added on install and removed on uninstall");
        Console.WriteLine("✅ WPF Guards Passed.");
    }
}
