using System.Diagnostics;
using System.Net;
using System.Text;
using System.Text.Json;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Vps;
using ParentalControl.Tests.Phase2c;

namespace ParentalControl.Tests.Phase4;

internal static class VpsCoreChecks
{
    private static string FixtureDir()
    {
        var dir = Path.Combine(TestPaths.RepoRoot(), "server", "internal", "tunnel", "testdata", "protocol");
        if (!Directory.Exists(dir)) throw new DirectoryNotFoundException("Go protocol fixtures missing: " + dir);
        return dir;
    }

    // Semantic JSON equality: object key order is ignored, numbers compare by value.
    private static bool JsonEq(JsonElement a, JsonElement b)
    {
        if (a.ValueKind != b.ValueKind) return false;
        switch (a.ValueKind)
        {
            case JsonValueKind.Object:
                var pa = a.EnumerateObject().ToList();
                if (pa.Count != b.EnumerateObject().Count()) return false;
                return pa.All(p => b.TryGetProperty(p.Name, out var o) && JsonEq(p.Value, o));
            case JsonValueKind.Array:
                var la = a.EnumerateArray().ToList();
                var lb = b.EnumerateArray().ToList();
                return la.Count == lb.Count && la.Zip(lb).All(t => JsonEq(t.First, t.Second));
            case JsonValueKind.Number: return a.GetDecimal() == b.GetDecimal();
            case JsonValueKind.String: return a.GetString() == b.GetString();
            default: return true;
        }
    }

    public static void Run()
    {
        Debug.Assert(VpsProtocol.Allowed("/api/admin/grant") && VpsProtocol.Allowed("/request") && VpsProtocol.Allowed("/assets/js/a.js"), "Allow-list");
        Debug.Assert(VpsProtocol.Allowed("/") && VpsProtocol.Allowed("/admin") && VpsProtocol.Allowed("/api/request/state") && VpsProtocol.Allowed("/api/turn/state"), "Allow-list roots");
        Debug.Assert(!VpsProtocol.Allowed("/api/agent/status") && !VpsProtocol.Allowed("/api/administrator") && !VpsProtocol.Allowed("/admin/../api/agent/status") && !VpsProtocol.Allowed("//api/agent/x"), "Not forwardable");
        Debug.Assert(!VpsProtocol.Allowed("") && !VpsProtocol.Allowed(null) && !VpsProtocol.Allowed("request") && !VpsProtocol.Allowed("/assets/%2e%2e/api/agent/x") && !VpsProtocol.Allowed("/admin\\..\\api"), "Odd paths");
        Debug.Assert(!VpsProtocol.Allowed("/api") && !VpsProtocol.Allowed("/api/requests") && !VpsProtocol.Allowed("/healthz"), "Near misses");

        VpsSecretStore.Save("s3cret");
        Debug.Assert(VpsSecretStore.Load() == "s3cret" && !SettingsRepository.Get(SettingsRepository.KeyVpsSecret, "").Contains("s3cret"), "Stored protected");
        SettingsRepository.Set(SettingsRepository.KeyVpsSecret, "not-base64-!!");
        Debug.Assert(VpsSecretStore.Load() is null, "Undecryptable is null");
        VpsSecretStore.Clear();
        Debug.Assert(VpsSecretStore.Load() is null, "Cleared");

        var fixtures = Directory.GetFiles(FixtureDir(), "*.json");
        Debug.Assert(fixtures.Length == 8, "All eight fixtures present");
        foreach (var file in fixtures)
        {
            var name = Path.GetFileNameWithoutExtension(file);
            var json = File.ReadAllText(file);
            var parsed = VpsProtocol.ParseByName(name, json);
            Debug.Assert(parsed is not null, "Fixture parses: " + name);
            var back = VpsProtocol.Serialize(parsed);
            using var want = JsonDocument.Parse(json);
            using var got = JsonDocument.Parse(back);
            Debug.Assert(JsonEq(want.RootElement, got.RootElement), "Fixture round-trips: " + name + " => " + back);
        }
        var req = (Req)VpsProtocol.ParseByName("req", File.ReadAllText(Path.Combine(FixtureDir(), "req.json")));
        Debug.Assert(req.Identity.Role == "child" && req.Identity.ChildSid == "S-1-5-21-1-2-3-1001" && req.Identity.DeviceId == "d1", "Identity fields");
        Debug.Assert(Encoding.UTF8.GetString(req.Body!) == "{\"minutes\":15}", "Body decodes from base64");
        Debug.Assert(JsonDocument.Parse(VpsProtocol.Serialize(req)).RootElement.GetProperty("identity").GetProperty("childSid").GetString() == "S-1-5-21-1-2-3-1001", "Serialises camelCase");
        Debug.Assert(((Welcome)VpsProtocol.ParseByName("welcome", File.ReadAllText(Path.Combine(FixtureDir(), "welcome.json")))).ServerTime == 1796000000, "Unix seconds");

        Debug.Assert(SettingsRepository.Get(SettingsRepository.KeyVpsNotifyNewSession, "true") == "true" && SettingsRepository.IsVpsNotifyNewSessionEnabled(), "Notify default on");
        Debug.Assert(!SettingsRepository.IsLinkApprovalRequired() && !SettingsRepository.IsVpsEnabled(), "Defaults off");
        foreach (var e in new[] { "VPS_CONNECTED", "VPS_DISCONNECTED", "DEVICE_LINKED", "DEVICE_REVOKED", "ADMIN_VPS_SESSION" })
            Debug.Assert(Enum.IsDefined(typeof(EventType), e), "EventType " + e);
        using (var conn = DatabaseManager.CreateConnection())
        {
            foreach (var table in new[] { "admin_sessions", "applied_queue" })
            {
                using var cmd = conn.CreateCommand();
                cmd.CommandText = $"SELECT COUNT(*) FROM pragma_table_info('{table}')";
                Debug.Assert(Convert.ToInt32(cmd.ExecuteScalar()) >= 3, "Table " + table);
            }
        }

        PairingChecks();
        Console.WriteLine("✅ VPS Core Passed.");
    }

