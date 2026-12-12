using System.Collections.Concurrent;
using System.Globalization;
using System.Text.Json;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Core.Services;
using ParentalControl.Core.Turns;
using ParentalControl.Service.Tunnel;

namespace ParentalControl.Service.Chat;

/// <summary>
/// Mirrors what the family chat on the VPS shows: a snapshot of the PC (<c>fam.snapshot</c>), one card per request
/// or turn (<c>fam.card.upsert</c>), and the unread count the VPS tells us (<c>fam.unread</c>, VPS to PC).
/// Nothing here may block or fail the original action: every send is fire-and-forget and a failed upsert waits in a
/// short list (50, newest wins per card) until the next connect, which also resyncs every open request.
///
/// Mapping to the card <c>state</c> (the VPS never moves a final state back to <c>pending</c>):
/// <code>
/// GraceRequest.Status  PENDING -> pending | APPROVED -> approved (partial when less than asked) | DECLINED -> declined
/// TurnStatus           ASKING, ESCALATED -> pending | COUNTDOWN, HANDOVER, DONE -> approved | DECLINED -> declined | CANCELLED -> cancelled
/// </code>
/// </summary>
public static class ChatBridge
{
    public const string OpSnapshot = "fam.snapshot";
    public const string OpUpsert = "fam.card.upsert";
    public const string OpUnread = "fam.unread";
    public const int MaxPendingUpserts = 50;

    /// <summary>The tunnel. Tests replace it with a fake.</summary>
    public static Func<ITunnelRpc?> Rpc = () => TunnelWorker.Current;
    /// <summary>The signed-in sessions, for the snapshot. The tunnel worker points it at the session tracker.</summary>
    public static Func<IEnumerable<ActiveSession>> Sessions = static () => [];
    public static Func<DateTime> Now = static () => DateTime.Now;
    /// <summary>Bursts of changes become one snapshot this long after the first. Fields so the checks can shorten them.</summary>
    public static TimeSpan Coalesce = TimeSpan.FromSeconds(2);
    /// <summary>How often the PC state is compared with the last one sent, and the longest silence while a child is signed in.</summary>
    public static TimeSpan Poll = TimeSpan.FromSeconds(5);
    public static TimeSpan Refresh = TimeSpan.FromSeconds(60);
    private static readonly TimeSpan CallTimeout = TimeSpan.FromSeconds(10);

    private static readonly object Gate = new();
    private static Task? _scheduled;
    private static string _lastKey = "";
    private static DateTime _lastSent = DateTime.MinValue;
    private static readonly Dictionary<string, object> Retry = new();
    private static readonly List<string> RetryOrder = [];
    private static readonly ConcurrentDictionary<string, int> UnreadBySid = new(StringComparer.Ordinal);
    private static int _attached;

    // ---- wiring -------------------------------------------------------------------------------------------------

    /// <summary>Starts listening to every decision, from any channel. Idempotent.</summary>
    public static void Attach()
    {
        if (Interlocked.Exchange(ref _attached, 1) == 1) return;
        RequestDecision.Decided += OnDecided;
        TurnService.Changed += OnTurnChanged;
    }

    public static void Detach()
    {
        if (Interlocked.Exchange(ref _attached, 0) == 0) return;
        RequestDecision.Decided -= OnDecided;
        TurnService.Changed -= OnTurnChanged;
    }

    private static void OnDecided(RequestDecisionResult result)
    {
        if (result.Request is not { } req) return;
        var state = result.Outcome switch
        {
            RequestOutcome.Declined => "declined",
            RequestOutcome.Approved or RequestOutcome.ScheduleApproved => result.Partial ? "partial" : "approved",
            _ => null
        };
        if (state == null) return;
        _ = UpsertCard(req, state, decidedMinutes: result.Outcome == RequestOutcome.Declined ? null : result.Minutes);
        _ = PushSnapshotAsync("decision");
    }

    private static void OnTurnChanged(TurnRequest row)
    {
        // A turn only has a card once a parent was told (TurnWorker sends that one); answers before that stay between the children.
        if (!row.Notified) return;
        _ = UpsertCard(row);
    }

    /// <summary>Called by the tunnel worker when the VPS welcomed us: resend what failed, then everything still open.</summary>
    public static async Task OnConnectedAsync()
    {
        lock (Gate) { _lastKey = ""; }
        await PushSnapshotAsync("connect");
        await FlushRetryAsync();
        await ResyncOpenAsync();
    }

