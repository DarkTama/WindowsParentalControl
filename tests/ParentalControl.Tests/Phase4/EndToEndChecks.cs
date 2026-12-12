using System.Diagnostics;
using System.Net;
using System.Net.Http.Json;
using System.Net.Sockets;
using System.Text;
using System.Text.Json;
using Microsoft.Data.Sqlite;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Vps;
using ParentalControl.Service.Tunnel;
using ParentalControl.Service.Web;
using ParentalControl.Tests.Phase2c;

namespace ParentalControl.Tests.Phase4;

/// <summary>
/// The whole project 4 chain on this PC: the real Go server (dev TLS on localhost), the real tunnel worker and web host, a
/// fake child SID, a virtual passkey for the parent and a plain HttpClient for the child's phone. Skipped when go is missing.
/// </summary>
internal static class EndToEndChecks
{
    private const string KakakSid = "S-1-5-21-999999999-999999999-999999999-8401";
    private const string AdikSid = "S-1-5-21-999999999-999999999-999999999-8402";

    /// <summary>Throws instead of ending the process, so the Go server is stopped and the scratch folder removed first.</summary>
    private static void Check(bool ok, string what)
    {
        if (!ok) throw new InvalidOperationException("End to end: " + what);
    }

    internal sealed record Proc(Process Process, StringBuilder Output);

    public static void Run()
    {
        if (!OnPath("go"))
        {
            Console.WriteLine("skipped: go not found");
            return;
        }
        RunAsync().GetAwaiter().GetResult();
        Console.WriteLine("✅ End To End Passed.");
    }

