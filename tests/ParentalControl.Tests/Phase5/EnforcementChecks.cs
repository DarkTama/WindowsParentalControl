using System.Diagnostics;
using System.Text.Json;
using ParentalControl.Core.Data;
using ParentalControl.Core.Links;
using ParentalControl.Core.Models;
using ParentalControl.Service;
using ParentalControl.Service.Tunnel;
using ParentalControl.Service.Web;
using ParentalControl.Tests.Phase4;

namespace ParentalControl.Tests.Phase5;

/// <summary>The mandatory phone link on the PC: cap, cover, heartbeat, snooze, fail-open and the status block.</summary>
internal static class EnforcementChecks
{
    private const string Sid = "S-1-5-21-999999999-999999999-999999999-9601";
    private static DateTime _t0;
    private static TimeSpan _skew;
    private static readonly List<int> Locked = [];
    private static readonly List<int> LoggedOff = [];
    private static User _kid = null!;
    private static LimitConfig _limit = null!;

    private static readonly DateOnly Today = DateOnly.FromDateTime(DateTime.Now);

    public static void Run()
    {
        Phase4Host.Ensure();
        _t0 = DateTime.Now;
        _skew = TimeSpan.Zero;
        LinkEnforcement.Now = () => _t0 + _skew;
        LinkEnforcement.LockSession = id => { Locked.Add(id); return true; };
        LinkEnforcement.ForceLogoff = id => { LoggedOff.Add(id); return true; };
        LinkEnforcement.Notice = (_, _) => { };

        _kid = UserRepository.Upsert(Sid, "EnfKid", true);
        _limit = new LimitConfig { UserId = _kid.Id, DailyMinutes = 120, ScheduleStart = new TimeOnly(0, 0), ScheduleEnd = new TimeOnly(23, 59) };
        LimitRepository.Upsert(_limit);
        SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, "true");
        SettingsRepository.Set(SettingsRepository.KeyVpsSecret, "test-secret");
        var oldRpc = LinkEndpoints.Rpc;
        LinkEndpoints.Rpc = () => null;

