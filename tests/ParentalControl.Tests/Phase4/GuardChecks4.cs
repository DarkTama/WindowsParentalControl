using System.Diagnostics;
using System.Reflection;
using System.Text.Json;
using System.Text.RegularExpressions;
using ParentalControl.Core.Vps;
using ParentalControl.Tests.Phase2c;

namespace ParentalControl.Tests.Phase4;

/// <summary>Project 4 rules that are easy to break later: the two allow-lists agree, nothing secret is forwarded, no stray literals, web hygiene.</summary>
internal static class GuardChecks4
{
    public static void Run()
    {
        var root = TestPaths.RepoRoot();
        AllowListsAgree(root);
        NothingSecretForwarded(root);
        NoStrayLiterals(root);
        WebHygiene(root);
        I18nParity(root);
        Console.WriteLine("✅ Project 4 Guards Passed.");
    }

    private static string Read(string root, string relative) => File.ReadAllText(Path.Combine(root, relative));

    /// <summary>Non-test Go files under server/, relative to the repo root.</summary>
    private static IEnumerable<string> GoSources(string root) =>
        Directory.EnumerateFiles(Path.Combine(root, "server"), "*.go", SearchOption.AllDirectories)
            .Where(f => !f.EndsWith("_test.go", StringComparison.Ordinal));

    private static void AllowListsAgree(string root)
    {
        var go = Read(root, "server/internal/tunnel/proxy.go");
        var goPaths = new HashSet<string> { "/" };
        foreach (var name in new[] { "allowedExact", "allowedPrefix" })
        {
            var list = Regex.Match(go, name + @"\s*=\s*\[\]string\{([^}]*)\}");
            Debug.Assert(list.Success, "proxy.go declares " + name);
            foreach (Match m in Regex.Matches(list.Groups[1].Value, "\"([^\"]+)\""))
                goPaths.Add(m.Groups[1].Value.TrimEnd('/'));
        }

        var field = typeof(VpsProtocol).GetField("AllowedPrefixes", BindingFlags.NonPublic | BindingFlags.Static);
        Debug.Assert(field != null, "VpsProtocol.AllowedPrefixes exists");
        var net = new HashSet<string>(((string[])field!.GetValue(null)!).Select(p => p.TrimEnd('/')));
        net.Add("/");

        Debug.Assert(goPaths.SetEquals(net), $"The tunnel allow-list is the same on both sides (Go: {string.Join(",", goPaths.Order())}; .NET: {string.Join(",", net.Order())})");
        Debug.Assert(!net.Any(p => p.StartsWith("/api/agent", StringComparison.Ordinal)), "/api/agent is never forwardable");
        foreach (var path in new[] { "/api/agent/status", "/api/agent", "/api/agentx", "/admin/../api/agent/x", "/api/admin/%2e%2e/agent" })
            Debug.Assert(!VpsProtocol.Allowed(path), "The PC refuses " + path);
    }

    private static void NothingSecretForwarded(string root)
    {
        var server = Read(root, "server/internal/tunnel/server.go");
        var map = Regex.Match(server, @"forwardReqHeaders\s*=\s*map\[string\]bool\{([^}]*)\}");
        Debug.Assert(map.Success, "server.go declares the forwarded header list");
        var headers = Regex.Matches(map.Groups[1].Value, "\"([^\"]+)\"").Select(m => m.Groups[1].Value.ToLowerInvariant()).ToList();
        Debug.Assert(headers.Count > 0 && headers.All(h => h is not ("cookie" or "authorization" or "set-cookie") && !h.StartsWith("x-pc-", StringComparison.Ordinal)),
            "Only safe request headers are forwarded: " + string.Join(",", headers));
        var proxy = Read(root, "server/internal/tunnel/proxy.go");
        Debug.Assert(!Regex.IsMatch(proxy, @"hdr\[\s*""(?i:cookie|authorization)"""), "proxy.go never copies a cookie or authorization header");
        // The PC side keeps the same short list and puts its own proof and identity on top
        var replay = Read(root, "src/ParentalControl.Service/Tunnel/TunnelReplay.cs");
        var netList = Regex.Match(replay, @"ForwardedRequestHeaders\s*=\s*\{([^}]*)\}");
        Debug.Assert(netList.Success, "TunnelReplay declares the forwarded header list");
        var netHeaders = Regex.Matches(netList.Groups[1].Value, "\"([^\"]+)\"").Select(m => m.Groups[1].Value.ToLowerInvariant()).ToHashSet();
        Debug.Assert(netHeaders.SetEquals(headers), "Both sides forward the same request headers");
        Debug.Assert(replay.Contains("TunnelGate.TunnelHeader", StringComparison.Ordinal) && replay.Contains("TunnelGate.IdentityHeader", StringComparison.Ordinal), "The replay sets the tunnel proof and identity itself");
    }

