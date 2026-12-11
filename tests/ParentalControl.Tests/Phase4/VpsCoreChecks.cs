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
    // Used when the Go fixtures are not on disk yet; the same shapes as the spec's protocol table.
    private static readonly Dictionary<string, string> Samples = new()
    {
        ["hello"] = """{"v":1,"appVersion":"2.0.0","children":[{"sid":"S-1-5-21-1-2-3-1001","name":"Budi"}]}""",
        ["welcome"] = """{"v":1,"serverTime":"2026-12-12T10:00:00Z","queued":2}""",
        ["req"] = """{"id":"r1","method":"POST","path":"/api/request","query":"a=1","headers":{"content-type":"application/json"},"body":"e30=","identity":{"role":"child","childSid":"S-1-5-21-1-2-3-1001","deviceId":"d1"}}""",
        ["res"] = """{"id":"r1","status":200,"headers":{"content-type":"application/json"},"body":"e30="}""",
        ["call"] = """{"id":"c1","op":"devices.list","args":{"childSid":"S-1"}}""",
        ["reply"] = """{"id":"c1","ok":true,"data":{"devices":[]},"error":null}""",
        ["queue"] = """{"seq":7,"childSid":"S-1-5-21-1-2-3-1001","kind":"request","payload":{"minutes":15},"createdAt":"2026-12-12T10:00:00Z"}""",
        ["ack"] = """{"seq":7,"result":"applied","code":"ok"}""",
    };

    private static string? FixtureDir()
    {
        var dir = Path.Combine(TestPaths.RepoRoot(), "server", "internal", "tunnel", "testdata", "protocol");
        return Directory.Exists(dir) ? dir : null;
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

        var fixtureDir = FixtureDir();
        var names = fixtureDir is null ? Samples.Keys.ToList() : Directory.GetFiles(fixtureDir, "*.json").Select(Path.GetFileNameWithoutExtension).Select(n => n!).ToList();
        if (fixtureDir is null) Console.WriteLine("ℹ️ Go fixtures not on disk; using built-in samples.");
        foreach (var name in names)
        {
            var json = fixtureDir is null ? Samples[name] : File.ReadAllText(Path.Combine(fixtureDir, name + ".json"));
            var parsed = VpsProtocol.ParseByName(name, json);
            Debug.Assert(parsed is not null, "Fixture parses: " + name);
        }
        var req = (Req)VpsProtocol.ParseByName("req", Samples["req"]);
        Debug.Assert(req.Identity.Role == "child" && req.Identity.ChildSid == "S-1-5-21-1-2-3-1001" && req.Identity.DeviceId == "d1", "Identity fields");
        Debug.Assert(JsonDocument.Parse(VpsProtocol.Serialize(req)).RootElement.GetProperty("identity").GetProperty("childSid").GetString() == "S-1-5-21-1-2-3-1001", "Serialises camelCase");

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
                var bytes = Encoding.UTF8.GetBytes(good ? """{"pcId":"pc1","secret":"abc123"}""" : "{}");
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
