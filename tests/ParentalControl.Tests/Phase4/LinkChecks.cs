using System.Diagnostics;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Text.Json;
using ParentalControl.Core;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Platform;
using ParentalControl.Service.Tunnel;
using ParentalControl.Service.Web;

namespace ParentalControl.Tests.Phase4;

/// <summary>Agent "Hubungkan HP": who the caller is, what the service refuses, and how the status follows the VPS.</summary>
internal static class LinkChecks
{
    private sealed class FakeRpc : ITunnelRpc
    {
        public bool Connected { get; set; } = true;
        public string? Error { get; set; }
        public List<(string Op, string Args)> Calls { get; } = [];

        public Task<JsonElement?> CallAsync(string op, object? args, CancellationToken ct)
        {
            Calls.Add((op, JsonSerializer.Serialize(args)));
            if (Error != null) throw new VpsCallException(Error);
            return Task.FromResult<JsonElement?>(JsonSerializer.SerializeToElement(
                new { url = "https://pc.example.com/link#TOKEN", code = "123456", expiresAt = new DateTimeOffset(LinkEndpoints.Now().AddMinutes(2)).ToUnixTimeSeconds() }));
        }
    }

    public static void Run()
    {
        // Real lookup: this process owns the client end of a loopback connection.
        var listener = new TcpListener(IPAddress.Loopback, 0);
        listener.Start();
        using (var client = new TcpClient())
        {
            client.Connect((IPEndPoint)listener.LocalEndpoint);
            using var accepted = listener.AcceptTcpClient();
            var own = (IPEndPoint)client.Client.LocalEndPoint!;
            Debug.Assert(TcpOwner.OwnerPid(own) == (uint)Environment.ProcessId, "TcpOwner: the client port maps to this process");
            if (TcpOwner.GetSessionAndSid(own) is { } found)
                Debug.Assert(found.sessionId == Process.GetCurrentProcess().SessionId && found.sid.StartsWith("S-1-"), "Caller resolved from the TCP owner");
            Debug.Assert(TcpOwner.GetSessionAndSid(new IPEndPoint(IPAddress.Loopback, 1)) == null, "A port nobody owns resolves to nothing");
        }
        listener.Stop();

        Phase4Host.Ensure();
        var kakak = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-8201", "LinkKakak", true);
        UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-8202", "LinkAdik", true);
        var parent = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-8203", "LinkParent", false);
        SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, "true");

        var oldResolve = LinkEndpoints.ResolveCallerSid;
        var rpc = new FakeRpc();
        var callerSid = (string?)kakak.Sid;
        var now = DateTime.Now;
        LinkEndpoints.Rpc = () => rpc;
        LinkEndpoints.ResolveCallerSid = _ => callerSid;
        LinkEndpoints.Now = () => now;

        (int Status, JsonElement Body) Send(HttpMethod method, string path, string? body = null)
        {
            using var m = new HttpRequestMessage(method, path);
            if (body != null) m.Content = new StringContent(body, Encoding.UTF8, "application/json");
            var r = Phase4Host.Http.SendAsync(m).GetAwaiter().GetResult();
            var text = r.Content.ReadAsStringAsync().GetAwaiter().GetResult();
            return ((int)r.StatusCode, text.Length > 0 ? JsonDocument.Parse(text).RootElement.Clone() : default);
        }
        string Str(JsonElement e, string name) => e.ValueKind == JsonValueKind.Object && e.TryGetProperty(name, out var v) ? v.ToString() : "";

