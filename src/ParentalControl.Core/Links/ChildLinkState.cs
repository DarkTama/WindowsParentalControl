using System.Globalization;
using ParentalControl.Core.Data;

namespace ParentalControl.Core.Links;

/// <summary>One row of the VPS <c>devices.list</c> reply, only the fields the link rule reads.</summary>
public sealed record DeviceRow(string Id, string? ChildSid, string Kind, string Status);

/// <summary>
/// Whether a child has an active phone linked, as last known from the VPS. It survives a service restart
/// (table child_link_state) so the cap decision does not flash before the tunnel is up.
/// </summary>
public static class ChildLinkState
{
    public sealed record State(bool Linked, DateTime? Since, DateTime? CheckedAt);

    public static State Get(string sid)
    {
        using var c = DatabaseManager.CreateConnection();
        using var cmd = c.CreateCommand();
        cmd.CommandText = "SELECT linked, since, checked_at FROM child_link_state WHERE sid = @sid";
        cmd.Parameters.AddWithValue("@sid", sid);
        using var r = cmd.ExecuteReader();
        if (!r.Read()) return new State(false, null, null);
        return new State(r.GetInt32(0) != 0, ParseTime(r, 1), ParseTime(r, 2));
    }

    public static bool IsLinked(string sid) => Get(sid).Linked;

    public static void Set(string sid, bool linked, DateTime? since = null, DateTime? checkedAt = null)
    {
        using var c = DatabaseManager.CreateConnection();
        using var cmd = c.CreateCommand();
        cmd.CommandText = """
            INSERT INTO child_link_state (sid, linked, since, checked_at) VALUES (@sid, @linked, @since, @checked)
            ON CONFLICT(sid) DO UPDATE SET linked = @linked,
                since = CASE WHEN @linked = 1 AND child_link_state.linked = 1 AND @since IS NULL THEN child_link_state.since ELSE @since END,
                checked_at = @checked
            """;
        cmd.Parameters.AddWithValue("@sid", sid);
        cmd.Parameters.AddWithValue("@linked", linked ? 1 : 0);
        cmd.Parameters.AddWithValue("@since", since is { } s ? s.ToString("o", CultureInfo.InvariantCulture) : DBNull.Value);
        cmd.Parameters.AddWithValue("@checked", (checkedAt ?? DateTime.Now).ToString("o", CultureInfo.InvariantCulture));
        cmd.ExecuteNonQuery();
    }

    /// <summary>
    /// Applies a full <c>devices.list</c> answer. Only <c>kind == "phone"</c> with <c>status == "active"</c> counts; a pending
    /// or revoked phone and every <c>pc</c> device do not. Restricted children with no row become unlinked.
    /// </summary>
    public static void Reconcile(IEnumerable<DeviceRow> fromVps, DateTime? now = null)
    {
        var at = now ?? DateTime.Now;
        var linkedSids = fromVps
            .Where(d => d.Kind == "phone" && d.Status == "active" && !string.IsNullOrEmpty(d.ChildSid))
            .Select(d => d.ChildSid!)
            .ToHashSet(StringComparer.OrdinalIgnoreCase);

        foreach (var child in UserRepository.GetAll().Where(u => u.IsRestricted))
        {
            var linked = linkedSids.Contains(child.Sid);
            var before = Get(child.Sid);
            Set(child.Sid, linked, linked && !before.Linked ? at : null, at);
            linkedSids.Remove(child.Sid);
        }
        // A sid that is not a known restricted child is still recorded, so a later upsert finds the state.
        foreach (var sid in linkedSids) Set(sid, true, at, at);
    }

    private static DateTime? ParseTime(Microsoft.Data.Sqlite.SqliteDataReader r, int i) =>
        r.IsDBNull(i) || !DateTime.TryParse(r.GetString(i), CultureInfo.InvariantCulture, DateTimeStyles.RoundtripKind, out var t) ? null : t;
}
