using System.Net;
using System.Text.Json;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using ParentalControl.Core;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Platform;
using ParentalControl.Service.Tunnel;

namespace ParentalControl.Service.Web;

/// <summary>
/// Agent "Hubungkan HP". The caller is the Windows user who owns the TCP connection, never a name in the request, so a
/// child cannot start a link for a sibling who is signed in on the same PC.
/// </summary>
public static class LinkEndpoints
{
    /// <summary>Link token life on the VPS; used when its answer carries no expiry.</summary>
    public static readonly TimeSpan TokenLife = TimeSpan.FromMinutes(2);

    /// <summary>Tests replace these; defaults are the real TCP owner lookup and the real tunnel.</summary>
    public static Func<HttpContext, string?> ResolveCallerSid = ctx =>
    {
        if (ctx.Connection.RemoteIpAddress is not { } ip || !IPAddress.IsLoopback(ip)) return null;
        return TcpOwner.GetSessionAndSid(new IPEndPoint(ip, ctx.Connection.RemotePort)) is { } owner ? owner.sid : null;
    };
    public static Func<ITunnelRpc?> Rpc = () => TunnelWorker.Current;
    public static Func<DateTime> Now = () => DateTime.Now;
    /// <summary>Tests replace this; the default lists the network adapters.</summary>
    public static Func<IEnumerable<NetworkCandidate>> Network = WebAddress.Detect;

    /// <summary>
    /// The address a phone should open to reach the link page: the VPS host (no scheme) when this PC is paired,
    /// otherwise the LAN address of this PC's portal. Null when neither is known.
    /// </summary>
    public static string? DisplayAddress()
    {
        if (SettingsRepository.IsVpsEnabled()
            && Uri.TryCreate(SettingsRepository.Get(SettingsRepository.KeyVpsUrl, ""), UriKind.Absolute, out var vps)
            && !string.IsNullOrEmpty(vps.Host))
            return vps.Authority;
        try
        {
            var ip = WebAddress.PickLanAddress(Network());
            return ip == null ? null : $"http://{ip}:{WebAddress.Port(Environment.GetEnvironmentVariable("PARENTAL_CONTROL_WEB_PORT"))}";
        }
        catch { return null; }
    }

    private sealed record Attempt(DateTime StartedAt, DateTime ExpiresAt);

    private static readonly object Gate = new();
    private static readonly Dictionary<string, Attempt> Open = new();

