using System.Diagnostics;
using System.Net;
using System.Text;
using System.Text.Json;
using Microsoft.AspNetCore.Http;
using ParentalControl.Core;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Service.Chat;
using ParentalControl.Service.Tunnel;
using ParentalControl.Service.Web;
using ParentalControl.Tests.Phase4;

namespace ParentalControl.Tests.Phase5;

/// <summary>Task 13: PC session endpoints (/api/agent/chat/open, /api/agent/chat/unread) and Agent Edge/browser launch.</summary>
internal static class PcSessionChecks
{
    private sealed class FakeRpc : ITunnelRpc
    {
        public bool Connected { get; set; } = true;
        public string? Error { get; set; }
        public string ReplyUrl { get; set; } = "https://pc.example.com/pc#SESSIONTOKEN123";
        public long ReplyExpiresAt { get; set; } = 1796000060;
        public List<(string Op, JsonElement Args)> Calls { get; } = [];

        public Task<JsonElement?> CallAsync(string op, object? args, CancellationToken ct)
        {
            Calls.Add((op, JsonSerializer.SerializeToElement(args)));
            if (Error != null) throw new VpsCallException(Error);
            return Task.FromResult<JsonElement?>(JsonSerializer.SerializeToElement(new
            {
                url = ReplyUrl,
                expiresAt = ReplyExpiresAt
            }));
        }
    }

    public static void Run()
    {
        Phase4Host.Ensure();
        var kakak = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-9701", "SessKakak", true);
        var adik = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-9702", "SessAdik", true);
        var admin = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-9703", "SessAdmin", false);

        var oldRpc = LinkEndpoints.Rpc;
        var oldResolve = LinkEndpoints.ResolveCallerSid;
        var oldVpsEnabled = SettingsRepository.Get(SettingsRepository.KeyVpsEnabled, "false");
        var rpc = new FakeRpc();
        string? callerSid = kakak.Sid;

        LinkEndpoints.Rpc = () => rpc;
        LinkEndpoints.ResolveCallerSid = _ => callerSid;
        SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, "true");
        ChatBridge.ResetUnread();

        (int Status, JsonElement Body) Send(HttpMethod method, string path, string? body = null)
        {
            using var msg = new HttpRequestMessage(method, path);
            if (body != null) msg.Content = new StringContent(body, Encoding.UTF8, "application/json");
            var res = Phase4Host.Http.SendAsync(msg).GetAwaiter().GetResult();
            var text = res.Content.ReadAsStringAsync().GetAwaiter().GetResult();
            return ((int)res.StatusCode, text.Length > 0 ? JsonDocument.Parse(text).RootElement.Clone() : default);
        }

        static string Str(JsonElement e, string name) =>
            e.ValueKind == JsonValueKind.Object && e.TryGetProperty(name, out var v) ? v.ToString() : "";