    private static void NoStrayLiterals(string root)
    {
        foreach (var file in GoSources(root))
        {
            var rel = Path.GetRelativePath(root, file).Replace('\\', '/');
            var text = File.ReadAllText(file);
            if (!rel.StartsWith("server/deploy/", StringComparison.Ordinal))
                Debug.Assert(!text.Contains("pc.example.com", StringComparison.Ordinal), "No placeholder domain in code: " + rel);
            if (rel != "server/internal/config/config.go")
            {
                Debug.Assert(!Regex.IsMatch(text, @"""/tunnel"""), "No literal tunnel path outside the config default: " + rel);
                Debug.Assert(!Regex.IsMatch(text, @"\b5050\b"), "No literal web port in the VPS code: " + rel);
            }
        }
        foreach (var file in Directory.EnumerateFiles(Path.Combine(root, "src"), "*.cs", SearchOption.AllDirectories)
                     .Where(f => !f.Contains($"{Path.DirectorySeparatorChar}obj{Path.DirectorySeparatorChar}") && !f.Contains($"{Path.DirectorySeparatorChar}bin{Path.DirectorySeparatorChar}")))
        {
            var name = Path.GetFileName(file);
            var text = File.ReadAllText(file);
            if (name != "WebAddress.cs")
                Debug.Assert(!Regex.IsMatch(text, @"\b5050\b"), "No literal web port outside WebAddress: " + name);
            if (name != "TunnelWorker.cs")
                Debug.Assert(!text.Contains("\"/tunnel\"", StringComparison.Ordinal), "No literal tunnel path outside TunnelWorker: " + name);
        }
        var deploy = Directory.EnumerateFiles(Path.Combine(root, "server"), "*", SearchOption.AllDirectories)
            .Where(f => !f.Contains($"{Path.DirectorySeparatorChar}deploy{Path.DirectorySeparatorChar}") && !f.EndsWith("_test.go", StringComparison.Ordinal)
                        && !f.Contains($"{Path.DirectorySeparatorChar}testdata{Path.DirectorySeparatorChar}") && !f.Contains($"{Path.DirectorySeparatorChar}dist{Path.DirectorySeparatorChar}")
                        && !f.EndsWith(".sum", StringComparison.Ordinal))
            .Where(f => { try { return File.ReadAllText(f).Contains("pc.example.com", StringComparison.Ordinal); } catch { return false; } });
        Debug.Assert(!deploy.Any(), "pc.example.com appears only in deploy/ and tests: " + string.Join(",", deploy));
    }