    /// <summary>One tunnel session: a connect push, then a look at the PC every <see cref="Poll"/>.</summary>
    public static async Task RunAsync(CancellationToken ct)
    {
        try
        {
            await OnConnectedAsync();
            while (!ct.IsCancellationRequested)
            {
                await Task.Delay(Poll, ct);
                Tick();
            }
        }
        catch (OperationCanceledException) { }
        catch { /* the bridge never takes the tunnel down */ }
    }

    /// <summary>
    /// Pushes a snapshot when the PC state differs from the last one sent, or when <see cref="Refresh"/> passed and a child
    /// is signed in. This is how sign-in, sign-out, lock and grants (from any channel) reach the chat without those
    /// code paths knowing about it.
    /// </summary>
    public static void Tick()
    {
        try
        {
            var snapshot = SnapshotBuilder.Build(Sessions(), Now());
            string key; DateTime last;
            lock (Gate) { key = _lastKey; last = _lastSent; }
            if (SnapshotBuilder.Key(snapshot) != key) _ = PushSnapshotAsync("change");
            else if (snapshot.Children.Any(c => c.Active) && DateTime.UtcNow - last >= Refresh) _ = PushSnapshotAsync("tick");
        }
        catch { }
    }

    // ---- snapshots ----------------------------------------------------------------------------------------------

    /// <summary>Sends one snapshot, a <see cref="Coalesce"/> after the first request; every caller in that window shares it.</summary>
    public static Task PushSnapshotAsync(string reason)
    {
        lock (Gate)
        {
            return _scheduled ??= Task.Run(async () =>
            {
                await Task.Delay(Coalesce);
                lock (Gate) { _scheduled = null; }
                await SendSnapshotAsync();
            });
        }
    }

    private static async Task SendSnapshotAsync()
    {
        try
        {
            if (Rpc() is not { Connected: true } rpc) return;
            var snapshot = SnapshotBuilder.Build(Sessions(), Now());
            using var cts = new CancellationTokenSource(CallTimeout);
            await rpc.CallAsync(OpSnapshot, snapshot, cts.Token);
            lock (Gate) { _lastKey = SnapshotBuilder.Key(snapshot); _lastSent = DateTime.UtcNow; }
        }
        catch { /* offline or refused: the next change or connect sends it again */ }
    }

    // ---- cards --------------------------------------------------------------------------------------------------

    public static string RefId(GraceRequest r) => "req-" + r.Id.ToString(CultureInfo.InvariantCulture);
    public static string RefId(TurnRequest r) => "turn-" + r.Id.ToString(CultureInfo.InvariantCulture);

    /// <summary>
    /// Upserts the card of a time or schedule request. <paramref name="state"/> null means what the row says
    /// (a final state set by the caller is more exact: approved or partial). <paramref name="queueSeq"/> ties a request that
    /// came out of the VPS queue to the <c>queued</c> card the VPS made for it.
    /// </summary>
    public static Task UpsertCard(GraceRequest req, string? state = null, long? queueSeq = null, int? decidedMinutes = null)
    {
        try
        {
            var child = UserRepository.GetById(req.UserId);
            if (child == null) return Task.CompletedTask;
            var isSchedule = req.RequestType == "schedule_change";
            state ??= req.Status switch { "APPROVED" => "approved", "DECLINED" => "declined", _ => "pending" };

            var payload = new Dictionary<string, object?>
            {
                ["minutes"] = req.RequestedMinutes,
                ["reason"] = req.Reason,
                ["decidedMinutes"] = decidedMinutes,
                ["declineReason"] = req.DeclineReason,
            };
            if (isSchedule)
            {
                payload["targetDate"] = (req.TargetDate ?? req.Date).ToString("yyyy-MM-dd", CultureInfo.InvariantCulture);
                payload["start"] = req.RequestedStart?.ToString("HH:mm", CultureInfo.InvariantCulture);
                payload["end"] = req.RequestedEnd?.ToString("HH:mm", CultureInfo.InvariantCulture);
            }
            return SendUpsert(new CardUpsert("grace", RefId(req), child.Sid, isSchedule ? "schedule" : "extra_time", state, payload, queueSeq));
        }
        catch { return Task.CompletedTask; }
    }

