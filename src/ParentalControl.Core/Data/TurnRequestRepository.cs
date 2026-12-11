using System.Globalization;
using Microsoft.Data.Sqlite;
using ParentalControl.Core.Turns;

namespace ParentalControl.Core.Data;

public static class TurnRequestRepository
{
    // Local wall-clock time without an offset, like the dates the limits are kept under.
    private const string TimeFormat = "yyyy-MM-dd'T'HH:mm:ss.fffffff";

    private const string Columns = "id, requester_id, holder_id, status, created_at, answer_by, lock_at, idle_since, " +
        "resolved_at, decided_by, escalation_reason, decline_reason, notified, warned";

    /// <summary>Inserts the request and sets its Id.</summary>
    public static TurnRequest Add(TurnRequest request)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = """
            INSERT INTO turn_requests (requester_id, holder_id, status, created_at, answer_by, lock_at, idle_since,
                resolved_at, decided_by, escalation_reason, decline_reason, notified, warned)
            VALUES (@requester, @holder, @status, @created, @answerBy, @lockAt, @idleSince,
                @resolved, @decidedBy, @escalation, @decline, @notified, @warned)
            RETURNING id
            """;
        Bind(cmd, request);
        request.Id = Convert.ToInt32(cmd.ExecuteScalar());
        return request;
    }

    public static TurnRequest? GetById(int id) =>
        Query("WHERE id = @id", cmd => cmd.Parameters.AddWithValue("@id", id)).FirstOrDefault();

    /// <summary>Requests that are not closed, newest first. May include rows of an earlier day until the next tick.</summary>
    public static List<TurnRequest> GetLive() =>
        Query("WHERE status IN ('ASKING','ESCALATED','COUNTDOWN','HANDOVER') ORDER BY id DESC");

    public static TurnRequest? LastDeclined(int requesterId) =>
        Query("WHERE requester_id = @requester AND status = 'DECLINED' ORDER BY resolved_at DESC LIMIT 1",
            cmd => cmd.Parameters.AddWithValue("@requester", requesterId)).FirstOrDefault();

    /// <summary>Writes the row only if it is still in <paramref name="expected"/>, so the first writer wins.</summary>
    public static bool TryUpdate(TurnRequest next, TurnStatus expected)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = """
            UPDATE turn_requests SET requester_id = @requester, holder_id = @holder, status = @status,
                created_at = @created, answer_by = @answerBy, lock_at = @lockAt, idle_since = @idleSince,
                resolved_at = @resolved, decided_by = @decidedBy, escalation_reason = @escalation,
                decline_reason = @decline, notified = @notified, warned = @warned
            WHERE id = @id AND status = @expected
            """;
        Bind(cmd, next);
        cmd.Parameters.AddWithValue("@id", next.Id);
        cmd.Parameters.AddWithValue("@expected", expected.ToString());
        return cmd.ExecuteNonQuery() > 0;
    }

    /// <summary>Removes requests created before <paramref name="cutoff"/>.</summary>
    public static int DeleteOlderThan(DateOnly cutoff)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = "DELETE FROM turn_requests WHERE created_at < @cutoff";
        cmd.Parameters.AddWithValue("@cutoff", cutoff.ToString("yyyy-MM-dd", CultureInfo.InvariantCulture));
        return cmd.ExecuteNonQuery();
    }

    private static void Bind(SqliteCommand cmd, TurnRequest r)
    {
        cmd.Parameters.AddWithValue("@requester", r.RequesterId);
        cmd.Parameters.AddWithValue("@holder", r.HolderId);
        cmd.Parameters.AddWithValue("@status", r.Status.ToString());
        cmd.Parameters.AddWithValue("@created", Text(r.CreatedAt));
        cmd.Parameters.AddWithValue("@answerBy", Text(r.AnswerBy));
        cmd.Parameters.AddWithValue("@lockAt", Text(r.LockAt));
        cmd.Parameters.AddWithValue("@idleSince", Text(r.IdleSince));
        cmd.Parameters.AddWithValue("@resolved", Text(r.ResolvedAt));
        cmd.Parameters.AddWithValue("@decidedBy", (object?)r.DecidedBy ?? DBNull.Value);
        cmd.Parameters.AddWithValue("@escalation", (object?)r.EscalationReason ?? DBNull.Value);
        cmd.Parameters.AddWithValue("@decline", (object?)r.DeclineReason ?? DBNull.Value);
        cmd.Parameters.AddWithValue("@notified", r.Notified ? 1 : 0);
        cmd.Parameters.AddWithValue("@warned", r.Warned ? 1 : 0);
    }

    private static List<TurnRequest> Query(string where, Action<SqliteCommand>? bind = null)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = $"SELECT {Columns} FROM turn_requests {where}";
        bind?.Invoke(cmd);

        var list = new List<TurnRequest>();
        using var reader = cmd.ExecuteReader();
        while (reader.Read())
        {
            list.Add(new TurnRequest
            {
                Id = reader.GetInt32(0),
                RequesterId = reader.GetInt32(1),
                HolderId = reader.GetInt32(2),
                Status = Enum.Parse<TurnStatus>(reader.GetString(3)),
                CreatedAt = Time(reader.GetString(4)),
                AnswerBy = Time(reader.GetString(5)),
                LockAt = reader.IsDBNull(6) ? null : Time(reader.GetString(6)),
                IdleSince = reader.IsDBNull(7) ? null : Time(reader.GetString(7)),
                ResolvedAt = reader.IsDBNull(8) ? null : Time(reader.GetString(8)),
                DecidedBy = reader.IsDBNull(9) ? null : reader.GetString(9),
                EscalationReason = reader.IsDBNull(10) ? null : reader.GetString(10),
                DeclineReason = reader.IsDBNull(11) ? null : reader.GetString(11),
                Notified = reader.GetInt32(12) != 0,
                Warned = reader.GetInt32(13) != 0
            });
        }
        return list;
    }

    private static object Text(DateTime? value) =>
        value is { } v ? v.ToString(TimeFormat, CultureInfo.InvariantCulture) : DBNull.Value;

    private static DateTime Time(string value) =>
        DateTime.ParseExact(value, TimeFormat, CultureInfo.InvariantCulture);
}
