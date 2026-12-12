using System.Diagnostics;
using ParentalControl.Core.Data;
using ParentalControl.Core.Links;
using ParentalControl.Core.Models;

namespace ParentalControl.Tests.Phase5;

/// <summary>The mandatory phone link: LinkGate, ChildAllowance and the stored link state.</summary>
internal static class AllowanceChecks
{
    public static void Run()
    {
        var kid = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-9501", "LinkKid", true);
        var now = new DateTime(2026, 12, 12, 10, 0, 0);
        ChildLinkState.Set(kid.Sid, false);
        SettingsRepository.SetLinkMode(kid.Sid, LinkMode.Required);

        Debug.Assert(SettingsRepository.GetLinkMode("S-unknown") == LinkMode.Required, "Default link mode is required");
        Debug.Assert(SettingsRepository.GetLinkFreeMinutes() == 15, "Default free minutes 15");

        Debug.Assert(LinkGate.Evaluate(kid, tunnelConnected: true, paired: true, now, used: 0, 15, false).State == LinkGateState.Capped, "Required + unlinked is capped");
        Debug.Assert(LinkGate.Evaluate(kid, true, true, now, used: 15, 15, false).State == LinkGateState.Cover, "Used up -> cover");
        Debug.Assert(LinkGate.Evaluate(kid, tunnelConnected: false, true, now, 99, 15, false).State == LinkGateState.None, "VPS unreachable -> no limit");
        Debug.Assert(LinkGate.Evaluate(kid, true, paired: false, now, 99, 15, false).State == LinkGateState.None, "Not paired -> no limit");

        SettingsRepository.SetLinkMode(kid.Sid, LinkMode.Remind);
        Debug.Assert(LinkGate.Evaluate(kid, true, true, now, 99, 15, false).State == LinkGateState.None, "Remind never caps");
        SettingsRepository.SetLinkMode(kid.Sid, LinkMode.Off);
        Debug.Assert(LinkGate.Evaluate(kid, true, true, now, 99, 15, false).State == LinkGateState.None, "Off never caps");
        SettingsRepository.SetLinkMode(kid.Sid, LinkMode.Required);

        // Reconcile: a pending phone, a revoked phone and a pc device do not link; one active phone does.
        ChildLinkState.Reconcile(new[]
        {
            new DeviceRow("d1", kid.Sid, "phone", "pending"),
            new DeviceRow("d2", kid.Sid, "phone", "revoked"),
            new DeviceRow("d3", kid.Sid, "pc", "active"),
        }, now);
        Debug.Assert(!ChildLinkState.IsLinked(kid.Sid), "Pending, revoked and pc devices are not a linked phone");
        Debug.Assert(LinkGate.Evaluate(kid, true, true, now, 0, 15, false).State == LinkGateState.Capped, "Still capped");

        // Allowance: daily 120, free 15, used 10.
        var limit = new LimitConfig { UserId = kid.Id, DailyMinutes = 120, ScheduleStart = new TimeOnly(0, 0), ScheduleEnd = new TimeOnly(23, 59) };
        var usage = new UsageRecord { UserId = kid.Id, MinutesUsed = 10 };
        var capped = LinkGate.Evaluate(kid, true, true, now, 10, 15, false);
        var (total, isCapped) = ChildAllowance.Total(kid, 120, usage, capped);
        Debug.Assert(total == 15 && isCapped, "Capped total is the free minutes");
        Debug.Assert(ChildAllowance.Compute(kid, limit, usage, capped).Status.RemainingMinutes == 5, "Capped remaining 5");

        ChildLinkState.Reconcile(new[] { new DeviceRow("d4", kid.Sid, "phone", "active") }, now);
        Debug.Assert(ChildLinkState.IsLinked(kid.Sid), "One active phone links the child");
        var linked = LinkGate.Evaluate(kid, true, true, now, 10, 15, false);
        Debug.Assert(linked.State == LinkGateState.None, "A linked child never caps");
        Debug.Assert(ChildAllowance.Total(kid, 120, usage, linked).Total == 120, "Linked total is the normal one");
        Debug.Assert(ChildAllowance.Compute(kid, limit, usage, linked).Status.RemainingMinutes == 110, "Linked remaining 110 (the 15 stay inside)");

        // Bonus +30 while capped: the cap wins; after linking it counts.
        ChildLinkState.Set(kid.Sid, false);
        var bonus = new UsageRecord { UserId = kid.Id, MinutesUsed = 10, BonusMinutes = 30 };
        Debug.Assert(ChildAllowance.Total(kid, 120, bonus, capped).Total == 15, "Bonus does not lift the cap");
        Debug.Assert(ChildAllowance.Total(kid, 120, bonus, linked).Total == 150, "After linking the bonus counts");

        // Restart: the state is read from the table before any Reconcile, same decision.
        ChildLinkState.Set(kid.Sid, true, now);
        Debug.Assert(LinkGate.Evaluate(kid, true, true, now, 0, 15, false).State == LinkGateState.None, "Stored linked state holds without Reconcile");
        ChildLinkState.Set(kid.Sid, false);
        Debug.Assert(LinkGate.Evaluate(kid, true, true, now, 0, 15, false).State == LinkGateState.Capped, "Stored unlinked state holds without Reconcile");

        // Link screen open: the caller must not charge usage.
        Debug.Assert(LinkGate.Evaluate(kid, true, true, now, 3, 15, linkScreenActive: true).DoNotCharge, "Link screen -> DoNotCharge");
        Debug.Assert(!LinkGate.Evaluate(kid, true, true, now, 3, 15, false).DoNotCharge, "No link screen -> charge");

        // Unlimited child (no limit): never capped.
        Debug.Assert(!ChildAllowance.Compute(kid, null, null, capped).Capped, "No limit, no cap");

        ChildLinkState.Set(kid.Sid, false);
        UserRepository.DeleteBySid(kid.Sid);
        Console.WriteLine("✅ Phone link gate and capped allowance verification passed.");
    }
}
