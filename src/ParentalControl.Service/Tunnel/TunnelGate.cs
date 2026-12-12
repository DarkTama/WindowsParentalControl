using System.Net;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using ParentalControl.Core.Data;
using ParentalControl.Core.Vps;

namespace ParentalControl.Service.Tunnel;

/// <summary>
/// Decides whether a request really came through the VPS tunnel. Only this process's own replay (loopback plus the
/// per-process secret) is believed; every other client's X-PC-Tunnel / X-PC-Identity headers are removed unread.
/// </summary>
public static class TunnelGate
{
    public const string TunnelHeader = "X-PC-Tunnel";
    public const string IdentityHeader = "X-PC-Identity";
    private const string ItemKey = "pc.tunnel.identity";

    /// <summary>Random per process, never written anywhere. The replay puts it in X-PC-Tunnel.</summary>
    public static readonly string Secret = Convert.ToHexString(RandomNumberGenerator.GetBytes(32));

    private static readonly TunnelIdentity Anon = new("anon");

    /// <summary>Registered first. Strips the headers unless they are proven, then records the identity.</summary>
    public static IApplicationBuilder UseTunnelGate(this IApplicationBuilder app) => app.Use(async (ctx, next) =>
    {
        var secret = ctx.Request.Headers[TunnelHeader].ToString();
        var identity = ctx.Request.Headers[IdentityHeader].ToString();
        ctx.Request.Headers.Remove(TunnelHeader);
        ctx.Request.Headers.Remove(IdentityHeader);
        ctx.Items.Remove(ItemKey);

        if (secret.Length > 0 && IsLoopback(ctx.Connection.RemoteIpAddress) && SecretMatches(secret))
            ctx.Items[ItemKey] = ParseIdentity(identity);

        await next();
    });

    /// <summary>
    /// Registered right after the gate. A tunnelled request is refused here when it could not be allowed by any rule below:
    /// agent routes, the LAN login, admin routes for a non-admin, child routes for nobody.
    /// </summary>
    public static IApplicationBuilder UseTunnelPolicy(this IApplicationBuilder app) => app.Use(async (ctx, next) =>
    {
        if (ctx.TunnelIdentity() is not { } id) { await next(); return; }

        var path = ctx.Request.Path.Value ?? "/";
        var status = Decide(path, id.Role);
        if (status != 0) { ctx.Response.StatusCode = status; return; }
        await next();
    });

    /// <summary>0 = let the route decide; otherwise the status to answer with.</summary>
    public static int Decide(string path, string role)
    {
        if (Under(path, "/api/agent")) return StatusCodes.Status403Forbidden;
        if (!VpsProtocol.Allowed(path)) return StatusCodes.Status404NotFound;

        if (Under(path, "/admin") || Under(path, "/api/admin"))
        {
            // The LAN sign-in is not for the VPS: it would mint a LAN session out of a tunnelled request.
            if (path.Equals("/api/admin/login", StringComparison.OrdinalIgnoreCase)
                || path.Equals("/api/admin/logout", StringComparison.OrdinalIgnoreCase))
                return StatusCodes.Status403Forbidden;
            return role == "admin" ? 0 : StatusCodes.Status401Unauthorized;
        }

        if ((Under(path, "/api/request") || Under(path, "/api/turn")) && role == "anon")
            return StatusCodes.Status401Unauthorized;
        return 0;
    }

    /// <summary>The identity the VPS vouched for, or null for a request that did not come through the tunnel.</summary>
    public static TunnelIdentity? TunnelIdentity(this HttpContext ctx) =>
        ctx.Items.TryGetValue(ItemKey, out var value) ? value as TunnelIdentity : null;

    /// <summary>
    /// The username a portal call may act for. A linked child always acts as themselves, whatever the query or body says;
    /// an anonymous tunnelled caller acts as nobody. A direct request or an admin keeps what was asked.
    /// </summary>
    public static string? ClaimedUsername(this HttpContext ctx, string? supplied) => ctx.TunnelIdentity() switch
    {
        null => supplied,
        { Role: "admin" } => supplied,
        { Role: "child" } id => LinkedChild(id)?.Username ?? "",
        _ => "",
    };

    /// <summary>The restricted child a tunnelled child identity points at.</summary>
    public static ParentalControl.Core.Models.User? LinkedChild(TunnelIdentity id)
    {
        if (id.Role != "child" || string.IsNullOrEmpty(id.ChildSid)) return null;
        var user = UserRepository.GetBySid(id.ChildSid);
        return user is { IsRestricted: true } ? user : null;
    }

    /// <summary>Base64 of the JSON, as the replay sends it.</summary>
    public static string EncodeIdentity(TunnelIdentity id) =>
        Convert.ToBase64String(Encoding.UTF8.GetBytes(JsonSerializer.Serialize(id, VpsProtocol.Json)));

    /// <summary>A malformed or unknown identity is anon, never an error and never more than it claims.</summary>
    public static TunnelIdentity ParseIdentity(string? header)
    {
        if (string.IsNullOrWhiteSpace(header) || header.Length > 2048) return Anon;
        try
        {
            var json = Encoding.UTF8.GetString(Convert.FromBase64String(header));
            var id = JsonSerializer.Deserialize<TunnelIdentity>(json, VpsProtocol.Json);
            if (id is null) return Anon;
            return id.Role switch
            {
                "admin" => new TunnelIdentity("admin"),
                "child" when !string.IsNullOrEmpty(id.ChildSid) => new TunnelIdentity("child", id.ChildSid, id.DeviceId),
                _ => Anon,
            };
        }
        catch (Exception e) when (e is FormatException or JsonException or ArgumentException)
        {
            return Anon;
        }
    }

    private static bool SecretMatches(string given)
    {
        var a = Encoding.UTF8.GetBytes(given);
        var b = Encoding.UTF8.GetBytes(Secret);
        return a.Length == b.Length && CryptographicOperations.FixedTimeEquals(a, b);
    }

    private static bool IsLoopback(IPAddress? address)
    {
        if (address is null) return false;
        if (address.IsIPv4MappedToIPv6) address = address.MapToIPv4();
        return IPAddress.IsLoopback(address);
    }

    private static bool Under(string path, string prefix) =>
        path.Equals(prefix, StringComparison.OrdinalIgnoreCase)
        || path.StartsWith(prefix + "/", StringComparison.OrdinalIgnoreCase);
}
