using System.Diagnostics;
using System.Reflection;
using System.Text;
using System.Text.Json;
using System.Text.RegularExpressions;
using ParentalControl.Core.Vps;
using ParentalControl.Tests.Phase2c;

namespace ParentalControl.Tests.Phase5;

/// <summary>Project 5 rules that are easy to break later: the chat core boundary, what the tunnel may forward, enforcement call sites, web hygiene, words, logs and docs.</summary>
internal static class GuardChecks5
{
    // Lines of "docker <verb>" the existing docs already carry (see the README rule: images are built by GitHub Actions and run by Dokploy).
    private const int DeployReadmeDockerCommands = 1;
    private const int HandoffDockerCommands = 1;

    public static void Run()
    {
        var root = TestPaths.RepoRoot();
        CoreBoundary(root);
        TunnelAllowListHasNoChatRoutes(root);
        EnforcementCallSites(root);
        WebHygiene(root);
        I18nParity(root);
        ForbiddenWords(root);
        NoPlaceholderDomainOutsideDeploy(root);
        NoSecretsInLogs(root);
        NoNewEnvLiterals(root);
        MonitorGuards(root);
        NoDockerInNewScriptsOrDocs(root);
        Console.WriteLine("✅ Project 5 Guards Passed.");
    }

    private static string Rel(string root, string path) => Path.GetRelativePath(root, path).Replace('\\', '/');
    private static string Read(string root, string relative) => File.ReadAllText(Path.Combine(root, relative));

    private static IEnumerable<string> Files(string root, string relDir, params string[] extensions)
    {
        var dir = Path.Combine(root, relDir);
        if (!Directory.Exists(dir)) return [];
        return Directory.EnumerateFiles(dir, "*.*", SearchOption.AllDirectories)
            .Where(f => extensions.Any(e => f.EndsWith(e, StringComparison.OrdinalIgnoreCase)))
            .Where(f => !f.Contains($"{Path.DirectorySeparatorChar}obj{Path.DirectorySeparatorChar}") && !f.Contains($"{Path.DirectorySeparatorChar}bin{Path.DirectorySeparatorChar}"));
    }

    /// <summary>Non-test Go files of the packages below <paramref name="relDir"/> (a folder named ui or testdata is not Go).</summary>
    private static IEnumerable<string> GoFiles(string root, string relDir) =>
        Files(root, relDir, ".go").Where(f => !f.EndsWith("_test.go", StringComparison.Ordinal)
                                              && !f.Contains($"{Path.DirectorySeparatorChar}testdata{Path.DirectorySeparatorChar}"));

    // ---- Go tokens: identifiers and string literals, comments skipped ----

    private static IEnumerable<string> GoTokens(string src)
    {
        for (var i = 0; i < src.Length;)
        {
            var c = src[i];
            if (c == '/' && i + 1 < src.Length && src[i + 1] == '/') { while (i < src.Length && src[i] != '\n') i++; continue; }
            if (c == '/' && i + 1 < src.Length && src[i + 1] == '*') { var end = src.IndexOf("*/", i + 2, StringComparison.Ordinal); i = end < 0 ? src.Length : end + 2; continue; }
            if (c == '"')
            {
                var sb = new StringBuilder();
                for (i++; i < src.Length && src[i] != '"' && src[i] != '\n'; i++)
                {
                    if (src[i] == '\\' && i + 1 < src.Length) i++;
                    sb.Append(src[i]);
                }
                i++;
                yield return sb.ToString();
                continue;
            }
            if (c == '`')
            {
                var end = src.IndexOf('`', i + 1);
                if (end < 0) end = src.Length - 1;
                yield return src[(i + 1)..end];
                i = end + 1;
                continue;
            }
            if (c == '\'')
            {
                for (i++; i < src.Length && src[i] != '\''; i++) if (src[i] == '\\') i++;
                i++;
                continue;
            }
            if (char.IsLetter(c) || c == '_')
            {
                var start = i;
                while (i < src.Length && (char.IsLetterOrDigit(src[i]) || src[i] == '_')) i++;
                yield return src[start..i];
                continue;
            }
            i++;
        }
    }

