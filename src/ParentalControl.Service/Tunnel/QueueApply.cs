using System.Globalization;
using System.Text.Json;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Services;
using ParentalControl.Core.Vps;
using ParentalControl.Service.Web;

namespace ParentalControl.Service.Tunnel;

/// <summary>
/// Turns a request queued on the VPS while this PC was off into a normal request, once. The applied_queue table
/// remembers each seq, so a tunnel that died between submit and ack does not create the request twice.
/// </summary>
public static class QueueApply
{
    public const string Applied = "applied";
    public const string Dropped = "dropped";
    private const int Keep = 200;

    /// <summary>The kinds the VPS queues: the "requestType" of the child's ask (Go: tunnel.KindExtension, KindScheduleChange).</summary>
    private static readonly HashSet<string> KnownKinds = new(StringComparer.Ordinal) { "extension", "schedule_change" };

    public static async Task<Ack> ApplyAsync(QueueItem item, SessionTracker tracker, TelegramBotService telegram, Serilog.ILogger logger)
    {
        if (Lookup(item.Seq) is { } done) return ToAck(item.Seq, done);

        Ack ack;
        var child = string.IsNullOrEmpty(item.ChildSid) ? null : UserRepository.GetBySid(item.ChildSid);
        if (!KnownKinds.Contains(item.Kind) || item.Payload is not { ValueKind: JsonValueKind.Object } payload)
        {
            ack = new Ack(item.Seq, Dropped, ErrorCodes.RequestInvalid);
        }
        else if (child is not { IsRestricted: true })
        {
            ack = new Ack(item.Seq, Dropped, ErrorCodes.RequestNoChild);
        }
        else
        {
            // Child forced from the item, not from the body; the same validation, daily limit and parent alert as a live ask.
            // The request and its applied_queue row are written in one transaction (a crash cannot duplicate it on retry).
            var outcome = await RequestSubmission.SubmitAsync(payload.GetRawText(), child.Username, false, tracker, telegram, logger, item.Seq);
            ack = outcome.Created ? new Ack(item.Seq, Applied) : new Ack(item.Seq, Dropped, outcome.Code ?? ErrorCodes.RequestInvalid);
        }

        Record(item.Seq, ack);
        return ack;
    }

    private static Ack ToAck(long seq, string stored) =>
        stored.StartsWith(Dropped + ":", StringComparison.Ordinal)
            ? new Ack(seq, Dropped, stored[(Dropped.Length + 1)..])
            : stored == Dropped ? new Ack(seq, Dropped) : new Ack(seq, Applied);

    private static string? Lookup(long seq)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = "SELECT result FROM applied_queue WHERE seq = @seq";
        cmd.Parameters.AddWithValue("@seq", seq);
        return cmd.ExecuteScalar() as string;
    }

    private static void Record(long seq, Ack ack)
    {
        using var connection = DatabaseManager.CreateConnection();
        using var cmd = connection.CreateCommand();
        cmd.CommandText = """
            INSERT OR IGNORE INTO applied_queue (seq, applied_at, result) VALUES (@seq, @at, @result);
            DELETE FROM applied_queue WHERE seq NOT IN (SELECT seq FROM applied_queue ORDER BY seq DESC LIMIT @keep);
            """;
        cmd.Parameters.AddWithValue("@seq", seq);
        cmd.Parameters.AddWithValue("@at", DateTime.Now.ToString("yyyy-MM-ddTHH:mm:ss.fff", CultureInfo.InvariantCulture));
        cmd.Parameters.AddWithValue("@result", ack.Code == null ? ack.Result : $"{ack.Result}:{ack.Code}");
        cmd.Parameters.AddWithValue("@keep", Keep);
        cmd.ExecuteNonQuery();
    }
}