    private static async Task RunAsync()
    {
        var root = TestPaths.RepoRoot();
        var scratch = Directory.CreateDirectory(Path.Combine(Path.GetTempPath(), "pc-e2e-" + Guid.NewGuid().ToString("N"))).FullName;
        var vpsData = Directory.CreateDirectory(Path.Combine(scratch, "vps")).FullName;
        var port = FreePort();
        var origin = $"https://localhost:{port}";
        var env = new Dictionary<string, string>
        {
            ["PCS_TLS_MODE"] = "dev", ["PCS_DOMAIN"] = "localhost", ["PCS_DATA_DIR"] = vpsData,
            ["PCS_HTTPS_ADDR"] = $"127.0.0.1:{port}", ["PCS_ORIGIN"] = origin, ["PCS_LOG_LEVEL"] = "warn",
        };

        // Build both Go programs into the scratch folder
        var serverExe = Path.Combine(scratch, "pcserver.exe");
        var clientExe = Path.Combine(scratch, "e2eclient.exe");
        foreach (var (exe, pkg) in new[] { (serverExe, "./cmd/pcserver"), (clientExe, "./cmd/e2eclient") })
        {
            var build = Exec("go", ["build", "-o", exe, pkg], new(), Path.Combine(root, "server"), TimeSpan.FromMinutes(5));
            Check(build.Exit == 0, "go build " + pkg + ": " + build.Output);
        }

        var oldInsecure = Environment.GetEnvironmentVariable(VpsPairing.InsecureEnv);
        Environment.SetEnvironmentVariable(VpsPairing.InsecureEnv, "1");
        Phase4Host.Ensure();
        using var dev = new HttpClientHandler { ServerCertificateCustomValidationCallback = (_, _, _, _) => true, AllowAutoRedirect = false, UseCookies = false };
        using var anon = new HttpClient(dev, false) { BaseAddress = new Uri(origin), Timeout = TimeSpan.FromSeconds(20) };
        using var phoneHandler = new HttpClientHandler { ServerCertificateCustomValidationCallback = (_, _, _, _) => true, AllowAutoRedirect = false, UseCookies = true };
        using var phone = new HttpClient(phoneHandler, false) { BaseAddress = new Uri(origin), Timeout = TimeSpan.FromSeconds(20) };
        using var phone2Handler = new HttpClientHandler { ServerCertificateCustomValidationCallback = (_, _, _, _) => true, AllowAutoRedirect = false, UseCookies = true };
        using var phone2 = new HttpClient(phone2Handler, false) { BaseAddress = new Uri(origin), Timeout = TimeSpan.FromSeconds(20) };

        var kakak = UserRepository.Upsert(KakakSid, "E2EKakak", true);
        var adik = UserRepository.Upsert(AdikSid, "E2EAdik", true);
        var today = DateOnly.FromDateTime(DateTime.Now);
        var oldCaller = LinkEndpoints.ResolveCallerSid;
        LinkEndpoints.ResolveCallerSid = _ => KakakSid;
        var oldReload = TunnelWorker.SettingsReload;
        TunnelWorker.SettingsReload = TimeSpan.FromMilliseconds(500);

        Proc? vps = null;
        TunnelWorker? worker = null;
        try
        {
            vps = StartVps(serverExe, env, anon);

            // Pair with a code from `pcserver pair`
            var code = Exec(serverExe, ["pair", "--name", "Rumah"], env, scratch, TimeSpan.FromSeconds(30));
            Check(code.Exit == 0, "pcserver pair: " + code.Output);
            using (var http = VpsPairing.CreateHttpClient(origin))
            {
                var paired = await VpsPairing.PairAsync(http, origin, code.Output.Split('\n')[0].Trim(), "e2e-pc", CancellationToken.None);
                Check(paired.Ok, "The PC pairs with the VPS: " + paired.Error);
            }
            worker = StartWorker();
            WaitFor(() => worker.Connected, "the tunnel connects", 30);
            Check(await StatusAsync(anon, "/api/admin/vps/status") == 401, "An anonymous caller has no VPS status");

            // 1. No identity: the unlinked page
            var bare = await anon.GetAsync("/request");
            Check((int)bare.StatusCode is 302 or 200 && (await FollowAsync(anon, bare)).Contains("unlinked", StringComparison.Ordinal), "No identity: the unlinked page");
            var rootVisit = await anon.GetAsync("/");
            Check(rootVisit.StatusCode == HttpStatusCode.Found && rootVisit.Headers.Location?.OriginalString == "/v/unlinked.html", "GET / with no cookie ends at /v/unlinked.html, not the child portal");
            var unlinkedPage = await (await anon.GetAsync("/v/unlinked.html")).Content.ReadAsStringAsync();
            Check(unlinkedPage.Contains("scanBtn", StringComparison.Ordinal) && unlinkedPage.Contains("codeForm", StringComparison.Ordinal), "The unlinked page can scan and take a code");
            Check(await StatusAsync(anon, "/api/agent/status") == 404, "The agent API is not reachable through the VPS");

            // 2. Link a child's phone (the Agent API plays the Agent; the fake SID plays the Windows account)
            var link = await StartLinkAsync();
            var token = link.Url[(link.Url.IndexOf('#') + 1)..];
            Check(link.Url.StartsWith(origin + "/link#", StringComparison.Ordinal), "The link points at the VPS origin: " + link.Url);
            var peek = await phone.PostAsJsonAsync("/api/vps/link/peek", new { token }, Same(phone, origin));
            Check(peek.IsSuccessStatusCode && (await peek.Content.ReadAsStringAsync()).Contains("E2EKakak"), "The phone sees whose account it would join");
            await RedeemAsync(phone, origin, token, "Pixel test");
            var state = await GetJsonAsync(phone, "/api/request/state");
            Check(state.GetProperty("username").GetString() == "E2EKakak" && state.GetProperty("viaVps").GetBoolean() && !state.GetProperty("pcOffline").GetBoolean(), "The linked portal: Kakak, via the VPS, PC on");
            var sibling = await GetJsonAsync(phone, "/api/request/state?user=E2EAdik");
            Check(sibling.GetProperty("username").GetString() == "E2EKakak", "Sibling impersonation by ?user= fails");
            Check((await phone.GetAsync("/api/admin/dashboard")).StatusCode == HttpStatusCode.Unauthorized, "A child's device cannot reach the admin API");
            Check(EventWait(EventType.DEVICE_LINKED, "Pixel test"), "The PC was told: DEVICE_LINKED");
            var agentState = (await GetJsonAsync(phone, "/api/agent/link/status", local: true)).ToString();
            Check(agentState.Contains("\"linked\"", StringComparison.Ordinal), "The Agent sees the link finish: " + agentState);
            var again = await phone2.PostAsJsonAsync("/api/vps/link/redeem", new { token, deviceName = "Twice" }, Same(phone2, origin));
            Check(!again.IsSuccessStatusCode, "A redeemed token cannot be used a second time");

            // 3. The parent: virtual passkey, enrol, sign in, the admin facade
            var invite = Exec(serverExe, ["admin-invite"], env, scratch, TimeSpan.FromSeconds(30));
            Check(invite.Exit == 0, "pcserver admin-invite: " + invite.Output);
            var admin = new AdminClient(clientExe, origin, Path.Combine(scratch, "admin.json"));
            var enrol = admin.Enrol(invite.Output.Split('\n')[0].Trim());
            Check(enrol.Exit == 0, "Passkey enrol: " + enrol.Output);
            var answers = admin.Script("GET /auth/session", "GET /api/admin/devices", "GET /api/admin/passkeys", "GET /api/admin/vps/status", "GET /api/admin/dashboard");
            Check(answers[0].Contains("200") && answers[0].Contains("\"signedIn\":true"), "Passkey login signs in: " + answers[0]);
            Check(answers[1].Contains("-> 200") && answers[1].Contains("Pixel test") && answers[1].Contains("E2EKakak"), "The facade lists the linked phone: " + answers[1]);
            Check(answers[2].Contains("-> 200") && answers[2].Contains("E2E virtual phone"), "The facade lists the passkey: " + answers[2]);
            Check(answers[3].Contains("\"connected\":true"), "The facade says the VPS is connected: " + answers[3]);
            Check(answers[4].Contains("-> 200") && answers[4].Contains("newDevices"), "The dashboard comes through the tunnel: " + answers[4][..Math.Min(160, answers[4].Length)]);
            var deviceId = JsonDocument.Parse(answers[1][(answers[1].IndexOf("-> 200 ", StringComparison.Ordinal) + 7)..]).RootElement.EnumerateArray()
                .First(d => d.GetProperty("name").GetString() == "Pixel test").GetProperty("id").GetString()!;

            // 4. Revoke the phone from the parent's side
            var revoked = admin.Script($"POST /api/admin/devices/revoke {{\"id\":\"{deviceId}\"}}");
            Check(revoked[0].Contains("-> 200"), "Revoke through the facade: " + revoked[0]);
            Check((await phone.GetAsync("/api/request/state")).StatusCode == HttpStatusCode.Unauthorized, "Revoked: the next request is 401");
            Check(EventWait(EventType.DEVICE_REVOKED, null), "The PC learned of the revoke");

            // 5. A new phone, then the PC goes off
            // ...linked by the 6-digit code this time (the phone that cannot scan)
            var link2 = await StartLinkAsync();
            Check(link2.Code is { Length: 6 } && link2.Code.All(char.IsAsciiDigit), "The Agent API carries the 6-digit code back: " + link2.Code);
            var wrongCode = link2.Code == "000000" ? "000001" : "000000";
            Check((await phone2.PostAsJsonAsync("/api/vps/link/peek", new { code = wrongCode }, Same(phone2, origin))).StatusCode == HttpStatusCode.NotFound, "A wrong code is just invalid");
            var codePeek = await phone2.PostAsJsonAsync("/api/vps/link/peek", new { code = link2.Code }, Same(phone2, origin));
            Check(codePeek.IsSuccessStatusCode && (await codePeek.Content.ReadAsStringAsync()).Contains("E2EKakak", StringComparison.Ordinal), "The code names the child");
            var codeRedeem = await phone2.PostAsJsonAsync("/api/vps/link/redeem", new { code = link2.Code, deviceName = "Second phone" }, Same(phone2, origin));
            Check(codeRedeem.IsSuccessStatusCode, "The phone links by code: " + (int)codeRedeem.StatusCode);
            var tokenAfterCode = await phone.PostAsJsonAsync("/api/vps/link/redeem", new { token = link2.Url[(link2.Url.IndexOf('#') + 1)..], deviceName = "Late" }, Same(phone, origin));
            Check(!tokenAfterCode.IsSuccessStatusCode, "Using the code spent the token too");
            Check((await GetJsonAsync(phone2, "/api/request/state")).GetProperty("username").GetString() == "E2EKakak", "The second phone is linked");
            await worker.StopAsync(CancellationToken.None);
            worker = null;
            WaitFor(() => PhoneSaysOffline(phone2).GetAwaiter().GetResult(), "the VPS notices the PC is off", 30);
            var offlineState = await GetJsonAsync(phone2, "/api/request/state");
            Check(offlineState.GetProperty("pcOffline").GetBoolean(), "PC off: the portal's offline state");
            var offPage = await phone2.GetAsync("/request");
            Check(offPage.StatusCode == HttpStatusCode.Found && offPage.Headers.Location?.OriginalString == "/chat#/fam", "PC off: /request is the app's Waktu tab, which shows the PC-off state itself");
            var ask = await phone2.PostAsJsonAsync("/api/request", new { requestType = "extension", minutes = 10, reason = "E2E homework", username = "E2EAdik" }, Same(phone2, origin));
            Check(ask.StatusCode == HttpStatusCode.Accepted, "PC off: the ask is queued (" + (int)ask.StatusCode + ")");
            var second = await phone2.PostAsJsonAsync("/api/request", new { requestType = "extension", minutes = 5, reason = "again" }, Same(phone2, origin));
            Check(second.StatusCode == HttpStatusCode.Conflict, "PC off: a second ask is refused");
            Check(admin.Script("GET /api/admin/dashboard")[0].Contains("503"), "PC off: the admin API says so");
            Check(GraceRequestRepository.GetTodayRequestCount(kakak.Id, today) == 0 && GraceRequestRepository.GetTodayRequestCount(adik.Id, today) == 0, "Nothing was created while the PC was off");
            Check(VpsQuery(vpsData, "SELECT COUNT(*) FROM queue WHERE status = 'queued'") == 1, "One ask waits on the VPS");

            // 6. PC back on: the ask is applied once
            worker = StartWorker();
            WaitFor(() => worker.Connected, "the tunnel reconnects", 30);
            WaitFor(() => VpsQuery(vpsData, "SELECT COUNT(*) FROM queue WHERE status = 'applied'") == 1, "the queued ask is applied", 30,
                () => "queue rows: " + VpsText(vpsData, "SELECT group_concat(status || ':' || ifnull(code,'') || ':' || payload, ',') FROM queue") + "; requests: " + GraceRequestRepository.GetTodayRequestCount(kakak.Id, today));
            Check(GraceRequestRepository.GetTodayRequestCount(kakak.Id, today) == 1 && GraceRequestRepository.GetTodayRequestCount(adik.Id, today) == 0, "The ask became one request, for the linked child (not the name in the body)");
            Thread.Sleep(1500);
            Check(GraceRequestRepository.GetTodayRequestCount(kakak.Id, today) == 1 && VpsQuery(vpsData, "SELECT COUNT(*) FROM queue") == 1, "Still once after the tunnel settled");

            // 7. The tunnel comes back by itself after the VPS process is killed
            StopProc(vps);
            vps = null;
            WaitFor(() => !worker.Connected, "the PC notices the VPS is gone", 30);
            vps = StartVps(serverExe, env, anon);
            WaitFor(() => worker.Connected, "the tunnel reconnects after the VPS restarted", 90);
            Check((await GetJsonAsync(phone2, "/api/request/state")).GetProperty("viaVps").GetBoolean(), "After a VPS restart the phone is still linked");
            Check(admin.Script("GET /api/admin/vps/status")[0].Contains("\"connected\":true"), "The facade says connected again");
        }
        finally
        {
            try { if (worker != null) worker.StopAsync(CancellationToken.None).GetAwaiter().GetResult(); } catch { }
            StopProc(vps);
            LinkEndpoints.ResolveCallerSid = oldCaller;
            TunnelWorker.SettingsReload = oldReload;
            VpsPairing.Disconnect();
            SettingsRepository.Set(SettingsRepository.KeyVpsUrl, "");
            UserRepository.DeleteBySid(KakakSid);
            UserRepository.DeleteBySid(AdikSid);
            Environment.SetEnvironmentVariable(VpsPairing.InsecureEnv, oldInsecure);
            Phase4Host.Stop();
            try { Directory.Delete(scratch, true); } catch { }
        }
    }

