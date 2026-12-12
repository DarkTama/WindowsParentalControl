using System.Collections.Concurrent;
using System.Globalization;
using ParentalControl.Core.Data;
using ParentalControl.Core.Links;
using ParentalControl.Core.Models;
using ParentalControl.Core.Platform;
using ParentalControl.Service.Tunnel;
using ParentalControl.Service.Web;

namespace ParentalControl.Service;

/// <summary>What the usage tick does when a child has used up the allowance.</summary>
public enum LimitVerdict
{
    /// <summary>Time is left.</summary>
    Ok,
    /// <summary>Only the phone-link cap is used up: show the cover, never the "limit reached" lock.</summary>
    Cover,
    /// <summary>The real daily limit is used up: lock as always.</summary>
    LimitReached
}

/// <summary>
/// Service-side rules of the mandatory phone link: cap versus real limit, the cover (Agent absent, no input), the
/// link-screen heartbeat that stops usage being charged, snooze, and fail-open logging. Everything time- or
/// session-dependent goes through the delegates below so tests drive it with a fake clock and fake sessions.
/// </summary>
public static class LinkEnforcement
{
    /// <summary>A link-screen heartbeat counts as fresh for this long.</summary>
    public static readonly TimeSpan ScreenFresh = TimeSpan.FromSeconds(20);
    /// <summary>Cover is shown and the Agent has not polled for this long: the session is locked.</summary>
    public static readonly TimeSpan AgentAbsent = TimeSpan.FromSeconds(60);
    public const string SnoozeKeyPrefix = "link_snooze_";

    public static Func<DateTime> Now = () => DateTime.Now;
    public static Func<int, bool> LockSession = SessionManager.LockSession;
    public static Func<int, bool> ForceLogoff = SessionManager.ForceLogoff;
    /// <summary>Shows a short notice in the session before it is logged off.</summary>
    public static Action<int, string> Notice = (sessionId, text) =>
        NotificationManager.SendMessage(sessionId, "Parental Control", text, isWarning: true, timeoutSeconds: 5, wait: true);

    private static readonly ConcurrentDictionary<string, DateTime> LinkScreen = new(StringComparer.OrdinalIgnoreCase);
    private static readonly ConcurrentDictionary<string, DateTime> AgentSeen = new(StringComparer.OrdinalIgnoreCase);
    private static readonly ConcurrentDictionary<string, DateTime> CoverSince = new(StringComparer.OrdinalIgnoreCase);
    private static readonly ConcurrentDictionary<string, DateTime> LastInput = new(StringComparer.OrdinalIgnoreCase);
    private static bool _wasConnected;

    public static void Reset()
    {
        LinkScreen.Clear(); AgentSeen.Clear(); CoverSince.Clear(); LastInput.Clear();
        _wasConnected = false;
    }

    // ---- what the Agent tells us --------------------------------------------------------------------------------

    /// <summary>The Agent polled the status; proof that it is alive in this child's session.</summary>
    public static void RecordAgentPoll(string sid) => AgentSeen[sid] = Now();

    /// <summary>
    /// The link window or cover is the foreground window. <paramref name="idleSeconds"/> is the time since the last
    /// keyboard or mouse input, measured by the Agent; absent means "unknown, change nothing".
    /// </summary>
    public static void RecordLinkScreen(string sid, bool open, int? idleSeconds = null)
    {
        var now = Now();
        if (open) LinkScreen[sid] = now; else LinkScreen.TryRemove(sid, out _);
        if (open && idleSeconds is { } idle) LastInput[sid] = now - TimeSpan.FromSeconds(Math.Max(0, idle));
    }

    public static bool IsScreenFresh(string sid) =>
        LinkScreen.TryGetValue(sid, out var at) && Now() - at <= ScreenFresh;

    // ---- decisions -----------------------------------------------------------------------------------------------

    /// <summary>
    /// Usage is not charged while the link screen is fresh and the child is held to the cap. Remind and Off modes
    /// are charged as usual, so an open window cannot be used to stop the clock.
    /// </summary>
    public static bool ShouldCharge(User user, UsageRecord? usage)
    {
        if (!IsScreenFresh(user.Sid)) return true;
        return !LinkRuntime.Gate(user, usage?.MinutesUsed ?? 0, Now()).IsCapped;
    }