    /// <summary>Lower-case words of an identifier or string: split on anything that is not a letter or digit, and at lower-to-upper boundaries.</summary>
    private static IEnumerable<string> Words(string s)
    {
        var cur = new StringBuilder();
        for (var i = 0; i < s.Length; i++)
        {
            var r = s[i];
            if (!char.IsLetterOrDigit(r))
            {
                if (cur.Length > 0) { yield return cur.ToString().ToLowerInvariant(); cur.Clear(); }
                continue;
            }
            if (char.IsUpper(r) && i > 0 && char.IsLower(s[i - 1]) && cur.Length > 0) { yield return cur.ToString().ToLowerInvariant(); cur.Clear(); }
            cur.Append(r);
        }
        if (cur.Length > 0) yield return cur.ToString().ToLowerInvariant();
    }

    // ---- the guards ----

    /// <summary>The generic core (server/internal/chat and server/internal/push) imports nothing parental and names nothing parental.</summary>
    private static void CoreBoundary(string root)
    {
        var forbiddenImports = new HashSet<string> { "auth", "devices", "tunnel", "app", "family", "web" };
        var bannedWords = new HashSet<string> { "sid", "child", "children", "grace", "turn", "queue", "pc" };
        var files = GoFiles(root, "server/internal/chat").Concat(GoFiles(root, "server/internal/push"))
            .Where(f => !Rel(root, f).Contains("/ui/", StringComparison.Ordinal)).ToList();
        Debug.Assert(files.Count > 15, "The core boundary guard sees the core files");
        foreach (var file in files)
        {
            var name = Rel(root, file);
            var text = File.ReadAllText(file);
            foreach (Match m in Regex.Matches(text, "\"([^\"]*/internal/([a-z0-9_/]+))\""))
            {
                var last = m.Groups[2].Value.Split('/')[^1];
                Debug.Assert(!forbiddenImports.Contains(last), $"{name} imports internal/{m.Groups[2].Value}");
            }
            foreach (var token in GoTokens(text))
            {
                Debug.Assert(!token.Contains("pc_id", StringComparison.OrdinalIgnoreCase), $"{name} names pc_id");
                foreach (var word in Words(token))
                    Debug.Assert(!bannedWords.Contains(word), $"{name} names the parental concept '{word}' in {token}");
            }
        }
    }

    /// <summary>Chat routes are served by the VPS and never forwarded: neither allow-list may carry them.</summary>
    private static void TunnelAllowListHasNoChatRoutes(string root)
    {
        var go = Read(root, "server/internal/tunnel/proxy.go");
        var goPaths = new List<string>();
        foreach (var name in new[] { "allowedExact", "allowedPrefix" })
        {
            var list = Regex.Match(go, name + @"\s*=\s*\[\]string\{([^}]*)\}");
            Debug.Assert(list.Success, "proxy.go declares " + name);
            goPaths.AddRange(Regex.Matches(list.Groups[1].Value, "\"([^\"]+)\"").Select(m => m.Groups[1].Value));
        }
        var field = typeof(VpsProtocol).GetField("AllowedPrefixes", BindingFlags.NonPublic | BindingFlags.Static);
        Debug.Assert(field != null, "VpsProtocol.AllowedPrefixes exists");
        var netPaths = ((string[])field!.GetValue(null)!).ToList();

        var normalGo = goPaths.Select(p => p.TrimEnd('/')).Append("/").ToHashSet();
        var normalNet = netPaths.Select(p => p.TrimEnd('/')).Append("/").ToHashSet();
        Debug.Assert(normalGo.SetEquals(normalNet), "The tunnel allow-list is still the same on both sides");
        foreach (var path in goPaths.Concat(netPaths))
            Debug.Assert(!(path.StartsWith("/chat", StringComparison.Ordinal) || path.StartsWith("/ws", StringComparison.Ordinal)
                           || path.StartsWith("/api/fam", StringComparison.Ordinal) || path.StartsWith("/api/chat", StringComparison.Ordinal)
                           || path.StartsWith("/pc", StringComparison.Ordinal) || path.StartsWith("/v/", StringComparison.Ordinal)),
                "A chat route is on the allow-list: " + path);
        foreach (var path in new[] { "/chat", "/ws/chat", "/api/fam/ask", "/api/fam/snapshot", "/api/chat/msgs", "/pc", "/sw.js", "/manifest.webmanifest" })
            Debug.Assert(!VpsProtocol.Allowed(path), "The PC refuses to serve " + path + " from the tunnel");
    }

