using System.Diagnostics;
using System.Text.Json;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Vps;
using ParentalControl.Service.Tunnel;

namespace ParentalControl.Tests.Phase4;

/// <summary>Asks queued on the VPS become one request each, once, through the live request's rules.</summary>
internal static class QueueApplyChecks
{
    public static void Run()
    {
        Phase4Host.Ensure();
        var kakak = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-8301", "Kakak", true);
        var today = DateOnly.FromDateTime(DateTime.Now);
        QueueItem Item(long seq, string payload, string? sid = null, string kind = "extension") =>
            new(seq, sid ?? kakak.Sid, kind, JsonDocument.Parse(payload).RootElement.Clone(), DateTimeOffset.UtcNow.ToUnixTimeSeconds());
        Ack Apply(QueueItem item) => QueueApply.ApplyAsync(item, Phase4Host.Tracker, Phase4Host.Telegram, Phase4Host.Logger).GetAwaiter().GetResult();
        try
        {
            var item = Item(7, """{"requestType":"extension","minutes":15,"reason":"homework","username":"Someone Else"}""");
            Debug.Assert(Apply(item).Result == "applied" && Apply(item).Result == "applied" && GraceRequestRepository.GetTodayRequestCount(kakak.Id, today) == 1, "Same seq twice creates one request");
            var bad = Apply(Item(8, """{"requestType":"extension","minutes":9999,"reason":"x"}"""));
            Debug.Assert(bad is { Result: "dropped", Code: ErrorCodes.RequestMinutesExtension }, "Validation refusal is dropped with the PC's code");
            Debug.Assert(Apply(Item(8, """{"requestType":"extension","minutes":10,"reason":"x"}""")) is { Result: "dropped", Code: ErrorCodes.RequestMinutesExtension }, "A repeated seq answers what it answered before");
            Debug.Assert(Apply(Item(9, """{"requestType":"extension","minutes":10,"reason":"again"}""")) is { Result: "dropped", Code: ErrorCodes.RequestPending }, "The one-pending rule still holds");
            Debug.Assert(Apply(Item(10, """{"requestType":"extension","minutes":10,"reason":"x"}""", sid: "S-1-5-21-1-2-3-4444")) is { Result: "dropped", Code: ErrorCodes.RequestNoChild }, "An unknown child is dropped");
            Debug.Assert(Apply(Item(11, """{"requestType":"extension","minutes":10,"reason":"x"}""", kind: "turn")).Result == "dropped", "An unknown kind is dropped");
            Debug.Assert(GraceRequestRepository.GetTodayRequestCount(kakak.Id, today) == 1, "Only the first ask exists");

            // A crash right after the request was created: the request carries its applied_queue row, so the retry adds nothing
            GraceRequestRepository.Create(kakak.Id, today, 5, "crashed before the ack", 99);
            Debug.Assert(Apply(Item(99, """{"requestType":"extension","minutes":5,"reason":"x"}""")).Result == "applied"
                && GraceRequestRepository.GetTodayRequestCount(kakak.Id, today) == 2, "The request and its seq are written together: a retry does not duplicate");

            // The ack survives a restart of the table reader (it is in the database)
            using var c = DatabaseManager.CreateConnection();
            using var cmd = c.CreateCommand();
            cmd.CommandText = "SELECT COUNT(*) FROM applied_queue WHERE seq IN (7,8,9,10,11)";
            Debug.Assert((long)cmd.ExecuteScalar()! == 5, "Every seq is remembered");
        }
        finally
        {
            UserRepository.DeleteBySid(kakak.Sid);
            Phase4Host.Stop();
        }
        Console.WriteLine("✅ Queue Apply Passed.");
    }
}