    /// <summary>Upserts the card of a turn request (only asked for once it reached a parent, or was decided after that).</summary>
    public static Task UpsertCard(TurnRequest turn)
    {
        try
        {
            var requester = UserRepository.GetById(turn.RequesterId);
            if (requester == null) return Task.CompletedTask;
            var state = turn.Status switch
            {
                TurnStatus.ASKING or TurnStatus.ESCALATED => "pending",
                TurnStatus.DECLINED => "declined",
                TurnStatus.CANCELLED => "cancelled",
                _ => "approved"
            };
            var payload = new Dictionary<string, object?>
            {
                ["requester"] = requester.Username,
                ["holder"] = UserRepository.GetById(turn.HolderId)?.Username,
                ["escalationReason"] = turn.EscalationReason,
                ["declineReason"] = turn.DeclineReason,
                ["decidedBy"] = turn.DecidedBy,
            };
            return SendUpsert(new CardUpsert("turn", RefId(turn), requester.Sid, "turn", state, payload, null));
        }
        catch { return Task.CompletedTask; }
    }

    /// <summary>The <c>fam.card.upsert</c> arguments (fixture fam.card.upsert.json).</summary>
    private sealed record CardUpsert(string RefKind, string RefId, string ChildSid, string Kind, string State,
        Dictionary<string, object?> Payload, long? QueueSeq);

    private static async Task SendUpsert(CardUpsert upsert)
    {
        // Absent, not null: the VPS reads a missing field as "not set".
        upsert = upsert with { Payload = upsert.Payload.Where(p => p.Value != null).ToDictionary(p => p.Key, p => p.Value) };
        try
        {
            if (Rpc() is not { Connected: true } rpc) { Remember(upsert); return; }
            using var cts = new CancellationTokenSource(CallTimeout);
            await rpc.CallAsync(OpUpsert, upsert, cts.Token);
        }
        catch { Remember(upsert); }
    }

    /// <summary>The newest failed upsert per card, at most <see cref="MaxPendingUpserts"/> cards; the oldest is dropped first.</summary>
    private static void Remember(CardUpsert upsert)
    {
        lock (Gate)
        {
            var key = upsert.RefKind + ":" + upsert.RefId;
            // A queueSeq from an earlier failed upsert of the same card must not be lost.
            if (Retry.TryGetValue(key, out var old) && old is CardUpsert o && upsert.QueueSeq == null) upsert = upsert with { QueueSeq = o.QueueSeq };
            if (!Retry.ContainsKey(key)) RetryOrder.Add(key);
            Retry[key] = upsert;
            while (RetryOrder.Count > MaxPendingUpserts)
            {
                Retry.Remove(RetryOrder[0]);
                RetryOrder.RemoveAt(0);
            }
        }
    }

    public static int PendingUpserts { get { lock (Gate) return Retry.Count; } }

    public static void ClearRetry() { lock (Gate) { Retry.Clear(); RetryOrder.Clear(); } }

    private static async Task FlushRetryAsync()
    {
        List<CardUpsert> items;
        lock (Gate)
        {
            items = RetryOrder.Select(k => (CardUpsert)Retry[k]).ToList();
            Retry.Clear();
            RetryOrder.Clear();
        }
        foreach (var item in items) await SendUpsert(item);
    }

    /// <summary>A full resync of what is still open, so a card missed while offline appears without anyone asking.</summary>
    private static async Task ResyncOpenAsync()
    {
        try
        {
            foreach (var req in GraceRequestRepository.GetRecentRequests(50).Where(r => r.Status == "PENDING"))
                await UpsertCard(req);
            foreach (var turn in TurnRequestRepository.GetLive().Where(t => t.Notified && t.Status is TurnStatus.ASKING or TurnStatus.ESCALATED))
                await UpsertCard(turn);
        }
        catch { }
    }

    // ---- unread (VPS to PC) -------------------------------------------------------------------------------------

    /// <summary>Handles the <c>fam.unread</c> call: <c>{childSid, count}</c>. False when the arguments are unusable.</summary>
    public static bool HandleUnread(JsonElement? args)
    {
        if (args is not { ValueKind: JsonValueKind.Object } a
            || !a.TryGetProperty("childSid", out var sid) || sid.ValueKind != JsonValueKind.String || string.IsNullOrEmpty(sid.GetString())
            || !a.TryGetProperty("count", out var count) || !count.TryGetInt32(out var n)) return false;
        UnreadBySid[sid.GetString()!] = Math.Max(0, n);
        return true;
    }

    /// <summary>Unread chat messages of a child, as last told by the VPS (0 when unknown).</summary>
    public static int Unread(string sid) => UnreadBySid.TryGetValue(sid, out var n) ? n : 0;

    public static void ResetUnread() => UnreadBySid.Clear();
}
