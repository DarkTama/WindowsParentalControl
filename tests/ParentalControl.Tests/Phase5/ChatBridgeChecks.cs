using System.Diagnostics;
using System.Net.Http.Json;
using System.Text.Json;
using ParentalControl.Core.Data;
using ParentalControl.Core.Links;
using ParentalControl.Core.Models;
using ParentalControl.Core.Services;
using ParentalControl.Core.Turns;
using ParentalControl.Core.Vps;
using ParentalControl.Service;
using ParentalControl.Service.Chat;
using ParentalControl.Service.Tunnel;
using ParentalControl.Service.Web;
using ParentalControl.Tests.Phase2c;
using ParentalControl.Tests.Phase4;

namespace ParentalControl.Tests.Phase5;

/// <summary>ChatBridge: snapshots, card upserts, unread, partial schedule approval, and the tunnel flag the link gate reads.</summary>
internal static class ChatBridgeChecks
{
    private sealed class FakeRpc : ITunnelRpc
    {
        public bool Connected { get; set; } = true;
        public bool Throw { get; set; }
        public List<(string Op, JsonElement Args)> Calls { get; } = [];

        public Task<JsonElement?> CallAsync(string op, object? args, CancellationToken ct)
        {
            if (Throw) throw new VpsCallException(VpsCallException.Offline);
            lock (Calls) Calls.Add((op, JsonSerializer.SerializeToElement(args, VpsProtocol.Json)));
            return Task.FromResult<JsonElement?>(null);
        }

        public List<JsonElement> Of(string op) { lock (Calls) return Calls.Where(c => c.Op == op).Select(c => c.Args).ToList(); }
        public JsonElement Last(string op) => Of(op).Last();
    }

    private static JsonElement Fixture(string name) =>
        JsonDocument.Parse(File.ReadAllText(Path.Combine(TestPaths.RepoRoot(), "server", "internal", "family", "testdata", "rpc", name + ".json"))).RootElement.Clone();

    /// <summary>Same property names and value kinds as the fixture, recursively (arrays: the first element).</summary>
    private static bool Shape(JsonElement actual, JsonElement fixture, params string[] optional)
    {
        if (fixture.ValueKind == JsonValueKind.Object)
        {
            if (actual.ValueKind != JsonValueKind.Object) return false;
            var a = actual.EnumerateObject().Select(p => p.Name).ToHashSet();
            var f = fixture.EnumerateObject().Select(p => p.Name).ToHashSet();
            if (!a.IsSubsetOf(f) || !f.Except(a).All(optional.Contains)) return false;
            return fixture.EnumerateObject().Where(p => a.Contains(p.Name)).All(p => Shape(actual.GetProperty(p.Name), p.Value, optional));
        }
        if (fixture.ValueKind == JsonValueKind.Array)
            return actual.ValueKind == JsonValueKind.Array && actual.GetArrayLength() > 0 && Shape(actual[0], fixture[0], optional);
        var kind = fixture.ValueKind is JsonValueKind.True or JsonValueKind.False ? JsonValueKind.True : fixture.ValueKind;
        var got = actual.ValueKind is JsonValueKind.True or JsonValueKind.False ? JsonValueKind.True : actual.ValueKind;
        return kind == got;
    }

    private static void WaitFor(Func<bool> cond, string what)
    {
        for (var i = 0; i < 200 && !cond(); i++) Thread.Sleep(50);
        Debug.Assert(cond(), "Timed out: " + what);
    }

