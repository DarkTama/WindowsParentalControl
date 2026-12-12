using System.Diagnostics;
using System.Net;
using System.Text;
using System.Text.Json;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Vps;
using ParentalControl.Service.Tunnel;
using ParentalControl.Service.Web;
using ParentalControl.Tests.Phase2c;

namespace ParentalControl.Tests.Phase4;

/// <summary>What a request through the VPS may be, against the real web host with TOTP off.</summary>
internal static class IdentityChecks
{
    private static readonly TunnelIdentity Admin = new("admin");
    private static readonly TunnelIdentity Anon = new("anon");

    public static void Run()
    {
        Phase4Host.Ensure();
        SettingsRepository.Set(SettingsRepository.KeyTotpEnabled, "false");
        var kakak = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-8101", "Kakak", true);
        var adik = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-8102", "Adik", true);
        var admin = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-8103", "Parent", false);
        var replay = TunnelReplay.ForPort(Phase4Host.Port, TunnelReplay.CreateLoopbackClient());
        TunnelIdentity Child(string sid) => new("child", sid, "d1");
        Res Tunnelled(string method, string path, TunnelIdentity id, string query = "", string? body = null) =>
            replay.HandleAsync(new Req("t", method, path, query, body == null ? null : new() { ["content-type"] = "application/json" },
                body == null ? null : Encoding.UTF8.GetBytes(body), id), CancellationToken.None).GetAwaiter().GetResult();
        string Json(Res r, string name) => JsonDocument.Parse(r.Body!).RootElement.TryGetProperty(name, out var v) ? v.ToString() : "";
        HttpStatusCode Direct(string path, params (string, string)[] headers)
        {
            using var m = new HttpRequestMessage(HttpMethod.Get, path);
            foreach (var (k, v) in headers) m.Headers.TryAddWithoutValidation(k, v);
            return Phase4Host.Http.SendAsync(m).GetAwaiter().GetResult().StatusCode;
        }
        string Header(TunnelIdentity id) => TunnelGate.EncodeIdentity(id);

        try
        {
            // A direct (LAN) request keeps the old rule, and cannot borrow the tunnel's headers.
            Debug.Assert(Direct("/api/admin/dashboard") == HttpStatusCode.OK, "Direct LAN: TOTP off stays open, unchanged");
            Debug.Assert(Direct("/api/admin/dashboard", ("X-PC-Identity", Header(Anon))) == HttpStatusCode.OK, "Direct LAN: identity header without proof is ignored (still open, not refused as anon)");
            Debug.Assert(Direct("/api/admin/dashboard", ("X-PC-Identity", Header(Child(kakak.Sid))), ("X-PC-Tunnel", "wrong")) == HttpStatusCode.OK, "Wrong secret: header stripped, not honoured as a child");
            Debug.Assert(Direct("/api/agent/status") != HttpStatusCode.Forbidden && Direct("/api/agent/status") != HttpStatusCode.NotFound, "Direct: the agent API still answers the PC");
            Debug.Assert(Direct("/api/agent/status", ("X-PC-Tunnel", TunnelGate.Secret + "x")) != HttpStatusCode.Forbidden, "Wrong secret on the agent API is just a direct request");

            // Tunnelled with TOTP off: only the admin identity gets in.
            Debug.Assert(Tunnelled("GET", "/api/admin/dashboard", Anon).Status == 401, "anon is refused although TOTP is off");
            Debug.Assert(Tunnelled("GET", "/api/admin/dashboard", Child(kakak.Sid)).Status == 401, "child is refused on admin");
            Debug.Assert(Tunnelled("GET", "/api/admin/dashboard", Admin).Status == 200, "admin identity accepted");
            // A redirect from Kestrel goes back to the browser untouched: the replay client must not follow it.
            var root = Tunnelled("GET", "/", Anon);
            Debug.Assert(root.Status is 301 or 302 or 307 or 308 && root.Headers != null && root.Headers.TryGetValue("location", out var loc) && loc.Contains("/request"),
                $"A 302 from Kestrel comes back as a redirect with its location, not followed (got {root.Status})");
            Debug.Assert(Tunnelled("GET", "/admin", Anon).Status == 401 && Tunnelled("GET", "/admin", Child(kakak.Sid)).Status == 401, "The admin page is refused to anon and child");
            Debug.Assert(Tunnelled("GET", "/admin", Admin).Status == 200, "The admin page is served to the admin");
            Debug.Assert(Tunnelled("POST", "/api/admin/grant", Child(kakak.Sid), body: "{}").Status == 401, "A child cannot grant time");

            // The VPS admin page changes chat_enabled and the day-off template through the PC's own settings API.
            var prevChat = SettingsRepository.Get("chat_enabled", "false");
            var prevDayoff = SettingsRepository.Get("dayoff_template", "480,07:00,22:00");
            var dayoffBody = "{\"chatEnabled\":true,\"dayoffTemplate\":{\"minutes\":300,\"start\":\"08:00\",\"end\":\"20:00\"}}";
            Debug.Assert(Tunnelled("POST", "/api/admin/settings", Child(kakak.Sid), body: dayoffBody).Status == 401 && SettingsRepository.Get("chat_enabled", "false") == prevChat, "A child cannot change chat settings");
            Debug.Assert(Tunnelled("POST", "/api/admin/settings", Admin, body: dayoffBody).Status == 200, "The VPS admin can change chat settings");
            Debug.Assert(SettingsRepository.Get("chat_enabled", "false") == "true" && SettingsRepository.Get("dayoff_template", "") == "300,08:00,20:00", "The PC stores what the VPS sent");
            Debug.Assert(Tunnelled("POST", "/api/admin/settings", Admin, body: "{\"dayoffTemplate\":{\"minutes\":60,\"start\":\"20:00\",\"end\":\"08:00\"}}").Status == 400 && SettingsRepository.Get("dayoff_template", "") == "300,08:00,20:00", "A bad template is refused and changes nothing");
            SettingsRepository.Set("chat_enabled", prevChat);
            SettingsRepository.Set("dayoff_template", prevDayoff);
            Debug.Assert(Tunnelled("GET", "/api/admin/login", Admin).Status != 200 && Tunnelled("POST", "/api/admin/login", Admin, body: "{}").Status == 403, "The LAN login is not for the tunnel");

            // TOTP on: the admin identity still passes without a cookie, the others still do not.
            SettingsRepository.Set(SettingsRepository.KeyTotpEnabled, "true");
            Debug.Assert(Tunnelled("GET", "/api/admin/dashboard", Admin).Status == 200 && Tunnelled("GET", "/api/admin/dashboard", Child(kakak.Sid)).Status == 401, "TOTP on: same answers through the tunnel");
            Debug.Assert(Direct("/api/admin/dashboard") == HttpStatusCode.Unauthorized, "TOTP on: a direct request without a cookie is refused");
            SettingsRepository.Set(SettingsRepository.KeyTotpEnabled, "false");

            // Malformed identity is anon.
            Debug.Assert(TunnelGate.ParseIdentity("not base64!").Role == "anon" && TunnelGate.ParseIdentity(Convert.ToBase64String(Encoding.UTF8.GetBytes("{\"role\":\"root\"}"))).Role == "anon"
                && TunnelGate.ParseIdentity(Convert.ToBase64String(Encoding.UTF8.GetBytes("{\"role\":\"child\"}"))).Role == "anon" && TunnelGate.ParseIdentity(null).Role == "anon", "Malformed identity is anon");
            Debug.Assert(Tunnelled("GET", "/api/admin/dashboard", new TunnelIdentity("root")).Status == 401, "An unknown role is refused");

            // Agent routes are never reachable through the tunnel, whoever is behind it.
            Debug.Assert(Tunnelled("GET", "/api/agent/status", Admin).Status is 403 or 404, "agent API never via tunnel (replay refuses it first)");
            foreach (var role in new[] { Admin, Anon, Child(kakak.Sid) })
                Debug.Assert(TunnelGate.Decide("/api/agent/status", role.Role) == 403 && TunnelGate.Decide("/api/agent/turn/respond", role.Role) == 403 && TunnelGate.Decide("/API/Agent/capture", role.Role) == 403, $"Gate: agent routes are 403 for {role.Role}");
            using (var m = new HttpRequestMessage(HttpMethod.Get, "/api/agent/status"))
            {
                m.Headers.TryAddWithoutValidation("X-PC-Tunnel", TunnelGate.Secret);
                m.Headers.TryAddWithoutValidation("X-PC-Identity", Header(Admin));
                Debug.Assert(Phase4Host.Http.SendAsync(m).GetAwaiter().GetResult().StatusCode == HttpStatusCode.Forbidden, "Proven tunnel + admin on /api/agent/status: 403 from the host");
            }

            // A linked child is only ever themselves.
            Debug.Assert(Json(Tunnelled("GET", "/api/request/state", Child(kakak.Sid), "user=Adik"), "username") == "Kakak", "?user= ignored for a linked child");
            Debug.Assert(Json(Tunnelled("GET", "/api/request/state", Child(adik.Sid)), "username") == "Adik", "Each phone sees its own child");
            var linkedState = Tunnelled("GET", "/api/request/state", Child(kakak.Sid));
            Debug.Assert(Json(linkedState, "viaVps") == "True" && Json(linkedState, "pcOffline") == "False", "A linked phone's state says viaVps, and the PC is on");
            Debug.Assert(Json(Tunnelled("GET", "/api/request/state", Admin), "viaVps") != "True", "An admin through the VPS is not in linked mode");
            var stranger = Tunnelled("GET", "/api/request/state", Child("S-1-5-21-1-2-3-4444"), "user=Adik");
            Debug.Assert(Json(stranger, "username") == "" && !Encoding.UTF8.GetString(stranger.Body!).Contains("Kakak"), "An unknown SID gets no child and no names");
            var anonState = Tunnelled("GET", "/api/request/state", Anon, "user=Adik");
            Debug.Assert(anonState.Status == 401, "anon is refused on the portal API");
            Debug.Assert(Json(Tunnelled("GET", "/api/request/state", Admin, "user=Adik"), "username") == "Adik", "Admin may look at any child (admin testing)");
            Debug.Assert(Json(Tunnelled("GET", "/api/request/state", Admin, "user=Adik"), "isAdminTesting") == "True", "Admin looking in is flagged as testing");
            Debug.Assert(Json(Tunnelled("GET", "/api/request/state", Child(kakak.Sid)), "isAdminTesting") == "False", "A child is never admin testing");

            var post = Tunnelled("POST", "/api/request", Child(kakak.Sid), body: """{"requestType":"extension","minutes":15,"reason":"x","username":"Adik"}""");
            var today = DateOnly.FromDateTime(DateTime.Now);
            Debug.Assert(post.Status == 200 && GraceRequestRepository.GetTodayRequestCount(kakak.Id, today) == 1 && GraceRequestRepository.GetTodayRequestCount(adik.Id, today) == 0, "Body username overwritten: the request is Kakak's");
            var second = Tunnelled("POST", "/api/request", Child("S-1-5-21-1-2-3-4444"), body: """{"requestType":"extension","minutes":15,"reason":"x","username":"Adik"}""");
            Debug.Assert(second.Status == 400 && Json(second, "code") == ErrorCodes.RequestNoChild && GraceRequestRepository.GetTodayRequestCount(adik.Id, today) == 0, "An unknown phone never falls back to another child");
            Debug.Assert(Tunnelled("POST", "/api/request", Anon, body: """{"requestType":"extension","minutes":15,"reason":"x","username":"Adik"}""").Status == 401, "anon cannot ask for time");

            // Turns: the claimed name follows the identity too.
            Debug.Assert(Json(Tunnelled("GET", "/api/turn/state", Child(kakak.Sid), "user=Adik"), "me") == "Kakak", "Turn state: ?user= ignored for a linked child");
            Debug.Assert(Tunnelled("POST", "/api/turn/cancel", Child(kakak.Sid), body: """{"requestId":1,"username":"Adik"}""").Status != 200, "Turn cancel never acts for the sibling");
            Debug.Assert(Tunnelled("GET", "/api/turn/state", Anon).Status == 401, "anon is refused on turns");

            // Source guards
            var host = File.ReadAllText(Path.Combine(TestPaths.RepoRoot(), "src/ParentalControl.Service/Web/WebServerHost.cs"));
            Debug.Assert(host.IndexOf("UseTunnelGate()", StringComparison.Ordinal) is > 0 && host.IndexOf("UseTunnelGate()", StringComparison.Ordinal) < host.IndexOf("UseTunnelPolicy()", StringComparison.Ordinal)
                && host.IndexOf("UseTunnelPolicy()", StringComparison.Ordinal) < host.IndexOf("app.UseStaticFiles", StringComparison.Ordinal), "The gate is registered first, then the policy");
            Debug.Assert(host.Contains("if (ctx.TunnelIdentity() is { } tunnelled) return tunnelled.Role == \"admin\";"), "CheckAuth puts the tunnel rule before the TOTP rule");
        }
        finally
        {
            UserRepository.DeleteBySid(kakak.Sid);
            UserRepository.DeleteBySid(adik.Sid);
            UserRepository.DeleteBySid(admin.Sid);
            SettingsRepository.Set(SettingsRepository.KeyTotpEnabled, "false");
        }
        Console.WriteLine("✅ Tunnel Identity Passed.");
    }
}