    // ---- the pieces ----

    internal static TunnelWorker StartWorker()
    {
        var worker = new TunnelWorker(Phase4Host.Tracker, Phase4Host.Telegram, Phase4Host.Logger);
        worker.StartAsync(CancellationToken.None).GetAwaiter().GetResult();
        return worker;
    }

    internal static Proc StartVps(string exe, Dictionary<string, string> env, HttpClient anon)
    {
        var proc = Spawn(exe, [], env);
        for (var i = 0; i < 100; i++)
        {
            if (proc.Process.HasExited) throw new InvalidOperationException("pcserver exited: " + proc.Output);
            try { if (anon.GetAsync("/healthz").GetAwaiter().GetResult().IsSuccessStatusCode) return proc; }
            catch (HttpRequestException) { }
            Thread.Sleep(100);
        }
        throw new InvalidOperationException("pcserver did not start: " + proc.Output);
    }

    internal sealed record LinkAnswer(string Url, string? Code);

    /// <summary>The Agent's "Hubungkan HP", on the PC's own loopback API.</summary>
    internal static async Task<LinkAnswer> StartLinkAsync()
    {
        var r = await Phase4Host.Http.PostAsync("/api/agent/link/start", new StringContent("{}", Encoding.UTF8, "application/json"));
        var text = await r.Content.ReadAsStringAsync();
        Check(r.IsSuccessStatusCode, "Agent link.start: " + (int)r.StatusCode + " " + text);
        var json = JsonDocument.Parse(text).RootElement;
        return new LinkAnswer(json.GetProperty("url").GetString()!, json.TryGetProperty("code", out var c) && c.ValueKind == JsonValueKind.String ? c.GetString() : null);
    }