    /// <summary>
    /// Enforcement and child-facing numbers come from ChildAllowance. ChildStatus.Total / Compute stay only where the real
    /// allowance is meant (the cap itself, bonus arithmetic, the admin view, sign-in/unlock checks of the real limit).
    /// </summary>
    private static void EnforcementCallSites(string root)
    {
        var realAllowed = new HashSet<string>
        {
            "src/ParentalControl.Core/Models/ChildStatus.cs",       // the definition
            "src/ParentalControl.Core/Links/ChildAllowance.cs",     // the cap is built on it
            "src/ParentalControl.Core/Models/BonusGrant.cs",        // bonus arithmetic on the real allowance
            "src/ParentalControl.Service/Links/LinkEnforcement.cs", // "used >= real" is the real lock
            "src/ParentalControl.Service/SessionTracker.cs",        // sign-in and unlock check the real limit; the cover handles the cap
            "src/ParentalControl.Service/Web/WebServerHost.cs",     // the admin dashboard shows the real allowance with a cap flag
            "src/ParentalControl.Core/Turns/TurnRules.cs",          // a null user has no gate
        };
        var childFacing = new[]
        {
            "src/ParentalControl.Service/Web/RequestState.cs", "src/ParentalControl.Service/Chat/SnapshotBuilder.cs",
            "src/ParentalControl.Service/Web/AgentEndpoints.cs",
        };
        var seen = new List<string>();
        foreach (var file in Files(root, "src", ".cs"))
        {
            var rel = Rel(root, file);
            var text = File.ReadAllText(file);
            if (!Regex.IsMatch(text, @"\bChildStatus\.(Total|Compute)\(")) continue;
            seen.Add(rel);
            Debug.Assert(realAllowed.Contains(rel), "ChildStatus.Total/Compute is used outside the places that mean the real allowance: " + rel);
        }
        Debug.Assert(seen.Count >= 4, "The call-site guard sees the real-allowance files");
        foreach (var rel in childFacing.Where(r => File.Exists(Path.Combine(root, r))))
            Debug.Assert(!Regex.IsMatch(Read(root, rel), @"\bChildStatus\.(Total|Compute)\("), "A child-facing number is not computed from the uncapped allowance: " + rel);
        foreach (var file in Files(root, "src/ParentalControl.Agent", ".cs"))
            Debug.Assert(!Regex.IsMatch(File.ReadAllText(file), @"\bChildStatus\.(Total|Compute)\("), "The Agent never computes an allowance: " + Rel(root, file));
        var allowance = Read(root, "src/ParentalControl.Core/Links/ChildAllowance.cs");
        Debug.Assert(allowance.Contains("gate.IsCapped", StringComparison.Ordinal), "ChildAllowance applies the gate");
    }

    private static string StripJsComments(string text) =>
        Regex.Replace(Regex.Replace(text, @"/\*.*?\*/", "", RegexOptions.Singleline), @"(?m)(^|\s)//.*$", "");

    /// <summary>The JS of the chat, the family screens and the VPS pages: no innerHTML, no confirm or alert, no gradients.</summary>
    private static void WebHygiene(string root)
    {
        var files = new List<string>();
        foreach (var dir in new[] { "server/internal/chat/ui", "server/internal/family/ui", "server/internal/web" })
            files.AddRange(Files(root, dir, ".js", ".mjs", ".html"));
        files.AddRange(Files(root, "src/ParentalControl.Service/wwwroot", ".js", ".html"));
        Debug.Assert(files.Count > 40, "The web hygiene guard sees the chat, family and PC files");
        foreach (var file in files)
        {
            var name = Rel(root, file);
            var text = StripJsComments(File.ReadAllText(file));
            Debug.Assert(!text.Contains("innerHTML", StringComparison.Ordinal) && !text.Contains("outerHTML", StringComparison.Ordinal) && !text.Contains("insertAdjacentHTML", StringComparison.Ordinal), "No innerHTML: " + name);
            Debug.Assert(!Regex.IsMatch(text, @"(?<![\w.$])(confirm|alert)\s*\("), "No browser confirm/alert: " + name);
            if (name.StartsWith("server/internal/chat/ui/", StringComparison.Ordinal) || name.StartsWith("server/internal/family/ui/", StringComparison.Ordinal))
                Debug.Assert(!Regex.IsMatch(text, @"gradient\s*\(", RegexOptions.IgnoreCase), "No gradients: " + name);
        }
    }

    private static Dictionary<string, string> JsonStrings(string path) =>
        JsonDocument.Parse(File.ReadAllText(path)).RootElement.EnumerateObject()
            .Where(p => p.Value.ValueKind == JsonValueKind.String).ToDictionary(p => p.Name, p => p.Value.GetString() ?? "");

    private static Dictionary<string, string> XamlStrings(string path) =>
        Regex.Matches(File.ReadAllText(path), @"<s:String\s+x:Key=""([^""]+)""[^>]*>([^<]*)</s:String>")
            .ToDictionary(m => m.Groups[1].Value, m => m.Groups[2].Value);

