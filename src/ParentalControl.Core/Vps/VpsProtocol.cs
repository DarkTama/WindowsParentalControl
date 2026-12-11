using System.Text.Json;
using System.Text.Json.Serialization;

namespace ParentalControl.Core.Vps;

/// <summary>Who a tunnelled request speaks for. Role is "admin", "child" or "anon". Go: app.Identity.</summary>
public sealed record TunnelIdentity(string Role, string? ChildSid = null, string? DeviceId = null);

/// <summary>Go: tunnel.Child.</summary>
public sealed record HelloChild(string Sid, string Name);

// Each message carries a "type" discriminator (first on the wire). Times are int64 unix seconds.
// Byte bodies are base64 strings on the wire (Go []byte); null stands in for Go's nil.

/// <summary>PC to VPS. Go: tunnel.Hello.</summary>
public sealed record Hello(int V, string AppVersion, List<HelloChild> Children)
{ public string Type { get; init; } = "hello"; }

/// <summary>VPS to PC. ServerTime is unix seconds. Go: tunnel.Welcome.</summary>
public sealed record Welcome(int V, long ServerTime, int Queued)
{ public string Type { get; init; } = "welcome"; }

/// <summary>VPS to PC: an HTTP request to replay on loopback. Go: tunnel.Req.</summary>
public sealed record Req(string Id, string Method, string Path, string Query,
    Dictionary<string, string>? Headers, byte[]? Body, TunnelIdentity Identity)
{ public string Type { get; init; } = "req"; }

/// <summary>PC to VPS: the answer to a Req. Go: tunnel.Res.</summary>
public sealed record Res(string Id, int Status, Dictionary<string, string>? Headers, byte[]? Body)
{ public string Type { get; init; } = "res"; }

/// <summary>RPC request in either direction. Go: tunnel.Call.</summary>
public sealed record Call(string Id, string Op, JsonElement? Args)
{ public string Type { get; init; } = "call"; }

/// <summary>Answer to a Call. Error is always present on the wire ("" when none). Go: tunnel.Reply.</summary>
public sealed record Reply(string Id, bool Ok, JsonElement? Data, string Error = "")
{ public string Type { get; init; } = "reply"; }

/// <summary>VPS to PC: a queued child request. CreatedAt is unix seconds. Go: tunnel.Queue.</summary>
public sealed record QueueItem(long Seq, string ChildSid, string Kind, JsonElement? Payload, long CreatedAt)
{ public string Type { get; init; } = "queue"; }

/// <summary>PC to VPS: Result is "applied" or "dropped"; Code is omitted when empty. Go: tunnel.Ack.</summary>
public sealed record Ack(long Seq, string Result, string? Code = null)
{ public string Type { get; init; } = "ack"; }

/// <summary>PC to VPS keep-alive, answered with {"type":"pong"}. Not in the golden fixtures (carries nothing). Go: tunnel.TypePing.</summary>
public sealed record Ping(int V = 1)
{ public string Type { get; init; } = "ping"; }

/// <summary>Wire protocol shared with the Go server (golden fixtures in server/internal/tunnel/testdata/protocol).</summary>
public static class VpsProtocol
{
    public const int Version = 1;

    /// <summary>Largest tunnel message and body, in bytes. Configuration of the protocol, not of the user.</summary>
    public const int MaxMessageBytes = 6 * 1024 * 1024;
    public const int MaxBodyBytes = 4 * 1024 * 1024;

    public static readonly JsonSerializerOptions Json = new(JsonSerializerDefaults.Web)
    {
        DefaultIgnoreCondition = JsonIgnoreCondition.WhenWritingNull,
    };

    // Prefix entries match on "/" boundaries; "/" matches only itself.
    private static readonly string[] AllowedPrefixes =
        { "/admin", "/api/admin", "/assets", "/request", "/api/request", "/api/turn" };

    /// <summary>True only for a path the VPS may forward. Anything odd (dot segments, empty segments, escapes, backslashes) is refused.</summary>
    public static bool Allowed(string? path)
    {
        if (string.IsNullOrEmpty(path) || path[0] != '/') return false;
        if (path == "/") return true;
        if (path.Contains('\\') || path.Contains('%') || path.Contains('\0')) return false;
        var trimmed = path.EndsWith('/') ? path[..^1] : path;
        foreach (var segment in trimmed[1..].Split('/'))
            if (segment.Length == 0 || segment == "." || segment == "..") return false;
        foreach (var prefix in AllowedPrefixes)
            if (trimmed == prefix || trimmed.StartsWith(prefix + "/", StringComparison.Ordinal)) return true;
        return false;
    }

    /// <summary>Parses a message by its fixture name: hello, welcome, req, res, call, reply, queue, ack.</summary>
    public static object ParseByName(string name, string json) => name switch
    {
        "hello" => Parse<Hello>(json),
        "welcome" => Parse<Welcome>(json),
        "req" => Parse<Req>(json),
        "res" => Parse<Res>(json),
        "call" => Parse<Call>(json),
        "reply" => Parse<Reply>(json),
        "queue" => Parse<QueueItem>(json),
        "ack" => Parse<Ack>(json),
        _ => throw new ArgumentException($"Unknown protocol message '{name}'"),
    };

    public static T Parse<T>(string json) =>
        JsonSerializer.Deserialize<T>(json, Json) ?? throw new JsonException("Empty message");

    public static string Serialize<T>(T message) => JsonSerializer.Serialize(message, Json);
}