        try
        {
            // 1. Restricted caller gets token for TCP owner's SID, never body names/SIDs.
            callerSid = kakak.Sid;
            var ok = Send(HttpMethod.Post, "/api/agent/chat/open", """{"to":"chat"}""");
            Debug.Assert(ok.Status == 200, "Restricted child can open chat");
            var returnedUrl = Str(ok.Body, "url");
            Debug.Assert(returnedUrl.Contains('#') && !returnedUrl.Contains('?'), "Token in the fragment");
            Debug.Assert(rpc.Calls.Count == 1 && rpc.Calls[0].Op == "fam.session.create", "Calls fam.session.create");
            Debug.Assert(rpc.Calls[0].Args.GetProperty("childSid").GetString() == kakak.Sid, "Token is for the TCP owner's SID");
            Debug.Assert(rpc.Calls[0].Args.GetProperty("childName").GetString() == kakak.Username, "Child name from user table");
            Debug.Assert(rpc.Calls[0].Args.GetProperty("to").GetString() == "chat", "Target is chat");

            // Body spoofing is ignored.
            rpc.Calls.Clear();
            var spoof = Send(HttpMethod.Post, "/api/agent/chat/open",
                $$"""{"username":"SessAdik","sid":"{{adik.Sid}}","childSid":"{{adik.Sid}}","to":"ask"}""");
            Debug.Assert(spoof.Status == 200, "Spoofed body fields ignored");
            Debug.Assert(rpc.Calls.Count == 1 && rpc.Calls[0].Args.GetProperty("childSid").GetString() == kakak.Sid, "Body names are ignored");
            Debug.Assert(rpc.Calls[0].Args.GetProperty("to").GetString() == "ask", "Ask target forwarded");

            // Invalid target refused.
            var badTo = Send(HttpMethod.Post, "/api/agent/chat/open", """{"to":"admin"}""");
            Debug.Assert(badTo.Status == 400, "Invalid target refused");

            // 2. Admin and unknown callers are refused (403 chat.not_allowed).
            callerSid = admin.Sid;
            var adminRes = Send(HttpMethod.Post, "/api/agent/chat/open", """{"to":"chat"}""");
            Debug.Assert(adminRes.Status == 403 && Str(adminRes.Body, "code") == "chat.not_allowed", "Admin refused");

            callerSid = null;
            var unknownRes = Send(HttpMethod.Post, "/api/agent/chat/open", """{"to":"chat"}""");
            Debug.Assert(unknownRes.Status == 403 && Str(unknownRes.Body, "code") == "chat.not_allowed", "Unknown refused");

            // 3. Tunnel down / unpaired -> 503.
            callerSid = kakak.Sid;
            rpc.Connected = false;
            var offlineRes = Send(HttpMethod.Post, "/api/agent/chat/open", """{"to":"chat"}""");
            Debug.Assert(offlineRes.Status == 503 && Str(offlineRes.Body, "code") == "vps.offline", "Needs the VPS");

            rpc.Connected = true;
            SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, "false");
            var unpairedRes = Send(HttpMethod.Post, "/api/agent/chat/open", """{"to":"chat"}""");
            Debug.Assert(unpairedRes.Status == 503 && Str(unpairedRes.Body, "code") == "vps.not_paired", "Needs pairing");
            SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, "true");

            // 4. Non-loopback caller is refused (403), even if ResolveCallerSid were mocked.
            var nonLoopbackCtx = new DefaultHttpContext();
            nonLoopbackCtx.Connection.RemoteIpAddress = IPAddress.Parse("192.168.1.50");
            nonLoopbackCtx.Connection.RemotePort = 54321;
            nonLoopbackCtx.Request.Body = new MemoryStream(Encoding.UTF8.GetBytes("""{"to":"chat"}"""));
            var nonLoopbackResult = PcSessionEndpoints.HandleOpenAsync(nonLoopbackCtx).GetAwaiter().GetResult();
            Debug.Assert(nonLoopbackResult is IStatusCodeHttpResult { StatusCode: 403 }, "Loopback only");

            // Default ResolveCallerSid also refuses non-loopback.
            Debug.Assert(oldResolve(nonLoopbackCtx) == null, "Default ResolveCallerSid rejects non-loopback");

            // 5. Unread count per caller.
            Debug.Assert(ChatBridge.HandleUnread(JsonSerializer.SerializeToElement(new { childSid = kakak.Sid, count = 3 })), "Set unread for Kakak");
            callerSid = kakak.Sid;
            var unreadKakak = Send(HttpMethod.Get, "/api/agent/chat/unread");
            Debug.Assert(unreadKakak.Status == 200 && unreadKakak.Body.GetProperty("count").GetInt32() == 3, "Unread for Kakak is 3");

            callerSid = adik.Sid;
            var unreadAdik = Send(HttpMethod.Get, "/api/agent/chat/unread");
            Debug.Assert(unreadAdik.Status == 200 && unreadAdik.Body.GetProperty("count").GetInt32() == 0, "Unread for Adik is 0");

            callerSid = admin.Sid;
            Debug.Assert(Send(HttpMethod.Get, "/api/agent/chat/unread").Status == 403, "Admin refused on unread");

            // 6. Edge app mode and fallback to default browser when Edge is missing.
            const string sampleUrl = "https://pc.example.com/pc#SAMPLE";
            Debug.Assert(ChatSessionLaunch.EdgeCommandLine(sampleUrl) == $"--app={sampleUrl}", "Edge app mode flag");

            var edgePsi = ChatSessionLaunch.ChatStartInfo(sampleUrl, p => p.EndsWith("msedge.exe", StringComparison.OrdinalIgnoreCase));
            Debug.Assert(edgePsi.FileName.EndsWith("msedge.exe", StringComparison.OrdinalIgnoreCase)
                && edgePsi.Arguments == $"--app={sampleUrl}"
                && !edgePsi.UseShellExecute, "Edge app mode when installed");

            var fallbackPsi = ChatSessionLaunch.ChatStartInfo(sampleUrl, _ => false);
            Debug.Assert(fallbackPsi.FileName == sampleUrl && fallbackPsi.UseShellExecute, "Fallback to ShellExecute when Edge is missing");

            // OpenAsync calls /api/agent/chat/open and passes the URL to the launcher.
            callerSid = kakak.Sid;
            string? launchedUrl = null;
            var openResult = ChatSessionLaunch.OpenAsync(Phase4Host.Http, "/api/agent/chat/open", "ask", u => { launchedUrl = u; return true; }).GetAwaiter().GetResult();
            Debug.Assert(openResult == ChatOpenOutcome.Opened && launchedUrl == rpc.ReplyUrl, "OpenAsync fetches URL and launches it");

            rpc.Connected = false;
            launchedUrl = null;
            var offlineOutcome = ChatSessionLaunch.OpenAsync(Phase4Host.Http, "/api/agent/chat/open", "chat", u => { launchedUrl = u; return true; }).GetAwaiter().GetResult();
            Debug.Assert(offlineOutcome == ChatOpenOutcome.Offline && launchedUrl == null, "Offline opens nothing");
        }
        finally
        {
            LinkEndpoints.Rpc = oldRpc;
            LinkEndpoints.ResolveCallerSid = oldResolve;
            SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, oldVpsEnabled);
            ChatBridge.ResetUnread();
            UserRepository.DeleteBySid(kakak.Sid);
            UserRepository.DeleteBySid(adik.Sid);
            UserRepository.DeleteBySid(admin.Sid);
        }

        Console.WriteLine("✅ PC session & Agent chat open verification passed.");
    }
}
