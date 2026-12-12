using System.Diagnostics;
using System.Text;
using System.Text.Json;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Vps;
using ParentalControl.Service.Tunnel;
using ParentalControl.Service.Web;

namespace ParentalControl.Tests.Phase4;

/// <summary>The tunnel client against an in-test WebSocket fake: replay rules, backoff, calls both ways, hello, events.</summary>
internal static class TunnelChecks
{
    public static void Run()
    {
        // Backoff and addresses
        Debug.Assert(Enumerable.Range(0, 50).All(_ => TunnelWorker.Backoff(1) is >= 1000 and <= 2000) && TunnelWorker.Backoff(20) <= 60000 && TunnelWorker.Backoff(20) >= 60000, "Backoff bounded, starts at 1 s, ends at 60 s");
        Debug.Assert(TunnelWorker.Backoff(3) >= 4000 && TunnelWorker.Backoff(3) <= 5000, "Backoff doubles");
        Debug.Assert(TunnelWorker.TunnelUri("https://pc.example.com", null)!.ToString() == "wss://pc.example.com/tunnel", "https becomes wss on /tunnel");
        Debug.Assert(TunnelWorker.TunnelUri("https://pc.example.com:8443/", "/t2")!.ToString() == "wss://pc.example.com:8443/t2", "Port and custom path kept");
        Debug.Assert(TunnelWorker.TunnelUri("http://localhost:9", null)!.Scheme == "ws" && TunnelWorker.TunnelUri("http://pc.example.com", null) == null && TunnelWorker.TunnelUri("", null) == null, "Plain ws only for localhost");

        // Replay: what is not allow-listed never reaches Kestrel
        var seen = 0;
        var local = new TunnelReplay("http://127.0.0.1:1", (m, _) =>
        {
            seen++;
            return Task.FromResult(new HttpResponseMessage(System.Net.HttpStatusCode.OK) { Content = new StringContent("ok") });
        });
        Res Replay(string method, string path, byte[]? body = null) =>
            local.HandleAsync(new Req("1", method, path, "", null, body, new TunnelIdentity("admin")), CancellationToken.None).GetAwaiter().GetResult();
        Debug.Assert(Replay("GET", "/api/agent/status").Status == 404 && seen == 0, "Not allow-listed: answered 404 without calling Kestrel");
        Debug.Assert(Replay("GET", "/admin/../api/agent/status").Status == 404 && Replay("GET", "/api/agentx").Status == 404 && seen == 0, "Traversal and look-alikes never reach Kestrel");
        Debug.Assert(Replay("TRACE", "/request").Status == 405 && Replay("POST", "/api/request", new byte[VpsProtocol.MaxBodyBytes + 1]).Status == 413 && seen == 0, "Odd method and oversize body refused");
        Debug.Assert(Replay("GET", "/request").Status == 200 && seen == 1, "An allow-listed path is replayed");
        var big = new TunnelReplay("http://127.0.0.1:1", (m, _) => Task.FromResult(new HttpResponseMessage(System.Net.HttpStatusCode.OK) { Content = new ByteArrayContent(new byte[VpsProtocol.MaxBodyBytes + 1]) }));
        Debug.Assert(big.HandleAsync(new Req("2", "GET", "/request", "", null, null, new TunnelIdentity("anon")), CancellationToken.None).GetAwaiter().GetResult().Status == 502, "An answer over 4 MiB becomes a 502");
        HttpRequestMessage? sent = null;
        var spy = new TunnelReplay("http://127.0.0.1:1", (m, _) => { sent = m; return Task.FromResult(new HttpResponseMessage(System.Net.HttpStatusCode.OK)); });
        spy.HandleAsync(new Req("3", "GET", "/request", "a=1", new() { ["cookie"] = "x=1", ["authorization"] = "Bearer y", ["x-pc-tunnel"] = "evil", ["accept-language"] = "id" }, null, new TunnelIdentity("child", "S-1", "d")), CancellationToken.None).GetAwaiter().GetResult();
        Debug.Assert(sent != null && !sent.Headers.Contains("cookie") && !sent.Headers.Contains("authorization") && sent.Headers.GetValues("X-PC-Tunnel").Single() == TunnelGate.Secret
            && sent.Headers.Contains("accept-language") && sent.RequestUri!.Query == "?a=1" && TunnelGate.ParseIdentity(sent.Headers.GetValues("X-PC-Identity").Single()).ChildSid == "S-1", "Only safe headers go through; the proof and identity are the gate's");

        // The worker against the fake VPS
        Phase4Host.Ensure();
        var kakak = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-8201", "Kakak", true);
        var oldReload = TunnelWorker.SettingsReload;
        TunnelWorker.SettingsReload = TimeSpan.FromMilliseconds(300);
        using var vps = new FakeVps();
        using var cts = new CancellationTokenSource();
        var worker = new TunnelWorker(Phase4Host.Tracker, Phase4Host.Telegram, Phase4Host.Logger);
        try
        {
            VpsSecretStore.Save("secret-one");
            SettingsRepository.Set(SettingsRepository.KeyVpsUrl, vps.Url);
            SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, "true");

            // Facade before connecting
            var status = ViaTunnel("GET", "/api/admin/devices", new TunnelIdentity("admin"), null);
            Debug.Assert(status.Status == 503 && Encoding.UTF8.GetString(status.Body!).Contains("vps.offline"), "Not connected: 503 vps.offline");
            Debug.Assert(ViaTunnel("GET", "/api/admin/devices", new TunnelIdentity("child", kakak.Sid, "d"), null).Status == 401 && ViaTunnel("GET", "/api/admin/vps/status", new TunnelIdentity("anon"), null).Status == 401, "The facade needs the admin identity");

            worker.StartAsync(cts.Token).GetAwaiter().GetResult();
            Debug.Assert(vps.Accept(TimeSpan.FromSeconds(15)) != null, "The worker connects out");
            Debug.Assert(vps.LastAuthorization == "Bearer secret-one", "Bearer secret sent");
            var hello = vps.Next("hello", TimeSpan.FromSeconds(10));
            Debug.Assert(hello is { } h && h.GetProperty("v").GetInt32() == 1 && h.GetProperty("children").EnumerateArray().Any(c => c.GetProperty("sid").GetString() == kakak.Sid && c.GetProperty("name").GetString() == "Kakak"), "Hello lists the restricted children");
            vps.Send(new Welcome(1, DateTimeOffset.UtcNow.ToUnixTimeSeconds(), 0));
            WaitFor(() => worker.Connected, "connected after welcome");
            Debug.Assert(EventRepository.GetEvents(DateTime.Now.AddMinutes(-5), DateTime.Now.AddMinutes(1)).Count(e => e.EventType == EventType.VPS_CONNECTED) == 1, "VPS_CONNECTED logged once");

            // VPS asks for a page: replayed with the identity, answered with a res
            vps.Send(new Req("r1", "GET", "/api/request/state", "user=Zed", null, null, new TunnelIdentity("child", kakak.Sid, "d1")));
            var res = vps.Next("res", TimeSpan.FromSeconds(10));
            Debug.Assert(res is { } r && r.GetProperty("id").GetString() == "r1" && r.GetProperty("status").GetInt32() == 200
                && Encoding.UTF8.GetString(Convert.FromBase64String(r.GetProperty("body").GetString()!)).Contains("\"Kakak\""), "A forwarded request is answered for the linked child");
            vps.Send(new Req("r2", "GET", "/api/agent/status", "", null, null, new TunnelIdentity("admin")));
            Debug.Assert(vps.Next("res", TimeSpan.FromSeconds(10)) is { } r2 && r2.GetProperty("status").GetInt32() == 404, "An agent path from the VPS is answered 404");

            // Facade while connected: the PC asks, the VPS answers
            var answer = System.Threading.Tasks.Task.Run(() => ViaTunnel("GET", "/api/admin/devices", new TunnelIdentity("admin"), null));
            var call = vps.Next("call", TimeSpan.FromSeconds(10));
            Debug.Assert(call is { } c && c.GetProperty("op").GetString() == "devices.list", "devices.list goes to the VPS");
            vps.Send(new Reply(call!.Value.GetProperty("id").GetString()!, true, JsonDocument.Parse("""[{"id":"d1","name":"Phone"}]""").RootElement.Clone()));
            Debug.Assert(answer.Wait(10000) && answer.Result.Status == 200 && Encoding.UTF8.GetString(answer.Result.Body!).Contains("Phone"), "The list comes back through the facade");

            var revoke = System.Threading.Tasks.Task.Run(() => ViaTunnel("POST", "/api/admin/devices/revoke", new TunnelIdentity("admin"), """{"id":"d1"}"""));
            var revokeCall = vps.Next("call", TimeSpan.FromSeconds(10));
            Debug.Assert(revokeCall is { } rc && rc.GetProperty("op").GetString() == "devices.revoke" && rc.GetProperty("args").GetProperty("id").GetString() == "d1", "revoke sends the id");
            vps.Send(new Reply(revokeCall!.Value.GetProperty("id").GetString()!, false, null, "not_found"));
            Debug.Assert(revoke.Wait(10000) && revoke.Result.Status == 502 && Encoding.UTF8.GetString(revoke.Result.Body!).Contains("vps.not_found"), "A VPS error surfaces as its code");
            Debug.Assert(ViaTunnel("POST", "/api/admin/devices/revoke", new TunnelIdentity("admin"), "{}").Status == 400, "Revoke without an id is refused before the tunnel");
            Debug.Assert(Encoding.UTF8.GetString(ViaTunnel("GET", "/api/admin/vps/status", new TunnelIdentity("admin"), null).Body!).Contains("\"connected\":true"), "Status says connected");

            // VPS to PC calls
            vps.Send(new Call("n-1", "device.linked", JsonDocument.Parse($$"""{"childSid":"{{kakak.Sid}}","childName":"Kakak","deviceId":"d9","deviceName":"Pixel 8","pending":false}""").RootElement.Clone()));
            Debug.Assert(vps.Next("reply", TimeSpan.FromSeconds(10)) is { } lr && lr.GetProperty("ok").GetBoolean(), "device.linked is acknowledged");
            Debug.Assert(EventRepository.GetEvents(DateTime.Now.AddMinutes(-5), DateTime.Now.AddMinutes(1)).Any(e => e.EventType == EventType.DEVICE_LINKED && e.Details == "Pixel 8" && e.UserSid == kakak.Sid), "DEVICE_LINKED event written");
            Debug.Assert(Encoding.UTF8.GetString(ViaTunnel("GET", "/api/admin/dashboard", new TunnelIdentity("admin"), null).Body!).Contains("\"newDevices\":[{") , "Dashboard carries newDevices");
            vps.Send(new Call("n-2", "device.revoked", JsonDocument.Parse($$"""{"childSid":"{{kakak.Sid}}","deviceId":"d9","deviceName":"Pixel 8"}""").RootElement.Clone()));
            vps.Next("reply", TimeSpan.FromSeconds(10));
            Debug.Assert(EventRepository.GetEvents(DateTime.Now.AddMinutes(-5), DateTime.Now.AddMinutes(1)).Any(e => e.EventType == EventType.DEVICE_REVOKED), "DEVICE_REVOKED event written");
            SettingsRepository.Set(SettingsRepository.KeyVpsNotifyNewSession, "true");
            vps.Send(new Call("n-3", "admin.session.started", JsonDocument.Parse("""{"remember":true,"ip":"203.0.113.9"}""").RootElement.Clone()));
            vps.Next("reply", TimeSpan.FromSeconds(10));
            Debug.Assert(EventRepository.GetEvents(DateTime.Now.AddMinutes(-5), DateTime.Now.AddMinutes(1)).Any(e => e.EventType == EventType.ADMIN_VPS_SESSION), "ADMIN_VPS_SESSION event written");
            vps.Send(new Call("n-4", "no.such.op", null));
            Debug.Assert(vps.Next("reply", TimeSpan.FromSeconds(10)) is { } ur && !ur.GetProperty("ok").GetBoolean() && ur.GetProperty("error").GetString() == "unsupported_op", "Unknown op is refused by name");
            Debug.Assert(PendingNotificationRepository.GetPending(50).Count == 0, "No Telegram chat configured: nothing is queued");

            // Hello is resent when the children change
            var adik = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-8202", "Adik", true);
            var again = vps.Next("hello", TimeSpan.FromSeconds(10));
            Debug.Assert(again is { } h2 && h2.GetProperty("children").GetArrayLength() >= 2, "Hello resent with the new child");
            UserRepository.DeleteBySid(adik.Sid);

            // Disconnect: the event is logged once and the facade is offline again
            vps.Socket!.Abort();
            WaitFor(() => !worker.Connected, "disconnected");
            Debug.Assert(EventRepository.GetEvents(DateTime.Now.AddMinutes(-5), DateTime.Now.AddMinutes(1)).Count(e => e.EventType == EventType.VPS_DISCONNECTED) == 1, "VPS_DISCONNECTED logged once");
            Debug.Assert(ViaTunnel("GET", "/api/admin/devices", new TunnelIdentity("admin"), null).Status == 503, "Offline again after the drop");
        }
        finally
        {
            cts.Cancel();
            worker.StopAsync(CancellationToken.None).GetAwaiter().GetResult();
            TunnelWorker.SettingsReload = oldReload;
            VpsPairing.Disconnect();
            SettingsRepository.Set(SettingsRepository.KeyVpsUrl, "");
            UserRepository.DeleteBySid(kakak.Sid);
        }
        DeadPeerCheck();
        Console.WriteLine("✅ Tunnel Client Passed.");
    }


    /// <summary>A VPS that answers one app ping and then goes silent is declared dead and the worker reconnects.</summary>
    private static void DeadPeerCheck()
    {
        var (oldPing, oldDead) = (TunnelWorker.PingEvery, TunnelWorker.DeadAfter);
        TunnelWorker.PingEvery = TimeSpan.FromMilliseconds(200);
        TunnelWorker.DeadAfter = TimeSpan.FromSeconds(1);
        using var vps = new FakeVps();
        using var cts = new CancellationTokenSource();
        var worker = new TunnelWorker(Phase4Host.Tracker, Phase4Host.Telegram, Phase4Host.Logger);
        try
        {
            VpsSecretStore.Save("secret-two");
            SettingsRepository.Set(SettingsRepository.KeyVpsUrl, vps.Url);
            SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, "true");
            worker.StartAsync(cts.Token).GetAwaiter().GetResult();
            Debug.Assert(vps.Accept(TimeSpan.FromSeconds(15)) != null, "Dead peer: first connection");
            Debug.Assert(vps.Next("ping", TimeSpan.FromSeconds(10)) != null, "The worker pings the VPS");
            vps.Send(new { type = "pong" });
            // Silence from here on; the socket stays open, so only the app-level timeout can notice.
            Debug.Assert(vps.Accept(TimeSpan.FromSeconds(20)) != null, "A silent VPS makes the worker reconnect");
        }
        finally
        {
            cts.Cancel();
            worker.StopAsync(CancellationToken.None).GetAwaiter().GetResult();
            (TunnelWorker.PingEvery, TunnelWorker.DeadAfter) = (oldPing, oldDead);
            VpsPairing.Disconnect();
            SettingsRepository.Set(SettingsRepository.KeyVpsUrl, "");
        }
    }

    internal static Res ViaTunnel(string method, string path, TunnelIdentity id, string? body)
    {
        var replay = TunnelReplay.ForPort(Phase4Host.Port, TunnelReplay.CreateLoopbackClient());
        return replay.HandleAsync(new Req("t", method, path, "", body == null ? null : new() { ["content-type"] = "application/json" },
            body == null ? null : Encoding.UTF8.GetBytes(body), id), CancellationToken.None).GetAwaiter().GetResult();
    }

    internal static void WaitFor(Func<bool> condition, string what)
    {
        for (var i = 0; i < 100 && !condition(); i++) Thread.Sleep(100);
        Debug.Assert(condition(), "Timed out waiting: " + what);
    }
}