    private static readonly string[] JsonDirs =
    [
        "server/internal/chat/ui/assets/i18n", "server/internal/family/ui/assets/i18n",
        "server/internal/web/assets/i18n", "src/ParentalControl.Service/wwwroot/i18n",
    ];

    /// <summary>Every id.json/en.json pair has the same keys, and the Agent/WPF Strings files do too.</summary>
    private static void I18nParity(string root)
    {
        foreach (var dir in JsonDirs)
        {
            var id = JsonStrings(Path.Combine(root, dir, "id.json")).Keys.ToHashSet();
            var en = JsonStrings(Path.Combine(root, dir, "en.json")).Keys.ToHashSet();
            Debug.Assert(id.Count > 20, dir + " has strings");
            Debug.Assert(id.SetEquals(en), $"{dir}: same keys in id and en (only in id: {string.Join(",", id.Except(en))}; only in en: {string.Join(",", en.Except(id))})");
        }
        var xid = XamlStrings(Path.Combine(root, "src/Shared/Strings.id.xaml")).Keys.ToHashSet();
        var xen = XamlStrings(Path.Combine(root, "src/Shared/Strings.en.xaml")).Keys.ToHashSet();
        Debug.Assert(xid.Count > 100, "Strings.id.xaml has strings");
        Debug.Assert(xid.SetEquals(xen), $"Strings.xaml: same keys in id and en (only in id: {string.Join(",", xid.Except(xen))}; only in en: {string.Join(",", xen.Except(xid))})");

        // Keys the chat and family pages ask for exist in their own file
        foreach (var (dir, jsDirs) in new[]
                 {
                     ("server/internal/chat/ui/assets/i18n", "server/internal/chat/ui/assets/js"),
                     ("server/internal/family/ui/assets/i18n", "server/internal/family/ui/assets/js"),
                 })
        {
            var keys = JsonStrings(Path.Combine(root, dir, "id.json")).Keys.ToHashSet();
            foreach (var file in Files(root, jsDirs, ".js"))
                foreach (Match m in Regex.Matches(File.ReadAllText(file), @"data-i18n(?:-placeholder|-label)?=""([^""]+)"""))
                    Debug.Assert(keys.Contains(m.Groups[1].Value), $"{Rel(root, file)}: no text for {m.Groups[1].Value}");
        }
    }

    /// <summary>User-facing text never says grace, bonus or extension (keys may; the words people read may not).</summary>
    private static void ForbiddenWords(string root)
    {
        var words = new Regex(@"\b(grace|bonus|extension)\b", RegexOptions.IgnoreCase);
        foreach (var dir in JsonDirs)
            foreach (var lang in new[] { "id", "en" })
                foreach (var (key, value) in JsonStrings(Path.Combine(root, dir, lang + ".json")))
                    Debug.Assert(!words.IsMatch(value), $"{dir}/{lang}.json: '{key}' says a forbidden word: {value}");
        foreach (var lang in new[] { "id", "en" })
            foreach (var (key, value) in XamlStrings(Path.Combine(root, $"src/Shared/Strings.{lang}.xaml")))
                Debug.Assert(!words.IsMatch(value), $"Strings.{lang}.xaml: '{key}' says a forbidden word: {value}");
    }

    private static void NoPlaceholderDomainOutsideDeploy(string root)
    {
        foreach (var file in Directory.EnumerateFiles(Path.Combine(root, "server"), "*", SearchOption.AllDirectories)
                     .Where(f => !f.Contains($"{Path.DirectorySeparatorChar}deploy{Path.DirectorySeparatorChar}") && !f.EndsWith("_test.go", StringComparison.Ordinal)
                                 && !f.Contains($"{Path.DirectorySeparatorChar}testdata{Path.DirectorySeparatorChar}") && !f.EndsWith(".sum", StringComparison.Ordinal)))
        {
            string text;
            try { text = File.ReadAllText(file); } catch { continue; }
            Debug.Assert(!text.Contains("pc.example.com", StringComparison.Ordinal), "pc.example.com appears only in deploy/ and tests: " + Rel(root, file));
        }
    }

