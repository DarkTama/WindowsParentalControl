using System.Diagnostics;
using System.Text.Json;
using System.Text.RegularExpressions;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Platform;
using ParentalControl.Core.Services;
using ParentalControl.Core.Turns;
using ParentalControl.Tests.Phase2c;

namespace ParentalControl.Tests.Phase3;

/// <summary>The service side of turns: parent messages, child popups and wiring.</summary>
internal static class TurnApiChecks
{
    public static void Run()
    {
        var (text, keyboard) = TelegramBotService.BuildTurnEscalation(7, "Adik", "Kakak", "refused", 10, "id");
        var json = JsonSerializer.Serialize(keyboard);
        Debug.Assert(text.Contains("Adik") && text.Contains("Kakak") && json.Contains("turn_ok:7:10") && json.Contains("turn_no:7:0"), "Escalation message");
        Debug.Assert(TelegramBotService.BuildTurnEscalation(7, "Adik", "Kakak", "no_answer", 10, "id").Text != text, "No answer reads differently");

        // A queued escalation is sent only while it still waits for a parent.
        var now = DateTime.Now;
        var a = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-7201", "TurnApiA", true);
        var b = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-7202", "TurnApiB", true);
        var row = TurnRequestRepository.Add(new TurnRequest
        {
            RequesterId = b.Id, HolderId = a.Id, Status = TurnStatus.ESCALATED,
            EscalationReason = "refused", CreatedAt = now, AnswerBy = now
        });
        Debug.Assert(TelegramBotService.PendingTurnEscalation(row.Id, now, "en") is { } pending && pending.Text.Contains("TurnApiB"), "Still waiting");
        Debug.Assert(TelegramBotService.PendingTurnEscalation(row.Id, now.AddDays(1), "en") == null, "Yesterday's is dropped");
        Debug.Assert(TurnService.Decide(row.Id, "decline", null, null, now), "Decide");
        Debug.Assert(TelegramBotService.PendingTurnEscalation(row.Id, now, "en") == null, "Decided is dropped");
        TurnRequestRepository.DeleteOlderThan(DateOnly.MaxValue);
        UserRepository.DeleteBySid(a.Sid);
        UserRepository.DeleteBySid(b.Sid);

        foreach (var lang in new[] { "id", "en" })
            Debug.Assert(PopupText.TurnWarning(lang, "Adik").Contains("Adik") && PopupText.TurnHeld(lang, "Adik").Contains("Adik"), "Popups name the other child");
        Debug.Assert(PopupText.TurnHeld("id", "Adik") != PopupText.TurnHeld("en", "Adik"), "Both languages");
        Debug.Assert(EventFeed.Kind(EventType.TURN_PASSED, "Turn passed to Adik") == "turn_passed", "Event kind");

        var src = TestPaths.RepoRoot() + "/src/ParentalControl.Service/";
        var endpoints = File.ReadAllText(src + "Web/TurnEndpoints.cs");
        var tracker = File.ReadAllText(src + "SessionTracker.cs");
        Debug.Assert(endpoints.Contains("IPAddress.IsLoopback"), "Only this PC answers for the holder");
        Debug.Assert(Regex.Matches(tracker, @"TurnService\.HeldBy").Count >= 2, "Hold applies to unlock and sign-in");
        Debug.Assert(File.ReadAllText(src + "ServiceRegistration.cs").Contains("AddHostedService<TurnWorker>"), "Worker registered");
        var www = TestPaths.RepoRoot() + "/src/ParentalControl.Service/wwwroot/";
        var turnJs = File.ReadAllText(www + "js/request-turn.js");
        Debug.Assert(!turnJs.Contains("pc.me") && !turnJs.Contains("localStorage") && !turnJs.Contains("request.turn.me"), "The turn panel takes the session identity, no picker");
        Debug.Assert(turnJs.Contains("initialUser"), "The turn panel starts from the portal's identity");
        Debug.Assert(File.ReadAllText(www + "js/components/request-card.js").Contains("'turn'"), "Card reused for turns");
        Debug.Assert(File.ReadAllText(www + "js/admin/tabs/home.js").Contains("/api/admin/turn/resolve"), "Parent can decide");
        Debug.Assert(File.ReadAllText(www + "js/admin/tabs/settings.js").Contains("turnWrapUpMinutes"), "Wrap-up setting");
        Console.WriteLine("✅ Turn Service Wiring Passed.");
    }
}
