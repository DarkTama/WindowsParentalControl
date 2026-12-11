using System.Collections.Concurrent;
using System.Security.Cryptography;
using System.Text;
using Microsoft.Data.Sqlite;
using ParentalControl.Core.Data;

namespace ParentalControl.Service.Web;

/// <summary>
/// Admin web sessions on the table <c>admin_sessions</c>. Only the SHA-256 of a token is stored, so a copy of the
/// database cannot be turned into a cookie, and a session survives a service restart.
/// Kept free of ASP.NET types so the test project can compile it.
/// </summary>
public static class AdminSessions
{
    public static readonly TimeSpan DefaultLife = TimeSpan.FromHours(12);
    public static readonly TimeSpan RememberLife = TimeSpan.FromDays(30);

    /// <summary>Starts a session and returns the raw token for the cookie. <paramref name="via"/> is "lan" or "vps".</summary>
    public static string Create(bool remember, string via)
    {
        var token = Convert.ToHexString(RandomNumberGenerator.GetBytes(32));
        var now = DateTime.UtcNow;
        using var connection = DatabaseManager.CreateConnection();
        Prune(connection, now);
        using var cmd = connection.CreateCommand();
        cmd.CommandText = "INSERT INTO admin_sessions (token_hash, expires_at, remember, created_at, via) VALUES (@h, @e, @r, @c, @v)";
        cmd.Parameters.AddWithValue("@h", Hash(token));
        cmd.Parameters.AddWithValue("@e", Format(now + (remember ? RememberLife : DefaultLife)));
        cmd.Parameters.AddWithValue("@r", remember ? 1 : 0);
        cmd.Parameters.AddWithValue("@c", Format(now));
        cmd.Parameters.AddWithValue("@v", via);
        cmd.ExecuteNonQuery();
        return token;
    }

    public static bool IsValid(string? token)
    {
        var expires = ExpiresAt(token);
        return expires != null && expires > DateTime.UtcNow;
    }

    /// <summary>UTC expiry of a session, or null when the token is unknown.</summary>
    public static DateTime? ExpiresAt(string? token)
    {
        if (string.IsNullOrEmpty(token)) return null;
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = "SELECT expires_at FROM admin_sessions WHERE token_hash = @h";
        cmd.Parameters.AddWithValue("@h", Hash(token));
        return cmd.ExecuteScalar() is string s ? Parse(s) : null;
    }

    public static void Delete(string? token)
    {
        if (string.IsNullOrEmpty(token)) return;
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = "DELETE FROM admin_sessions WHERE token_hash = @h";
        cmd.Parameters.AddWithValue("@h", Hash(token));
        cmd.ExecuteNonQuery();
    }

    public static void DeleteAll()
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = "DELETE FROM admin_sessions";
        cmd.ExecuteNonQuery();
    }

    /// <summary>Removes expired rows. Called at service start and on every create.</summary>
    public static void PruneExpired()
    {
        using var connection = DatabaseManager.CreateConnection();
        Prune(connection, DateTime.UtcNow);
    }

    // Sessions are read from the table on every check, so there is no cache to reload; kept so the plan's test reads the same.
    public static void ReloadFromDatabaseForTest() { }

    public static void ExpireForTest(string token)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = "UPDATE admin_sessions SET expires_at = @e WHERE token_hash = @h";
        cmd.Parameters.AddWithValue("@e", Format(DateTime.UtcNow.AddSeconds(-1)));
        cmd.Parameters.AddWithValue("@h", Hash(token));
        cmd.ExecuteNonQuery();
    }

    /// <summary>True when the raw token text appears anywhere in the table (it must not).</summary>
    public static bool RawTokenInDatabase(string token)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = "SELECT COUNT(*) FROM admin_sessions WHERE instr(token_hash || expires_at || created_at || via, @t) > 0";
        cmd.Parameters.AddWithValue("@t", token);
        return Convert.ToInt64(cmd.ExecuteScalar()) > 0;
    }

    private static void Prune(SqliteConnection connection, DateTime now)
    {
        using var cmd = connection.CreateCommand();
        cmd.CommandText = "DELETE FROM admin_sessions WHERE expires_at <= @n";
        cmd.Parameters.AddWithValue("@n", Format(now));
        cmd.ExecuteNonQuery();
    }

    private static string Hash(string token) => Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes(token))).ToLowerInvariant();

    // Fixed-width UTC text, so SQL string comparison is time comparison.
    private static string Format(DateTime utc) => utc.ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ss.fffZ", System.Globalization.CultureInfo.InvariantCulture);

    private static DateTime Parse(string s) =>
        DateTime.SpecifyKind(DateTime.ParseExact(s, "yyyy-MM-ddTHH:mm:ss.fffZ", System.Globalization.CultureInfo.InvariantCulture, System.Globalization.DateTimeStyles.AssumeUniversal | System.Globalization.DateTimeStyles.AdjustToUniversal), DateTimeKind.Utc);
}

/// <summary>Failed admin logins per client IP: 5 in 5 minutes, then <see cref="TryAcquire"/> says no until the oldest ages out.</summary>
public static class LoginThrottle
{
    public const int MaxFailures = 5;
    public static readonly TimeSpan Window = TimeSpan.FromMinutes(5);

    private static readonly ConcurrentDictionary<string, Queue<DateTime>> Failures = new();

    public static bool TryAcquire(string ip) => TryAcquire(ip, DateTime.UtcNow);

    public static bool TryAcquire(string ip, DateTime now)
    {
        if (!Failures.TryGetValue(ip, out var q)) return true;
        lock (q)
        {
            Trim(q, now);
            return q.Count < MaxFailures;
        }
    }

    public static void RecordFailure(string ip) => RecordFailure(ip, DateTime.UtcNow);

    public static void RecordFailure(string ip, DateTime now)
    {
        var q = Failures.GetOrAdd(ip, _ => new Queue<DateTime>());
        lock (q)
        {
            Trim(q, now);
            q.Enqueue(now);
        }
        if (Failures.Count > 1024) Sweep(now);
    }

    public static void Reset(string ip) => Failures.TryRemove(ip, out _);

    private static void Trim(Queue<DateTime> q, DateTime now)
    {
        while (q.Count > 0 && now - q.Peek() >= Window) q.Dequeue();
    }

    private static void Sweep(DateTime now)
    {
        foreach (var (ip, q) in Failures)
        {
            lock (q)
            {
                Trim(q, now);
                if (q.Count == 0) Failures.TryRemove(ip, out _);
            }
        }
    }
}