    /// <summary>A log call never carries a message body, a push endpoint, a PIN or a token.</summary>
    private static void NoSecretsInLogs(string root)
    {
        var logCall = new Regex(@"(?i)(\blog\.(Debug|Info|Warn|Error|Print\w*)|\bLog(ger)?\.(Debug|Info|Warn|Error)|\bslog\.\w+|\blog\.\w+)\s*\((?<args>.*)$");
        var secret = new Regex(@"(?i)\b(body|endpoint|pin|token|cookie|password|secret|p256dh|auth)\b");
        var files = new[] { "server/internal/chat", "server/internal/push", "server/internal/family" }.SelectMany(d => GoFiles(root, d)).ToList();
        Debug.Assert(files.Count > 30, "The log guard sees the chat, push and family files");
        var calls = 0;
        foreach (var file in files)
            foreach (var line in File.ReadLines(file))
            {
                var trimmed = line.Trim();
                if (trimmed.StartsWith("//", StringComparison.Ordinal)) continue;
                var m = logCall.Match(trimmed);
                if (!m.Success) continue;
                calls++;
                // Everything after the message text: the key/value arguments
                var args = Regex.Replace(m.Groups["args"].Value, "^\\s*\"[^\"]*\"", "");
                Debug.Assert(!secret.IsMatch(args), $"{Rel(root, file)}: a log call carries something secret: {trimmed}");
            }
        Debug.Assert(calls > 3, "The log guard found log calls to check");
    }

    /// <summary>Environment variables are read in internal/config only.</summary>
    private static void NoNewEnvLiterals(string root)
    {
        foreach (var file in GoFiles(root, "server"))
        {
            var rel = Rel(root, file);
            if (rel.StartsWith("server/internal/config/", StringComparison.Ordinal)) continue;
            var text = File.ReadAllText(file);
            Debug.Assert(!Regex.IsMatch(text, @"\bos\.(Getenv|LookupEnv|Environ)\("), "The environment is read in internal/config only: " + rel);
        }
    }

    private static void MonitorGuards(string root)
    {
        var monitor = Read(root, "src/ParentalControl.Service/Tunnel/VpsHealthMonitor.cs");
        Debug.Assert(Regex.Matches(monitor, @"\.SendTextMessageAsync\(").Count == 1, "The monitor sends through SendTextMessageAsync, in one place");
        foreach (var line in monitor.Split('\n').Where(l => Regex.IsMatch(l, @"_logger\??\.(Debug|Information|Warning|Error)\(")))
            Debug.Assert(!Regex.IsMatch(line, @"(?i)\b(url|uri|secret|token|vpsurl)\b"), "The monitor never logs the VPS address or a secret: " + line.Trim());

        var all = Files(root, "src", ".cs").Where(f => File.ReadAllText(f).Contains("AddHostedService<", StringComparison.Ordinal)
                                                       && Regex.IsMatch(File.ReadAllText(f), @"AddHostedService(<[\w.]*VpsHealthMonitor>|\(sp => new [\w.]*VpsHealthMonitor\()")).ToList();
        Debug.Assert(all.Count == 1, "VpsHealthMonitor is registered in one file");
        Debug.Assert(Regex.Matches(File.ReadAllText(all[0]), @"AddHostedService(<[\w.]*VpsHealthMonitor>|\(sp => new [\w.]*VpsHealthMonitor\()").Count == 1, "VpsHealthMonitor is registered once");
    }

    /// <summary>This project adds no Docker instruction to a script or doc; images are built by GitHub Actions and run by Dokploy.</summary>
    private static void NoDockerInNewScriptsOrDocs(string root)
    {
        var instruction = new Regex(@"(?i)docker(-compose)?\s+(build|run|compose|buildx|push|pull|exec|login|stop|start|ps|logs)\b|docker-compose");
        int Count(string rel) => File.ReadLines(Path.Combine(root, rel)).Count(l => instruction.IsMatch(l));

        Debug.Assert(Count("server/deploy/README.md") <= DeployReadmeDockerCommands, "server/deploy/README.md gained a Docker command");
        Debug.Assert(Count("docs/superpowers/handoff/2026-12-10-project2-status.md") <= HandoffDockerCommands, "The handoff doc gained a Docker command");
        foreach (var rel in new[] { "README.md", "CONTEXT.md", "GLOSSARY.md", "build.ps1" })
            Debug.Assert(Count(rel) == 0, rel + " carries a Docker command");
        foreach (var file in Files(root, "server/deploy", ".sh", ".service", ".example").Concat(Files(root, "server/scripts", ".sh", ".ps1", ".bat")).Concat(Files(root, "installer", ".ps1", ".bat", ".sh")))
            Debug.Assert(!instruction.IsMatch(File.ReadAllText(file)), "A script carries a Docker command: " + Rel(root, file));
    }
}