    /// <summary>The usage tick's decision for one child with a limit.</summary>
    public static LimitVerdict CheckLimit(User user, LimitConfig limit, UsageRecord? usage)
    {
        var used = usage?.MinutesUsed ?? 0;
        var real = ChildStatus.Total(limit.DailyMinutes, usage);
        if (used >= real) return LimitVerdict.LimitReached;
        var capped = ChildAllowance.Total(user, limit.DailyMinutes, usage).Total;
        return used >= capped ? LimitVerdict.Cover : LimitVerdict.Ok;
    }

    /// <summary>The link block of <c>/api/agent/status</c>.</summary>
    public static LinkStatusBlock Status(User user, LimitConfig? limit, UsageRecord? usage)
    {
        var used = usage?.MinutesUsed ?? 0;
        var mode = SettingsRepository.GetLinkMode(user.Sid);
        var gate = LinkRuntime.Gate(user, used, Now());
        var state = "none";
        if (limit != null && gate.IsCapped)
            state = CheckLimit(user, limit, usage) == LimitVerdict.Cover ? "cover" : "capped";
        var idleMin = SettingsRepository.GetLinkCoverIdleMinutes();
        int? coverSeconds = null;
        if (state == "cover")
        {
            var last = LastInput.TryGetValue(user.Sid, out var li) ? li : CoverSince.TryGetValue(user.Sid, out var cs) ? cs : Now();
            coverSeconds = Math.Max(0, (int)(TimeSpan.FromMinutes(idleMin) - (Now() - last)).TotalSeconds);
        }
        return new LinkStatusBlock(
            mode: mode.ToString().ToLowerInvariant(),
            state: state,
            freeMinutes: SettingsRepository.GetLinkFreeMinutes(),
            usedMinutes: used,
            coverIdleMinutes: idleMin,
            reopenMinutes: SettingsRepository.GetLinkReopenMinutes(),
            linked: ChildLinkState.IsLinked(user.Sid),
            snoozed: IsSnoozed(user.Sid),
            connected: LinkRuntime.Paired() && LinkRuntime.TunnelConnected,
            coverSecondsLeft: coverSeconds);
    }

    // ---- snooze (Remind only) ------------------------------------------------------------------------------------

    public static bool IsSnoozed(string sid) =>
        SettingsRepository.Get(SnoozeKeyPrefix + sid, "") == Now().ToString("yyyy-MM-dd", CultureInfo.InvariantCulture);

    /// <summary>"Nanti": only in Remind mode. Required has no such button.</summary>
    public static bool Snooze(string sid)
    {
        if (SettingsRepository.GetLinkMode(sid) != LinkMode.Remind) return false;
        SettingsRepository.Set(SnoozeKeyPrefix + sid, Now().ToString("yyyy-MM-dd", CultureInfo.InvariantCulture));
        return true;
    }

    // ---- events from the VPS --------------------------------------------------------------------------------------

    /// <summary><c>device.linked</c> (not pending): the child is linked, the gate opens at once.</summary>
    public static void OnLinked(string sid)
    {
        if (string.IsNullOrEmpty(sid)) return;
        ChildLinkState.Set(sid, true, Now());
        CoverSince.TryRemove(sid, out _);
        LastInput.TryRemove(sid, out _);
    }

    /// <summary>Reads a <c>devices.list</c> answer into the stored link state.</summary>
    public static void Reconcile(System.Text.Json.JsonElement? data)
    {
        if (data is not { ValueKind: System.Text.Json.JsonValueKind.Array } arr) return;
        var rows = new List<DeviceRow>();
        foreach (var e in arr.EnumerateArray())
        {
            if (e.ValueKind != System.Text.Json.JsonValueKind.Object) continue;
            string S(string n) => e.TryGetProperty(n, out var v) && v.ValueKind == System.Text.Json.JsonValueKind.String ? v.GetString() ?? "" : "";
            // An older VPS sends no kind: its devices are phones.
            var kind = S("kind") is { Length: > 0 } k ? k : "phone";
            var status = S("status") is { Length: > 0 } st ? st : "active";
            if (e.TryGetProperty("revoked", out var rv) && rv.ValueKind == System.Text.Json.JsonValueKind.True) status = "revoked";
            rows.Add(new DeviceRow(S("id"), S("childSid"), kind, status));
        }
        ChildLinkState.Reconcile(rows, Now());
    }

    // ---- the periodic check ---------------------------------------------------------------------------------------