    internal static async Task RedeemAsync(HttpClient phone, string origin, string token, string name)
    {
        var r = await phone.PostAsJsonAsync("/api/vps/link/redeem", new { token, deviceName = name }, Same(phone, origin));
        Check(r.IsSuccessStatusCode, "The phone redeems the link: " + (int)r.StatusCode + " " + await r.Content.ReadAsStringAsync());
    }

    /// <summary>The same-origin header a browser adds to a POST.</summary>
    internal static JsonSerializerOptions? Same(HttpClient client, string origin)
    {
        client.DefaultRequestHeaders.Remove("Origin");
        client.DefaultRequestHeaders.Add("Origin", origin);
        return null;
    }

    internal static async Task<JsonElement> GetJsonAsync(HttpClient client, string path, bool local = false)
    {
        var http = local ? Phase4Host.Http : client;
        var r = await http.GetAsync(path);
        var text = await r.Content.ReadAsStringAsync();
        Check(r.IsSuccessStatusCode, $"GET {path}: {(int)r.StatusCode} {text}");
        return JsonDocument.Parse(text).RootElement.Clone();
    }

    private static async Task<bool> PhoneSaysOffline(HttpClient phone)
    {
        var r = await phone.GetAsync("/api/request/state");
        var text = await r.Content.ReadAsStringAsync();
        return r.IsSuccessStatusCode && text.Contains("\"pcOffline\":true", StringComparison.Ordinal);
    }