    public static void Run()
    {
        Phase4Host.Ensure();
        var (oldRpc, oldSessions, oldCoalesce) = (ChatBridge.Rpc, ChatBridge.Sessions, ChatBridge.Coalesce);
        var oldMax = SettingsRepository.GetMaxDailyRequests();
        var rpc = new FakeRpc();
        ChatBridge.Rpc = () => rpc;
        ChatBridge.Coalesce = TimeSpan.FromMilliseconds(300);
        ChatBridge.Attach();
        SettingsRepository.Set(SettingsRepository.KeyMaxDailyRequests, "9");

        var kid = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-9701", "BridgeKid", true);
        var holder = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-9702", "BridgeHolder", true);
        LimitRepository.Upsert(new LimitConfig { UserId = kid.Id, DailyMinutes = 120, ScheduleStart = new TimeOnly(0, 0), ScheduleEnd = new TimeOnly(23, 59) });
        LimitRepository.Delete(holder.Id);
        ChildLinkState.Set(kid.Sid, true);
        ChatBridge.Sessions = () => [new ActiveSession(1, kid.Sid, kid.Username, DateTime.Now)];
        ChatBridge.ResetUnread();
        ChatBridge.ClearRetry();

        var farDate = DateOnly.FromDateTime(DateTime.Now).AddDays(40);
        string Submit(string body)
        {
            var outcome = RequestSubmission.SubmitAsync(body, kid.Username, false, Phase4Host.Tracker, Phase4Host.Telegram, Phase4Host.Logger).GetAwaiter().GetResult();
            Debug.Assert(outcome.Created, "Submission works: " + outcome.Code);
            return rpc.Last(ChatBridge.OpUpsert).GetProperty("refId").GetString()!;
        }

        try
        {
            // Snapshot has every field of the fixture
            ChatBridge.PushSnapshotAsync("test").GetAwaiter().GetResult();
            var snapshot = rpc.Last(ChatBridge.OpSnapshot);
            var mine = snapshot.GetProperty("children").EnumerateArray().Single(c => c.GetProperty("sid").GetString() == kid.Sid);
            var fx = Fixture("fam.snapshot");
            Debug.Assert(Shape(snapshot, fx) && Shape(mine, fx.GetProperty("children")[0]), "Snapshot has every field of the fixture");
            Debug.Assert(mine.GetProperty("active").GetBoolean() && !mine.GetProperty("locked").GetBoolean() && mine.GetProperty("totalMin").GetInt32() == 120
                && mine.GetProperty("week").GetArrayLength() == 7 && mine.GetProperty("linkMode").GetString() == "required", "Snapshot values come from the PC");

            // Coalesced: ten changes in a second are one call
            var before = rpc.Of(ChatBridge.OpSnapshot).Count;
            Task.WaitAll(Enumerable.Range(0, 10).Select(_ => ChatBridge.PushSnapshotAsync("burst")).ToArray());
            Debug.Assert(rpc.Of(ChatBridge.OpSnapshot).Count == before + 1, "Coalesced");

            // A change is noticed without anyone calling the bridge; no change, no call
            ChatBridge.Tick();
            Thread.Sleep(700);
            Debug.Assert(rpc.Of(ChatBridge.OpSnapshot).Count == before + 1, "Unchanged state sends nothing");
            UsageRepository.AddMinutes(kid.Id, DateOnly.FromDateTime(DateTime.Now), 7);
            ChatBridge.Tick();
            WaitFor(() => rpc.Of(ChatBridge.OpSnapshot).Count == before + 2, "changed state is sent");
            Debug.Assert(rpc.Last(ChatBridge.OpSnapshot).GetProperty("children").EnumerateArray().Single(c => c.GetProperty("sid").GetString() == kid.Sid).GetProperty("usedMin").GetInt32() == 7, "Snapshot has the new usage");

            // Submission upserts a card
            var refId = Submit("""{"requestType":"extension","minutes":30,"reason":"PR sekolah"}""");
            var card = rpc.Last(ChatBridge.OpUpsert);
            Debug.Assert(card.GetProperty("refKind").GetString() == "grace" && card.GetProperty("state").GetString() == "pending" && card.GetProperty("kind").GetString() == "extra_time"
                && card.GetProperty("childSid").GetString() == kid.Sid && !card.TryGetProperty("queueSeq", out _)
                && Shape(card, Fixture("fam.card.upsert"), "queueSeq", "decidedMinutes", "declineReason"), "Submission upserts a card");
            var requestId = int.Parse(refId["req-".Length..]);

            // Any channel: the Telegram path is RequestDecision.Apply; less than asked is partial
            RequestDecision.Apply(requestId, true, 10, null, DateTime.Now);
            card = rpc.Last(ChatBridge.OpUpsert);
            Debug.Assert(card.GetProperty("refId").GetString() == refId && card.GetProperty("state").GetString() == "partial"
                && card.GetProperty("payload").GetProperty("decidedMinutes").GetInt32() == 10, "Any channel upserts (partial)");

            // A queued ask carries its queue seq, and applying it twice makes one card
            var item = new QueueItem(7007, kid.Sid, "extension", JsonDocument.Parse("""{"requestType":"extension","minutes":20,"reason":"queued"}""").RootElement.Clone(), 1);
            var upsertsBefore = rpc.Of(ChatBridge.OpUpsert).Count;
            QueueApply.ApplyAsync(item, Phase4Host.Tracker, Phase4Host.Telegram, Phase4Host.Logger).GetAwaiter().GetResult();
            QueueApply.ApplyAsync(item, Phase4Host.Tracker, Phase4Host.Telegram, Phase4Host.Logger).GetAwaiter().GetResult();
            var queued = rpc.Of(ChatBridge.OpUpsert).Skip(upsertsBefore).ToList();
            Debug.Assert(queued.Count == 1 && queued[0].GetProperty("queueSeq").GetInt64() == 7007 && queued[0].GetProperty("state").GetString() == "pending", "Queued ask links to its card, once");
            RequestDecision.Apply(int.Parse(queued[0].GetProperty("refId").GetString()!["req-".Length..]), true, 20, null, DateTime.Now);
            Debug.Assert(rpc.Last(ChatBridge.OpUpsert).GetProperty("state").GetString() == "approved", "Full grant is approved");
            var declineId = int.Parse(Submit("""{"requestType":"extension","minutes":15,"reason":"nope"}""")["req-".Length..]);
            RequestDecision.Apply(declineId, false, 0, "Besok saja", DateTime.Now);
            card = rpc.Last(ChatBridge.OpUpsert);
            Debug.Assert(card.GetProperty("state").GetString() == "declined" && card.GetProperty("payload").GetProperty("declineReason").GetString() == "Besok saja", "Decline upserts");

            // Partial schedule approval through resolve-request; without overrides nothing changes
            string Schedule(DateOnly day) => Submit($$"""{"requestType":"schedule_change","minutes":120,"reason":"libur","targetDate":"{{day:yyyy-MM-dd}}","requestedStart":"08:00","requestedEnd":"20:00"}""");
            HttpResponseMessage Resolve(string refId, object body)
            {
                var req = new { requestId = int.Parse(refId["req-".Length..]) };
                var json = JsonSerializer.Serialize(body);
                var merged = JsonSerializer.Serialize(new Dictionary<string, JsonElement>(JsonSerializer.Deserialize<Dictionary<string, JsonElement>>(JsonSerializer.Serialize(req))!
                    .Concat(JsonSerializer.Deserialize<Dictionary<string, JsonElement>>(json)!)));
                return Phase4Host.Http.PostAsync("/api/admin/resolve-request", new StringContent(merged, System.Text.Encoding.UTF8, "application/json")).GetAwaiter().GetResult();
            }
            var s1 = Schedule(farDate);
            Debug.Assert(Resolve(s1, new { action = "approve", minutes = 90, start = "09:00", end = "18:00" }).IsSuccessStatusCode, "Partial approval accepted");
            var exc = ScheduleExceptionRepository.GetForDate(kid.Id, farDate)!;
            Debug.Assert(exc.DailyMinutes == 90 && exc.ScheduleStart == new TimeOnly(9, 0) && exc.ScheduleEnd == new TimeOnly(18, 0), "Partial schedule approval: the parent's numbers");
            card = rpc.Last(ChatBridge.OpUpsert);
            Debug.Assert(card.GetProperty("state").GetString() == "partial" && card.GetProperty("kind").GetString() == "schedule" && card.GetProperty("payload").GetProperty("decidedMinutes").GetInt32() == 90, "Partial schedule card");
            var s2 = Schedule(farDate.AddDays(1));
            Debug.Assert(Resolve(s2, new { action = "approve", minutes = 120 }).IsSuccessStatusCode, "Approval with the asked minutes accepted");
            exc = ScheduleExceptionRepository.GetForDate(kid.Id, farDate.AddDays(1))!;
            Debug.Assert(exc.DailyMinutes == 120 && exc.ScheduleStart == new TimeOnly(8, 0) && exc.ScheduleEnd == new TimeOnly(20, 0)
                && rpc.Last(ChatBridge.OpUpsert).GetProperty("state").GetString() == "approved", "Without overrides the ask is applied as before");
            var s3 = Schedule(farDate.AddDays(2));
            Debug.Assert(Resolve(s3, new { action = "approve", minutes = 900 }).StatusCode == System.Net.HttpStatusCode.BadRequest
                && Resolve(s3, new { action = "approve", minutes = 60, start = "nope" }).StatusCode == System.Net.HttpStatusCode.BadRequest
                && GraceRequestRepository.GetById(int.Parse(s3["req-".Length..]))!.Status == "PENDING", "Bad overrides are refused before the request is claimed");
            Resolve(s3, new { action = "decline", reason = "tidak" });
            Debug.Assert(Resolve(s3, new { action = "approve", minutes = 60 }).StatusCode == System.Net.HttpStatusCode.Conflict, "Second decision loses");

            // Turn escalation: one card, made by the worker; an answer before escalation makes none
            var turnWorker = new TurnWorker(Phase4Host.Tracker, Phase4Host.Telegram, Phase4Host.Logger);
            TurnRequestRepository.DeleteOlderThan(DateOnly.MaxValue);
            var turn = TurnService.Create(kid.Id, holder.Id, DateTime.Now).Request!;
            var turnCards = rpc.Of(ChatBridge.OpUpsert).Count(c => c.GetProperty("refKind").GetString() == "turn");
            Debug.Assert(TurnService.Answer(turn.Id, holder.Id, "later", DateTime.Now), "Holder refuses");
            turnWorker.Tick(DateTime.Now);
            turnWorker.Tick(DateTime.Now);
            var turnUpserts = rpc.Of(ChatBridge.OpUpsert).Where(c => c.GetProperty("refKind").GetString() == "turn").ToList();
            Debug.Assert(turnUpserts.Count == turnCards + 1 && turnUpserts[^1].GetProperty("kind").GetString() == "turn" && turnUpserts[^1].GetProperty("state").GetString() == "pending"
                && turnUpserts[^1].GetProperty("childSid").GetString() == kid.Sid, "Turn escalation card, once");
            Debug.Assert(TurnService.Decide(turn.Id, "decline", null, "nanti", DateTime.Now), "Parent declines");
            Debug.Assert(rpc.Last(ChatBridge.OpUpsert).GetProperty("state").GetString() == "declined", "A decided turn updates its card");

            // The bridge never blocks: the VPS is gone, the ask still works, and the card is sent at the next connect
            rpc.Throw = true;
            var offlineRef = Submit0("""{"requestType":"extension","minutes":5,"reason":"offline"}""");
            Debug.Assert(offlineRef && ChatBridge.PendingUpserts == 1, "Bridge never blocks");
            rpc.Throw = false;
            var sent = rpc.Of(ChatBridge.OpUpsert).Count;
            ChatBridge.OnConnectedAsync().GetAwaiter().GetResult();
            Debug.Assert(rpc.Of(ChatBridge.OpUpsert).Count > sent && ChatBridge.PendingUpserts == 0, "A failed card is sent at the next connect");
            for (var i = 0; i < 60; i++) _ = ChatBridge.UpsertCard(new GraceRequest { Id = 90000 + i, UserId = kid.Id, Date = farDate, RequestedMinutes = 5, Reason = "x" });
            rpc.Connected = false;
            for (var i = 0; i < 60; i++) _ = ChatBridge.UpsertCard(new GraceRequest { Id = 91000 + i, UserId = kid.Id, Date = farDate, RequestedMinutes = 5, Reason = "x" });
            Debug.Assert(ChatBridge.PendingUpserts == ChatBridge.MaxPendingUpserts, "The retry list is capped at 50");
            ChatBridge.ClearRetry();
            rpc.Connected = true;

            // Unread
            Debug.Assert(ChatBridge.HandleUnread(JsonDocument.Parse($$"""{"childSid":"{{kid.Sid}}","count":3}""").RootElement) && ChatBridge.Unread(kid.Sid) == 3, "Unread");
            Debug.Assert(!ChatBridge.HandleUnread(JsonDocument.Parse("""{"count":"x"}""").RootElement) && !ChatBridge.HandleUnread(null), "Bad unread arguments are refused");
            var fixtureUnread = Fixture("fam.unread");
            Debug.Assert(fixtureUnread.GetProperty("count").GetInt32() == 3 && fixtureUnread.TryGetProperty("childSid", out _), "Unread fixture shape");

            TunnelFlagCheck(kid);
        }
        finally
        {
            ChatBridge.Rpc = oldRpc;
            ChatBridge.Sessions = oldSessions;
            ChatBridge.Coalesce = oldCoalesce;
            ChatBridge.Detach();
            ChatBridge.ClearRetry();
            ChatBridge.ResetUnread();
            SettingsRepository.Set(SettingsRepository.KeyMaxDailyRequests, oldMax.ToString());
            TurnRequestRepository.DeleteOlderThan(DateOnly.MaxValue);
            UserRepository.DeleteBySid(kid.Sid);
            UserRepository.DeleteBySid(holder.Sid);
        }
        Console.WriteLine("✅ Chat Bridge Passed.");

        // Submits without asserting the card: for the offline case, where the card cannot be read back.
        bool Submit0(string body) =>
            RequestSubmission.SubmitAsync(body, kid.Username, false, Phase4Host.Tracker, Phase4Host.Telegram, Phase4Host.Logger).GetAwaiter().GetResult().Created;
    }