    private static void PairingChecks()
    {
        Debug.Assert(!VpsPairing.TryNormalizeUrl("http://pc.example.com", out _), "http refused");
        Debug.Assert(!VpsPairing.TryNormalizeUrl("ftp://localhost", out _) && !VpsPairing.TryNormalizeUrl("not a url", out _), "Bad urls refused");
        Debug.Assert(!VpsPairing.TryNormalizeUrl("http://127.0.0.1:8443", out _), "http to a bare IP refused");
        Debug.Assert(VpsPairing.TryNormalizeUrl("https://pc.example.com/", out var n) && n == "https://pc.example.com", "https normalised");
        Debug.Assert(VpsPairing.TryNormalizeUrl("http://localhost:8443", out n) && n == "http://localhost:8443", "localhost http ok");

        var prefix = $"http://localhost:{FreePort()}/";
        using var listener = new HttpListener();
        listener.Prefixes.Add(prefix);
        listener.Start();
        string? seenBody = null;
        var serve = Task.Run(() =>
        {
            for (var i = 0; i < 3; i++)
            {
                var ctx = listener.GetContext();
                using var reader = new StreamReader(ctx.Request.InputStream);
                var body = reader.ReadToEnd();
                var good = ctx.Request.Url!.AbsolutePath == "/api/pc/pair" && body.Contains("\"GOOD-CODE\"");
                if (good) seenBody = body;
                ctx.Response.StatusCode = i == 2 ? 429 : good ? 200 : 403;
                var bytes = Encoding.UTF8.GetBytes(good ? """{"pc_id":"pc1","pc_secret":"abc123"}""" : "{}");
                ctx.Response.OutputStream.Write(bytes);
                ctx.Response.Close();
            }
        });
        using var http = new HttpClient();
        var bad = VpsPairing.PairAsync(http, prefix, "WRONG", "Rumah", CancellationToken.None).GetAwaiter().GetResult();
        Debug.Assert(!bad.Ok && bad.Error == "rejected" && VpsSecretStore.Load() is null && !SettingsRepository.IsVpsEnabled(), "Wrong code saves nothing");
        var ok = VpsPairing.PairAsync(http, prefix, "GOOD-CODE", "Rumah", CancellationToken.None).GetAwaiter().GetResult();
        Debug.Assert(ok.Ok && VpsSecretStore.Load() == "abc123" && SettingsRepository.IsVpsEnabled()
            && SettingsRepository.Get(SettingsRepository.KeyVpsUrl) == prefix.TrimEnd('/'), "Pair saves url, secret, enabled");
        Debug.Assert(seenBody!.Contains("\"name\":\"Rumah\""), "Pair posts the PC name");
        var limited = VpsPairing.PairAsync(http, prefix, "GOOD-CODE", "Rumah", CancellationToken.None).GetAwaiter().GetResult();
        Debug.Assert(!limited.Ok && limited.Error == "rate_limited", "429 reported");
        serve.GetAwaiter().GetResult();
        listener.Stop();

        var refused = VpsPairing.PairAsync(http, "http://pc.example.com", "X", "Rumah", CancellationToken.None).GetAwaiter().GetResult();
        Debug.Assert(!refused.Ok && refused.Error == "bad_url", "Non-https refused before any request");

        VpsPairing.Disconnect();
        Debug.Assert(VpsSecretStore.Load() is null && !SettingsRepository.IsVpsEnabled(), "Disconnect clears");
    }

    private static int FreePort()
    {
        var l = new System.Net.Sockets.TcpListener(IPAddress.Loopback, 0);
        l.Start();
        var port = ((IPEndPoint)l.LocalEndpoint).Port;
        l.Stop();
        return port;
    }
}