    private static async Task<int> StatusAsync(HttpClient client, string path) => (int)(await client.GetAsync(path)).StatusCode;

    private static async Task<string> FollowAsync(HttpClient client, HttpResponseMessage first)
    {
        var r = first;
        for (var i = 0; i < 4 && (int)r.StatusCode is 301 or 302 or 303 or 307 && r.Headers.Location != null; i++)
            r = await client.GetAsync(r.Headers.Location);
        return await r.Content.ReadAsStringAsync();
    }

    internal static bool EventWait(EventType type, string? details)
    {
        for (var i = 0; i < 100; i++)
        {
            if (EventRepository.GetEvents(DateTime.Now.AddMinutes(-10), DateTime.Now.AddMinutes(1))
                .Any(e => e.EventType == type && (details == null || e.Details == details))) return true;
            Thread.Sleep(100);
        }
        return false;
    }

    internal static void WaitFor(Func<bool> condition, string what, int seconds, Func<string>? detail = null)
    {
        for (var i = 0; i < seconds * 10 && !condition(); i++) Thread.Sleep(100);
        Check(condition(), "Timed out waiting: " + what + (detail == null ? "" : " (" + detail() + ")"));
    }

    /// <summary>A number from the VPS database, read while the server is running.</summary>
    internal static long VpsQuery(string dataDir, string sql)
    {
        using var c = new SqliteConnection($"Data Source={Path.Combine(dataDir, "pcserver.db")};Mode=ReadOnly");
        c.Open();
        using var cmd = c.CreateCommand();
        cmd.CommandText = sql;
        return Convert.ToInt64(cmd.ExecuteScalar());
    }

