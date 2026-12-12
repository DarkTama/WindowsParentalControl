using System.Net;
using System.Text.Json;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using ParentalControl.Core.Data;
using ParentalControl.Service.Tunnel;
using ParentalControl.Service.Web;

namespace ParentalControl.Service.Chat;

/// <summary>
/// Loopback-only endpoints for the Agent to open the VPS chat/ask page with a short-lived PC session token and
/// read the caller's unread count. Caller identity always comes from the TCP owner SID, never the request body.
/// </summary>
public static class PcSessionEndpoints
{
    public static void MapPcSessionEndpoints(this WebApplication app)
    {
        app.MapPost("/api/agent/chat/open", Task<IResult> (HttpContext ctx) => HandleOpenAsync(ctx));
        app.MapGet("/api/agent/chat/unread", IResult (HttpContext ctx) => HandleUnread(ctx));
    }

    public static async Task<IResult> HandleOpenAsync(HttpContext ctx)
    {
        ctx.Response.Headers.CacheControl = "no-store";
        if (ctx.Connection.RemoteIpAddress is { } remoteIp && !IPAddress.IsLoopback(remoteIp))
            return Fail("chat.not_allowed", StatusCodes.Status403Forbidden);

        var sid = LinkEndpoints.ResolveCallerSid(ctx);
        var user = sid == null ? null : UserRepository.GetBySid(sid);
        if (user is not { IsRestricted: true })
            return Fail("chat.not_allowed", StatusCodes.Status403Forbidden);

        string to = "chat";
        try
        {
            using var reader = new StreamReader(ctx.Request.Body, leaveOpen: true);
            var raw = await reader.ReadToEndAsync(ctx.RequestAborted);
            if (!string.IsNullOrWhiteSpace(raw))
            {
                using var doc = JsonDocument.Parse(raw);
                if (doc.RootElement.ValueKind != JsonValueKind.Object)
                    return Fail("chat.bad_request", StatusCodes.Status400BadRequest);
                if (doc.RootElement.TryGetProperty("to", out var t))
                {
                    if (t.ValueKind != JsonValueKind.String)
                        return Fail("chat.bad_request", StatusCodes.Status400BadRequest);
                    var tv = t.GetString();
                    if (tv is not ("chat" or "ask"))
                        return Fail("chat.bad_request", StatusCodes.Status400BadRequest);
                    to = tv;
                }
            }
        }
        catch (JsonException)
        {
            return Fail("chat.bad_request", StatusCodes.Status400BadRequest);
        }

        if (!SettingsRepository.IsVpsEnabled())
            return Fail("vps.not_paired", StatusCodes.Status503ServiceUnavailable);
        var rpc = LinkEndpoints.Rpc();
        if (rpc is not { Connected: true })
            return Fail(VpsCallException.Offline, StatusCodes.Status503ServiceUnavailable);

        try
        {
            var data = await rpc.CallAsync("fam.session.create",
                new { childSid = user.Sid, childName = user.Username, to },
                ctx.RequestAborted);
            if (data is not { ValueKind: JsonValueKind.Object } d
                || !d.TryGetProperty("url", out var u) || u.ValueKind != JsonValueKind.String
                || u.GetString() is not { Length: > 0 } url
                || !Uri.TryCreate(url, UriKind.Absolute, out var uri)
                || uri.Scheme is not ("https" or "http")
                || !url.Contains('#') || url.Contains('?'))
            {
                return Fail("chat.bad_answer", StatusCodes.Status502BadGateway);
            }

            long? expiresAt = d.TryGetProperty("expiresAt", out var exp)
                && exp.ValueKind == JsonValueKind.Number
                && exp.TryGetInt64(out var unix)
                    ? unix
                    : null;

            return Results.Json(new { url, expiresAt });
        }
        catch (VpsCallException e) when (e.Code == VpsCallException.Offline)
        {
            return Fail(VpsCallException.Offline, StatusCodes.Status503ServiceUnavailable);
        }
        catch (VpsCallException e)
        {
            var status = e.Code is "session_rate" or "rate_limit"
                ? StatusCodes.Status429TooManyRequests
                : StatusCodes.Status502BadGateway;
            return Fail("vps." + e.Code, status);
        }
    }

    public static IResult HandleUnread(HttpContext ctx)
    {
        ctx.Response.Headers.CacheControl = "no-store";
        if (ctx.Connection.RemoteIpAddress is { } remoteIp && !IPAddress.IsLoopback(remoteIp))
            return Fail("chat.not_allowed", StatusCodes.Status403Forbidden);

        var sid = LinkEndpoints.ResolveCallerSid(ctx);
        var user = sid == null ? null : UserRepository.GetBySid(sid);
        if (user is not { IsRestricted: true })
            return Fail("chat.not_allowed", StatusCodes.Status403Forbidden);

        return Results.Json(new { count = ChatBridge.Unread(user.Sid) });
    }

    private static IResult Fail(string code, int status) => Results.Json(new { code }, statusCode: status);
}