        try
        {
            RequiredUnlinked_Used15_NoLimitReachedLock_ButCover();
            RealLimitStillLocksWhenLinked();
            LinkScreenTimeNotCharged();
            StaleHeartbeatCharges();
            DeviceLinkedEvent_ClosesCover_AndAllowanceIsNormal();
            AgentAbsentInCover60s_LocksSession();
            CoverIdle3Minutes_LogsOff_ActiveInputDoesNot();
            VpsDown_NoCapAndEventLoggedOncePerDay();
            RemindSnoozeUntilNextDay();
            StatusPayloadMatchesAgentDto();
            ReconcileReadsDeviceList();
        }
        finally
        {
            LinkEndpoints.Rpc = oldRpc;
            LinkEnforcement.Now = () => DateTime.Now;
            LinkEnforcement.LockSession = SessionManagerLock;
            LinkEnforcement.Reset();
            LinkRuntime.TunnelConnected = false;
            ChildLinkState.Set(Sid, false);
            UserRepository.DeleteBySid(Sid);
        }
        Console.WriteLine("✅ Link enforcement (cap, cover, heartbeat, snooze, fail-open) verification passed.");
    }

    private static bool SessionManagerLock(int id) => ParentalControl.Core.Platform.SessionManager.LockSession(id);

    private static void Arrange(int used, bool linked, bool connected = true, LinkMode mode = LinkMode.Required)
    {
        _skew = TimeSpan.Zero;
        Locked.Clear(); LoggedOff.Clear();
        LinkEnforcement.Reset();
        LinkRuntime.TunnelConnected = connected;
        ChildLinkState.Set(Sid, linked);
        SettingsRepository.SetLinkMode(Sid, mode);
        UsageRepository.SetUsage(_kid.Id, Today, used);
        SettingsRepository.Set(LinkEnforcement.SnoozeKeyPrefix + Sid, "");
    }

    private static ActiveSession Session() => new(901, Sid, "EnfKid", DateTime.Now);
    private static UsageRecord? Usage() => UsageRepository.GetUsage(_kid.Id, Today);
    private static int Count(EventType t) =>
        EventRepository.GetEvents(_t0.Date, _t0.Date.AddDays(2), Sid).Count(e => e.EventType == t);

    private static void RequiredUnlinked_Used15_NoLimitReachedLock_ButCover()
    {
        Arrange(15, linked: false);
        var before = Count(EventType.LIMIT_REACHED);
        Debug.Assert(LinkEnforcement.CheckLimit(_kid, _limit, Usage()) == LimitVerdict.Cover, "Cap -> cover, never the normal lock");
        LinkEnforcement.RecordAgentPoll(Sid);
        LinkEnforcement.Tick([Session()]);
        Debug.Assert(Locked.Count == 0 && LoggedOff.Count == 0, "The cover does not lock at once");
        Debug.Assert(Count(EventType.LINK_COVER) >= 1, "LINK_COVER is logged");
        Debug.Assert(Count(EventType.LIMIT_REACHED) == before, "No LIMIT_REACHED for the cap");
        var block = LinkEnforcement.Status(_kid, _limit, Usage());
        Debug.Assert(block.state == "cover", "Status says cover");
        Arrange(5, linked: false);
        Debug.Assert(LinkEnforcement.Status(_kid, _limit, Usage()).state == "capped", "Under the free minutes: capped");
    }

    private static void RealLimitStillLocksWhenLinked()
    {
        Arrange(120, linked: true);
        Debug.Assert(LinkEnforcement.CheckLimit(_kid, _limit, Usage()) == LimitVerdict.LimitReached, "Linked child at the real limit locks");
        Arrange(15, linked: true);
        Debug.Assert(LinkEnforcement.CheckLimit(_kid, _limit, Usage()) == LimitVerdict.Ok, "Linked child with 15 used is fine");
        Arrange(120, linked: false);
        Debug.Assert(LinkEnforcement.CheckLimit(_kid, _limit, Usage()) == LimitVerdict.LimitReached, "Unlinked at the real limit: the real lock wins over the cover");
    }

    private static void LinkScreenTimeNotCharged()
    {
        Arrange(5, linked: false);
        LinkEnforcement.RecordLinkScreen(Sid, true);
        _skew = TimeSpan.FromSeconds(20);
        Debug.Assert(!LinkEnforcement.ShouldCharge(_kid, Usage()), "20 s fresh heartbeat -> no usage tick");
        Arrange(5, linked: false, mode: LinkMode.Remind);
        LinkEnforcement.RecordLinkScreen(Sid, true);
        Debug.Assert(LinkEnforcement.ShouldCharge(_kid, Usage()), "Remind is charged: an open window cannot stop the clock");
    }

    private static void StaleHeartbeatCharges()
    {
        Arrange(5, linked: false);
        LinkEnforcement.RecordLinkScreen(Sid, true);
        _skew = TimeSpan.FromSeconds(21);
        Debug.Assert(LinkEnforcement.ShouldCharge(_kid, Usage()), "Heartbeat older than 20 s -> charged again");
        LinkEnforcement.RecordLinkScreen(Sid, false);
        Debug.Assert(LinkEnforcement.ShouldCharge(_kid, Usage()), "Closed -> charged");
    }

    private static void DeviceLinkedEvent_ClosesCover_AndAllowanceIsNormal()
    {
        Arrange(15, linked: false);
        Debug.Assert(LinkEnforcement.CheckLimit(_kid, _limit, Usage()) == LimitVerdict.Cover, "Precondition: cover");
        var args = JsonSerializer.SerializeToElement(new { childSid = Sid, childName = "EnfKid", deviceName = "Pixel", pending = true });
        VpsNotices.HandleAsync(VpsNotices.DeviceLinked, args, null!, Phase4Host.Logger).GetAwaiter().GetResult();
        Debug.Assert(!ChildLinkState.IsLinked(Sid), "A pending phone does not link");
        args = JsonSerializer.SerializeToElement(new { childSid = Sid, childName = "EnfKid", deviceName = "Pixel" });
        VpsNotices.HandleAsync(VpsNotices.DeviceLinked, args, null!, Phase4Host.Logger).GetAwaiter().GetResult();
        Debug.Assert(ChildLinkState.IsLinked(Sid), "device.linked sets the state");
        Debug.Assert(LinkEnforcement.Status(_kid, _limit, Usage()).state == "none", "Gate None: cover closes");
        Debug.Assert(LinkEnforcement.CheckLimit(_kid, _limit, Usage()) == LimitVerdict.Ok, "Quota is the normal one");
        Debug.Assert(ChildAllowance.Total(_kid, 120, Usage()).Total == 120, "Full quota");
    }

    private static void AgentAbsentInCover60s_LocksSession()
    {
        Arrange(15, linked: false);
        var s = Session();
        LinkEnforcement.RecordAgentPoll(Sid);
        LinkEnforcement.Tick([s]);
        _skew = TimeSpan.FromSeconds(50);
        LinkEnforcement.RecordAgentPoll(Sid);
        _skew = TimeSpan.FromSeconds(100);
        LinkEnforcement.Tick([s]);
        Debug.Assert(Locked.Count == 0, "Agent polled 50 s ago: no lock");
        _skew = TimeSpan.FromSeconds(111);
        LinkEnforcement.Tick([s]);
        Debug.Assert(Locked.Count == 1 && Locked[0] == 901, "Killed Agent cannot beat the cover: 60 s without a poll locks");
    }

    private static void CoverIdle3Minutes_LogsOff_ActiveInputDoesNot()
    {
        Arrange(15, linked: false);
        var s = Session();
        LinkEnforcement.RecordAgentPoll(Sid);
        LinkEnforcement.Tick([s]);
        // Agent alive and the child is typing: the heartbeat reports 5 s idle.
        _skew = TimeSpan.FromSeconds(170);
        LinkEnforcement.RecordAgentPoll(Sid);
        LinkEnforcement.RecordLinkScreen(Sid, true, idleSeconds: 5);
        _skew = TimeSpan.FromSeconds(185);
        LinkEnforcement.RecordAgentPoll(Sid);
        LinkEnforcement.Tick([s]);
        Debug.Assert(LoggedOff.Count == 0 && Locked.Count == 0, "Active input does not log off");

        Arrange(15, linked: false);
        LinkEnforcement.RecordAgentPoll(Sid);
        LinkEnforcement.Tick([s]);
        var before = Count(EventType.LINK_COVER_LOGOFF);
        for (var sec = 30; sec <= 181; sec += 30) { _skew = TimeSpan.FromSeconds(sec); LinkEnforcement.RecordAgentPoll(Sid); }
        LinkEnforcement.Tick([s]);
        Debug.Assert(LoggedOff.Count == 1 && LoggedOff[0] == 901, "3 minutes without input logs off");
        Debug.Assert(Count(EventType.LINK_COVER_LOGOFF) == before + 1, "LINK_COVER_LOGOFF is logged");
    }

    private static void VpsDown_NoCapAndEventLoggedOncePerDay()
    {
        Arrange(15, linked: false, connected: false);
        Debug.Assert(ChildAllowance.Total(_kid, 120, Usage()).Total == 120, "Tunnel down: no cap");
        Debug.Assert(LinkEnforcement.CheckLimit(_kid, _limit, Usage()) == LimitVerdict.Ok, "Tunnel down: no cover");
        var before = Count(EventType.LINK_SKIPPED_VPS_DOWN);
        LinkEnforcement.Tick([Session()]);
        LinkEnforcement.Tick([Session()]);
        _skew = TimeSpan.FromMinutes(30);
        LinkEnforcement.Tick([Session()]);
        Debug.Assert(Count(EventType.LINK_SKIPPED_VPS_DOWN) == before + 1, "Fail-open is visible, once a day");
    }

    private static void RemindSnoozeUntilNextDay()
    {
        Arrange(0, linked: false, mode: LinkMode.Remind);
        Debug.Assert(!LinkEnforcement.IsSnoozed(Sid), "Not snoozed at first");
        Debug.Assert(LinkEnforcement.Snooze(Sid) && LinkEnforcement.IsSnoozed(Sid), "Nanti snoozes");
        Debug.Assert(SettingsRepository.Get(LinkEnforcement.SnoozeKeyPrefix + Sid, "") == _t0.ToString("yyyy-MM-dd"), "The date is stored in link_snooze_<sid>");
        _skew = TimeSpan.FromDays(1);
        Debug.Assert(!LinkEnforcement.IsSnoozed(Sid), "The next day it shows again");
        Arrange(0, linked: false, mode: LinkMode.Required);
        Debug.Assert(!LinkEnforcement.Snooze(Sid), "Required has no Nanti");
    }

    private static void StatusPayloadMatchesAgentDto()
    {
        Arrange(15, linked: false);
        var saved = LinkEndpoints.ResolveCallerSid;
        LinkEndpoints.ResolveCallerSid = _ => Sid;
        try
        {
            var r = Phase4Host.Http.GetAsync("/api/agent/status?user=EnfKid").GetAwaiter().GetResult();
            var root = JsonDocument.Parse(r.Content.ReadAsStringAsync().GetAwaiter().GetResult()).RootElement;
            Debug.Assert(root.TryGetProperty("link", out var link), "link block present");
            var keys = link.EnumerateObject().Select(p => p.Name).OrderBy(x => x).ToArray();
            var expected = new[] { "connected", "coverIdleMinutes", "coverSecondsLeft", "freeMinutes", "linked", "mode", "reopenMinutes", "snoozed", "state", "usedMinutes" };
            Debug.Assert(keys.SequenceEqual(expected), "link keys are the Agent DTO's: " + string.Join(",", keys));
            Debug.Assert(link.GetProperty("mode").GetString() == "required" && link.GetProperty("state").GetString() == "cover"
                && link.GetProperty("freeMinutes").GetInt32() == 15 && link.GetProperty("usedMinutes").GetInt32() == 15
                && link.GetProperty("coverIdleMinutes").GetInt32() == 3 && link.GetProperty("reopenMinutes").GetInt32() == 10, "link values");

            // The two Agent endpoints: caller from the TCP owner, never from the body.
            var screen = Phase4Host.Http.PostAsync("/api/agent/link/screen", new StringContent("{\"open\":true,\"idleSeconds\":4}", System.Text.Encoding.UTF8, "application/json")).GetAwaiter().GetResult();
            Debug.Assert((int)screen.StatusCode == 200 && LinkEnforcement.IsScreenFresh(Sid), "link/screen marks the heartbeat");
            LinkEnforcement.RecordLinkScreen(Sid, false);
            LinkEndpoints.ResolveCallerSid = _ => null;
            var denied = Phase4Host.Http.PostAsync("/api/agent/link/screen", new StringContent("{\"open\":true}", System.Text.Encoding.UTF8, "application/json")).GetAwaiter().GetResult();
            Debug.Assert((int)denied.StatusCode == 403 && !LinkEnforcement.IsScreenFresh(Sid), "No caller, no heartbeat");
        }
        finally { LinkEndpoints.ResolveCallerSid = saved; }
    }

    private static void ReconcileReadsDeviceList()
    {
        Arrange(0, linked: false);
        var list = JsonSerializer.SerializeToElement(new object[]
        {
            new { id = "d1", childSid = Sid, kind = "pc", status = "active" },
            new { id = "d2", childSid = Sid, kind = "phone", status = "active" },
        });
        LinkEnforcement.Reconcile(list);
        Debug.Assert(ChildLinkState.IsLinked(Sid), "devices.list with an active phone links the child");
        LinkEnforcement.Reconcile(JsonSerializer.SerializeToElement(new object[] { new { id = "d1", childSid = Sid, kind = "pc", status = "active" } }));
        Debug.Assert(!ChildLinkState.IsLinked(Sid), "Only a pc device: not linked");
    }
}