    /// <summary>The web files of project 4: no innerHTML, no browser confirm or alert.</summary>
    private static void WebHygiene(string root)
    {
        var files = new List<string>();
        var web = Path.Combine(root, "server/internal/web");
        files.AddRange(Directory.EnumerateFiles(web, "*.*", SearchOption.AllDirectories).Where(f => f.EndsWith(".js") || f.EndsWith(".html")));
        foreach (var rel in new[]
                 {
                     "wwwroot/js/request-mode.js", "wwwroot/js/request.js", "wwwroot/js/login.js", "wwwroot/admin/login.html",
                     "wwwroot/js/admin/tabs/settings-vps.js", "wwwroot/js/admin/tabs/settings.js", "wwwroot/js/admin/tabs/home.js",
                 })
            files.Add(Path.Combine(root, "src/ParentalControl.Service", rel));
        Debug.Assert(files.Count > 12, "The web hygiene guard sees the project 4 files");
        foreach (var file in files)
        {
            Debug.Assert(File.Exists(file), "Guarded file exists: " + file);
            var text = Regex.Replace(Regex.Replace(File.ReadAllText(file), @"/\*.*?\*/", "", RegexOptions.Singleline), @"(?m)^\s*//.*$", "");
            var name = Path.GetFileName(file);
            Debug.Assert(!text.Contains("innerHTML", StringComparison.Ordinal) && !text.Contains("outerHTML", StringComparison.Ordinal), "No innerHTML: " + name);
            Debug.Assert(!Regex.IsMatch(text, @"(?<![\w.])(confirm|alert)\s*\("), "No browser confirm/alert: " + name);
            Debug.Assert(!Regex.IsMatch(text, @"gradient\s*\(", RegexOptions.IgnoreCase), "No gradients: " + name);
        }
    }

    private static HashSet<string> Keys(string path) =>
        JsonDocument.Parse(File.ReadAllText(path)).RootElement.EnumerateObject().Select(p => p.Name).ToHashSet();

    private static void I18nParity(string root)
    {
        foreach (var dir in new[] { "src/ParentalControl.Service/wwwroot/i18n", "server/internal/web/assets/i18n" })
        {
            var id = Keys(Path.Combine(root, dir, "id.json"));
            var en = Keys(Path.Combine(root, dir, "en.json"));
            Debug.Assert(id.SetEquals(en), $"{dir}: id and en have the same keys (missing in en: {string.Join(",", id.Except(en))}; missing in id: {string.Join(",", en.Except(id))})");
        }

        // Every key a VPS page or script uses exists
        var vps = Keys(Path.Combine(root, "server/internal/web/assets/i18n/id.json"));
        var web = Path.Combine(root, "server/internal/web");
        foreach (var file in Directory.EnumerateFiles(web, "*.*", SearchOption.AllDirectories).Where(f => f.EndsWith(".js") || f.EndsWith(".html")))
        {
            var text = File.ReadAllText(file);
            foreach (Match m in Regex.Matches(text, @"data-i18n(?:-placeholder)?=""([^""]+)"""))
                Debug.Assert(vps.Contains(m.Groups[1].Value), $"{Path.GetFileName(file)}: no text for {m.Groups[1].Value}");
            foreach (Match m in Regex.Matches(text, @"(?<![\w.])t\(\s*['""]([a-z_]+\.[\w.]+)['""]"))
                Debug.Assert(vps.Contains(m.Groups[1].Value), $"{Path.GetFileName(file)}: no text for t('{m.Groups[1].Value}')");
        }
        Debug.Assert(!File.Exists(Path.Combine(web, "link.i18n.json")), "Link strings live in the shared VPS i18n files");

        // Web keys of project 4 used from the portal and the dashboard
        var portal = Keys(Path.Combine(root, "src/ParentalControl.Service/wwwroot/i18n/id.json"));
        var js = Path.Combine(root, "src/ParentalControl.Service/wwwroot/js");
        foreach (var rel in new[] { "request.js", "login.js", "admin/tabs/settings-vps.js", "admin/tabs/home.js" })
            foreach (Match m in Regex.Matches(File.ReadAllText(Path.Combine(js, rel)), @"(?<![\w.])t\(\s*['""]((?:request\.offline|admin\.devices|admin\.passkeys|admin\.home\.new_device|error\.queue|error\.turn\.pc_off|login\.remember)[\w.]*)['""]"))
                Debug.Assert(portal.Contains(m.Groups[1].Value), $"{rel}: no text for {m.Groups[1].Value}");
    }
}