        try
        {
            var ok = Send(HttpMethod.Post, "/api/agent/link/start", """{"username":"LinkAdik","childSid":"S-1-5-21-999999999-999999999-999999999-8202"}""");
            Debug.Assert(ok.Status == 200 && Str(ok.Body, "url").EndsWith("#TOKEN") && Str(ok.Body, "code") == "123456", "A restricted child gets a link and its 6-digit code");
            Debug.Assert(rpc.Calls.Count == 1 && rpc.Calls[0].Op == "link.create" && rpc.Calls[0].Args.Contains("LinkKakak") && rpc.Calls[0].Args.Contains("8201") && !rpc.Calls[0].Args.Contains("8202"),
                "Body username is ignored: the link is for the caller");

            // The address the Agent shows: the VPS host when paired, the LAN portal address when not.
            var oldNet = LinkEndpoints.Network;
            var oldUrl = SettingsRepository.Get(SettingsRepository.KeyVpsUrl, "");
            try
            {
                SettingsRepository.Set(SettingsRepository.KeyVpsUrl, "https://pc.example.com/");
                Debug.Assert(Str(Send(HttpMethod.Post, "/api/agent/link/start").Body, "address") == "pc.example.com", "Start carries the VPS host without the scheme");
                Debug.Assert(Str(Send(HttpMethod.Get, "/api/agent/link/status").Body, "address") == "pc.example.com", "Status carries it too");
                SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, "false");
                LinkEndpoints.Network = () => [new NetworkCandidate("192.168.1.20", true, false)];
                Debug.Assert(LinkEndpoints.DisplayAddress() is { } lan && lan.StartsWith("http://192.168.1.20:"), "Not paired: the LAN address of the portal");
            }
            finally
            {
                LinkEndpoints.Network = oldNet;
                SettingsRepository.Set(SettingsRepository.KeyVpsUrl, oldUrl);
                SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, "true");
            }

            callerSid = parent.Sid;
            Debug.Assert(Send(HttpMethod.Post, "/api/agent/link/start").Status == 403, "Administrators do not link phones");
            callerSid = null;
            Debug.Assert(Send(HttpMethod.Post, "/api/agent/link/start").Status == 403 && Send(HttpMethod.Get, "/api/agent/link/status").Status == 403, "An unknown caller is refused");
            callerSid = kakak.Sid;

            rpc.Connected = false;
            var off = Send(HttpMethod.Post, "/api/agent/link/start");
            Debug.Assert(off.Status == 503 && Str(off.Body, "code") == "vps.offline", "Needs the tunnel");
            rpc.Connected = true;
            SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, "false");
            Debug.Assert(Str(Send(HttpMethod.Post, "/api/agent/link/start").Body, "code") == "vps.not_paired", "Not paired is its own message");
            SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, "true");

            rpc.Error = "device_cap";
            var cap = Send(HttpMethod.Post, "/api/agent/link/start");
            Debug.Assert(cap.Status == 409 && Str(cap.Body, "code") == "vps.device_cap", "Five phones already linked");
            rpc.Error = "link_rate";
            Debug.Assert(Send(HttpMethod.Post, "/api/agent/link/start").Status == 429, "Too many links this hour");
            rpc.Error = null;

            // Status follows the VPS call (device.linked logs the event) and the 2 minutes.
            now = DateTime.Now;
            Debug.Assert(Send(HttpMethod.Post, "/api/agent/link/start").Status == 200, "A fresh link");
            Debug.Assert(Str(Send(HttpMethod.Get, "/api/agent/link/status").Body, "state") == "waiting", "Waiting for the phone");
            EventRepository.LogEvent(kakak.Sid, EventType.DEVICE_LINKED, "Android Chrome");
            var linked = Send(HttpMethod.Get, "/api/agent/link/status");
            Debug.Assert(Str(linked.Body, "state") == "linked" && Str(linked.Body, "deviceName") == "Android Chrome", "Linked after device.linked");

            now = DateTime.Now.AddMinutes(10);
            Debug.Assert(Send(HttpMethod.Post, "/api/agent/link/start").Status == 200, "A new link replaces the old one");
            Debug.Assert(Str(Send(HttpMethod.Get, "/api/agent/link/status").Body, "state") == "waiting", "The earlier phone does not count for the new code");
            now = now.AddMinutes(3);
            Debug.Assert(Str(Send(HttpMethod.Get, "/api/agent/link/status").Body, "state") == "expired", "Expired after 2 minutes");
        }
        finally
        {
            LinkEndpoints.Rpc = () => TunnelWorker.Current;
            LinkEndpoints.Now = () => DateTime.Now;
            LinkEndpoints.ResolveCallerSid = oldResolve;
            SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, "false");
        }
    }
}