    /// <summary>
    /// Every few seconds: cover rules, once-a-day events, and a <c>devices.list</c> when the tunnel has just connected.
    /// <paramref name="afterLock"/> lets the caller update its own session bookkeeping when the cover locked a session.
    /// </summary>
    public static void Tick(IEnumerable<ActiveSession> sessions, Action<int, string>? afterLock = null)
    {
        var now = Now();
        var today = DateOnly.FromDateTime(now);
        var paired = LinkRuntime.Paired();
        var connected = LinkRuntime.TunnelConnected;

        foreach (var session in sessions)
        {
            var user = UserRepository.GetBySid(session.UserSid);
            if (user is not { IsRestricted: true }) continue;
            var sid = user.Sid;

            // Fail-open must be visible: once a day when Required would have applied.
            if (paired && !connected && SettingsRepository.GetLinkMode(sid) == LinkMode.Required && !ChildLinkState.IsLinked(sid))
                LogOncePerDay(sid, EventType.LINK_SKIPPED_VPS_DOWN, "VPS unreachable, link not required", now);

            if (session.IsLocked) { CoverSince.TryRemove(sid, out _); continue; }

            var limit = ScheduleRepository.GetEffectiveLimit(user.Id, now.DayOfWeek, today);
            var usage = UsageRepository.GetUsage(user.Id, today);
            var gate = LinkRuntime.Gate(user, usage?.MinutesUsed ?? 0, now);
            if (limit == null || !gate.IsCapped) { CoverSince.TryRemove(sid, out _); continue; }

            LogOncePerDay(sid, EventType.LINK_CAP_STARTED, $"Free minutes: {gate.FreeMinutes}", now);
            if (CheckLimit(user, limit, usage) != LimitVerdict.Cover) { CoverSince.TryRemove(sid, out _); continue; }

            var since = CoverSince.GetOrAdd(sid, _ =>
            {
                EventRepository.LogEvent(sid, EventType.LINK_COVER, $"Used {usage?.MinutesUsed ?? 0} of {gate.FreeMinutes} free minutes");
                return now;
            });

            // The Agent has to be alive to show the cover; killing it must not beat the cover.
            var lastSeen = AgentSeen.TryGetValue(sid, out var seen) && seen > since ? seen : since;
            if (now - lastSeen >= AgentAbsent)
            {
                if (LockSession(session.SessionId)) afterLock?.Invoke(session.SessionId, "Link cover without Agent - workstation locked");
                CoverSince.TryRemove(sid, out _);
                continue;
            }

            var last = LastInput.TryGetValue(sid, out var input) && input > since ? input : since;
            if (now - last >= TimeSpan.FromMinutes(SettingsRepository.GetLinkCoverIdleMinutes()))
            {
                EventRepository.LogEvent(sid, EventType.LINK_COVER_LOGOFF, "No input while the link cover was shown");
                Notice(session.SessionId, SettingsRepository.Get(SettingsRepository.KeyLanguagePreset, "id") == "en"
                    ? "Signed out: link a phone to keep using this PC."
                    : "Keluar otomatis: hubungkan HP untuk memakai PC ini.");
                ForceLogoff(session.SessionId);
                CoverSince.TryRemove(sid, out _);
                LastInput.TryRemove(sid, out _);
            }
        }
    }

    /// <summary>
    /// Call on every tick with the tunnel; on the edge "not connected" to "connected" it asks the VPS for the device list.
    /// Failures are silent: the stored state stays, and the next connect tries again.
    /// </summary>
    public static async Task ReconcileOnConnectAsync(CancellationToken ct = default)
    {
        var rpc = LinkEndpoints.Rpc();
        var connected = rpc is { Connected: true };
        var edge = connected && !_wasConnected;
        _wasConnected = connected;
        if (!edge || rpc == null) return;
        try
        {
            Reconcile(await rpc.CallAsync("devices.list", null, ct));
        }
        catch (Exception)
        {
            _wasConnected = false; // try again on the next tick
        }
    }

    private static void LogOncePerDay(string sid, EventType type, string details, DateTime now)
    {
        var from = now.Date;
        if (EventRepository.GetEvents(from, from.AddDays(1), sid).Any(e => e.EventType == type)) return;
        EventRepository.LogEvent(sid, type, details);
    }
}

/// <summary>The <c>link</c> object of the agent status. Field names are the wire names.</summary>
public sealed record LinkStatusBlock(string mode, string state, int freeMinutes, int usedMinutes, int coverIdleMinutes,
    int reopenMinutes, bool linked, bool snoozed, bool connected, int? coverSecondsLeft);