    public static void MapLinkEndpoints(this WebApplication app)
    {
        app.MapPost("/api/agent/link/start", async Task<IResult> (HttpContext ctx) =>
        {
            ctx.Response.Headers.CacheControl = "no-store";
            var sid = ResolveCallerSid(ctx);
            var user = sid == null ? null : UserRepository.GetBySid(sid);
            // Administrators and unknown accounts do not link phones.
            if (user is not { IsRestricted: true }) return Results.Json(new { code = "link.not_allowed" }, statusCode: StatusCodes.Status403Forbidden);

            if (!SettingsRepository.IsVpsEnabled()) return Fail("vps.not_paired", StatusCodes.Status503ServiceUnavailable);
            var rpc = Rpc();
            if (rpc is not { Connected: true }) return Fail(VpsCallException.Offline, StatusCodes.Status503ServiceUnavailable);

            var startedAt = Now();
            try
            {
                var data = await rpc.CallAsync("link.create",
                    new { childSid = user.Sid, childName = user.Username, requireApproval = SettingsRepository.IsLinkApprovalRequired() },
                    ctx.RequestAborted);
                if (data is not { ValueKind: JsonValueKind.Object } d || !d.TryGetProperty("url", out var u) || u.ValueKind != JsonValueKind.String)
                    return Fail("link.bad_answer", StatusCodes.Status502BadGateway);

                // Never trust a longer life than ours: the page counts down to this.
                var expires = startedAt + TokenLife;
                if (d.TryGetProperty("expiresAt", out var e) && e.ValueKind == JsonValueKind.Number && e.TryGetInt64(out var unix))
                {
                    var theirs = DateTimeOffset.FromUnixTimeSeconds(unix).LocalDateTime;
                    if (theirs < expires) expires = theirs;
                }
                lock (Gate) Open[user.Sid] = new Attempt(startedAt, expires);
                // The 6-digit code for the same link: for a phone that cannot scan. Absent from an older VPS.
                var code = d.TryGetProperty("code", out var c) && c.ValueKind == JsonValueKind.String ? c.GetString() : null;
                return Results.Json(new { url = u.GetString(), code, expiresAt = expires, address = DisplayAddress() });
            }
            catch (VpsCallException e) when (e.Code == VpsCallException.Offline) { return Fail(VpsCallException.Offline, StatusCodes.Status503ServiceUnavailable); }
            catch (VpsCallException e)
            {
                var status = e.Code switch
                {
                    "device_cap" => StatusCodes.Status409Conflict,
                    "link_rate" => StatusCodes.Status429TooManyRequests,
                    _ => StatusCodes.Status502BadGateway
                };
                return Fail("vps." + e.Code, status);
            }
        });

        // The link window or cover is the foreground window: usage is not charged while this is fresh (20 s).
        app.MapPost("/api/agent/link/screen", async Task<IResult> (HttpContext ctx) =>
        {
            ctx.Response.Headers.CacheControl = "no-store";
            var sid = ResolveCallerSid(ctx);
            var user = sid == null ? null : UserRepository.GetBySid(sid);
            if (user is not { IsRestricted: true }) return Results.Json(new { code = "link.not_allowed" }, statusCode: StatusCodes.Status403Forbidden);
            bool open = true;
            int? idle = null;
            try
            {
                using var doc = await JsonDocument.ParseAsync(ctx.Request.Body);
                if (doc.RootElement.ValueKind == JsonValueKind.Object)
                {
                    if (doc.RootElement.TryGetProperty("open", out var o) && o.ValueKind is JsonValueKind.True or JsonValueKind.False) open = o.GetBoolean();
                    if (doc.RootElement.TryGetProperty("idleSeconds", out var i) && i.ValueKind == JsonValueKind.Number && i.TryGetInt32(out var iv)) idle = iv;
                }
            }
            catch (JsonException) { return Results.Json(new { code = "link.bad_request" }, statusCode: StatusCodes.Status400BadRequest); }
            LinkEnforcement.RecordLinkScreen(user.Sid, open, idle);
            return Results.Json(new { ok = true });
        });

        // "Nanti": Remind mode only; the window stays closed until the next day.
        app.MapPost("/api/agent/link/snooze", (HttpContext ctx) =>
        {
            ctx.Response.Headers.CacheControl = "no-store";
            var sid = ResolveCallerSid(ctx);
            var user = sid == null ? null : UserRepository.GetBySid(sid);
            if (user is not { IsRestricted: true }) return Results.Json(new { code = "link.not_allowed" }, statusCode: StatusCodes.Status403Forbidden);
            return LinkEnforcement.Snooze(user.Sid)
                ? Results.Json(new { ok = true })
                : Results.Json(new { code = "link.not_remind" }, statusCode: StatusCodes.Status409Conflict);
        });

        app.MapGet("/api/agent/link/status", (HttpContext ctx) =>
        {
            ctx.Response.Headers.CacheControl = "no-store";
            var sid = ResolveCallerSid(ctx);
            var user = sid == null ? null : UserRepository.GetBySid(sid);
            if (user is not { IsRestricted: true }) return Results.Json(new { code = "link.not_allowed" }, statusCode: StatusCodes.Status403Forbidden);
            var (state, device) = StatusFor(user.Sid);
            return Results.Json(new { state, deviceName = device, address = DisplayAddress() });
        });
    }

    /// <summary>"linked" once the VPS has told this PC a device joined this child since the code was made.</summary>
    public static (string State, string? DeviceName) StatusFor(string sid)
    {
        Attempt? attempt;
        lock (Gate) Open.TryGetValue(sid, out attempt);
        if (attempt == null) return ("expired", null);

        // VpsNotices writes DEVICE_LINKED when the VPS calls device.linked; that call drives this status.
        var linked = EventRepository.GetEvents(attempt.StartedAt.AddSeconds(-1), Now().AddMinutes(1), sid)
            .Where(e => e.EventType == EventType.DEVICE_LINKED)
            .OrderByDescending(e => e.Timestamp)
            .FirstOrDefault();
        if (linked != null) return ("linked", linked.Details);
        return Now() < attempt.ExpiresAt ? ("waiting", null) : ("expired", null);
    }

    private static IResult Fail(string code, int status) => Results.Json(new { code }, statusCode: status);
}