    internal static string VpsText(string dataDir, string sql)
    {
        using var c = new SqliteConnection($"Data Source={Path.Combine(dataDir, "pcserver.db")};Mode=ReadOnly");
        c.Open();
        using var cmd = c.CreateCommand();
        cmd.CommandText = sql;
        return cmd.ExecuteScalar()?.ToString() ?? "";
    }

    internal sealed class AdminClient(string exe, string origin, string state)
    {
        public string Exe => exe;
        public string Origin => origin;
        public string State => state;

        public (int Exit, string Output) Enrol(string invite) => Exec(exe, ["-origin", origin, "-state", state, "enrol", invite], new(), Path.GetDirectoryName(exe)!, TimeSpan.FromSeconds(60));

        /// <summary>One sign-in, then one answer line per request line.</summary>
        public string[] Script(params string[] lines)
        {
            var result = Exec(exe, ["-origin", origin, "-state", state, "script"], new(), Path.GetDirectoryName(exe)!, TimeSpan.FromSeconds(60), string.Join('\n', lines) + "\n");
            Check(result.Exit == 0, "e2eclient script: " + result.Output);
            return result.Output.Split('\n', StringSplitOptions.RemoveEmptyEntries).Select(l => l.TrimEnd('\r')).ToArray();
        }
    }

    // ---- processes ----

    internal static bool OnPath(string tool)
    {
        try { return Exec(tool, ["version"], new(), Environment.CurrentDirectory, TimeSpan.FromSeconds(20)).Exit == 0; }
        catch (System.ComponentModel.Win32Exception) { return false; }
    }

    private static ProcessStartInfo Info(string exe, IEnumerable<string> args, Dictionary<string, string> env, string? cwd)
    {
        var info = new ProcessStartInfo(exe) { UseShellExecute = false, RedirectStandardOutput = true, RedirectStandardError = true, RedirectStandardInput = true, CreateNoWindow = true };
        foreach (var a in args) info.ArgumentList.Add(a);
        if (cwd != null) info.WorkingDirectory = cwd;
        foreach (var (k, v) in env) info.Environment[k] = v;
        return info;
    }

    internal static (int Exit, string Output) Exec(string exe, IEnumerable<string> args, Dictionary<string, string> env, string cwd, TimeSpan limit, string? stdin = null)
    {
        using var p = Process.Start(Info(exe, args, env, cwd))!;
        var err = p.StandardError.ReadToEndAsync();
        if (stdin != null) p.StandardInput.Write(stdin);
        p.StandardInput.Close();
        var outText = p.StandardOutput.ReadToEndAsync();
        if (!p.WaitForExit(limit)) { try { p.Kill(true); } catch { } return (-1, "timed out"); }
        return (p.ExitCode, (outText.GetAwaiter().GetResult() + err.GetAwaiter().GetResult()).Replace("\r\n", "\n"));
    }

    internal static Proc Spawn(string exe, IEnumerable<string> args, Dictionary<string, string> env)
    {
        var p = Process.Start(Info(exe, args, env, Path.GetDirectoryName(exe)))!;
        var output = new StringBuilder();
        p.OutputDataReceived += (_, e) => { lock (output) output.AppendLine(e.Data); };
        p.ErrorDataReceived += (_, e) => { lock (output) output.AppendLine(e.Data); };
        p.BeginOutputReadLine();
        p.BeginErrorReadLine();
        return new Proc(p, output);
    }

    internal static void StopProc(Proc? proc)
    {
        if (proc == null) return;
        try { if (!proc.Process.HasExited) proc.Process.Kill(true); proc.Process.WaitForExit(5000); } catch { }
        proc.Process.Dispose();
    }

    internal static int FreePort()
    {
        var probe = new TcpListener(IPAddress.Loopback, 0);
        probe.Start();
        var port = ((IPEndPoint)probe.LocalEndpoint).Port;
        probe.Stop();
        return port;
    }
}