    /// <summary>The tunnel worker sets LinkRuntime.TunnelConnected on welcome and clears it on disconnect, answers fam.unread, and pushes a snapshot on connect.</summary>
    private static void TunnelFlagCheck(User kid)
    {
        var oldReload = TunnelWorker.SettingsReload;
        TunnelWorker.SettingsReload = TimeSpan.FromMilliseconds(300);
        ChatBridge.Rpc = () => TunnelWorker.Current;
        using var vps = new FakeVps();
        using var cts = new CancellationTokenSource();
        var worker = new TunnelWorker(Phase4Host.Tracker, Phase4Host.Telegram, Phase4Host.Logger);
        try
        {
            VpsSecretStore.Save("secret-bridge");
            SettingsRepository.Set(SettingsRepository.KeyVpsUrl, vps.Url);
            SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, "true");
            Debug.Assert(!LinkRuntime.TunnelConnected, "No limit lifted before the tunnel is up");

            worker.StartAsync(cts.Token).GetAwaiter().GetResult();
            Debug.Assert(vps.Accept(TimeSpan.FromSeconds(15)) != null, "The worker connects out");
            vps.Next("hello", TimeSpan.FromSeconds(10));
            Debug.Assert(!LinkRuntime.TunnelConnected, "Not connected before the welcome");
            vps.Send(new Welcome(1, DateTimeOffset.UtcNow.ToUnixTimeSeconds(), 0));
            WaitFor(() => LinkRuntime.TunnelConnected && worker.Connected, "TunnelConnected set on welcome");

            // The first thing the bridge sends is the snapshot; answer every call until it shows up
            var seenSnapshot = false;
            for (var i = 0; i < 20 && !seenSnapshot; i++)
            {
                if (vps.Next("call", TimeSpan.FromSeconds(10)) is not { } call) break;
                seenSnapshot = call.GetProperty("op").GetString() == ChatBridge.OpSnapshot;
                vps.Send(new Reply(call.GetProperty("id").GetString()!, true, null));
            }
            Debug.Assert(seenSnapshot, "A snapshot goes out on connect");

            vps.Send(new Call("u-1", "fam.unread", JsonDocument.Parse($$"""{"childSid":"{{kid.Sid}}","count":4}""").RootElement.Clone()));
            Debug.Assert(vps.Next("reply", TimeSpan.FromSeconds(10)) is { } ur && ur.GetProperty("ok").GetBoolean() && ChatBridge.Unread(kid.Sid) == 4, "fam.unread handler stores the count");

            vps.Socket!.Abort();
            WaitFor(() => !worker.Connected && !LinkRuntime.TunnelConnected, "TunnelConnected cleared on disconnect");
        }
        finally
        {
            cts.Cancel();
            worker.StopAsync(CancellationToken.None).GetAwaiter().GetResult();
            TunnelWorker.SettingsReload = oldReload;
            VpsPairing.Disconnect();
            SettingsRepository.Set(SettingsRepository.KeyVpsUrl, "");
            LinkRuntime.TunnelConnected = false;
        }
    }
}
