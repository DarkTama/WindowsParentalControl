using System.Diagnostics;
using ParentalControl.Core.Data;
using ParentalControl.Core.Models;
using ParentalControl.Service.Tunnel;

namespace ParentalControl.Tests.Phase5;

/// <summary>VPS health monitor: threshold, single alert/recovery, offline pause, restart survival, queue fallback.</summary>
internal static class VpsMonitorChecks
{
    public static void Run()
    {
        UnderThreshold_NoAlert();
        OverThreshold_OneAlert();
        LongOutage_NoSpam();
        RecoverAfterAlert_SendsOneRecoveryWithDuration();
        RecoverBeforeAlert_SendsNothing();
        EitherSignalIsEnough();
        NoInternet_PausesAndDoesNotBlameVps();
        RestartMidOutage_DoesNotAlertTwiceAndKeepsSince();
        AlertMinutesZero_NoMessages();
        TelegramSendFailsThenRecovers_QueueDeliversOnce();
        NotPaired_MonitorIdle();

        Console.WriteLine("✅ Phase 5 VPS Monitor Checks Passed.");
    }

    private static void ResetState(string alertMinutes = "5", bool vpsEnabled = true)
    {
        SettingsRepository.Set(SettingsRepository.KeyVpsEnabled, vpsEnabled ? "true" : "false");
        SettingsRepository.Set(SettingsRepository.KeyVpsAlertMinutes, alertMinutes);
        SettingsRepository.Set(SettingsRepository.KeyVpsOutageSince, "");
        SettingsRepository.Set(SettingsRepository.KeyVpsOutageAlerted, "false");
        SettingsRepository.Set(SettingsRepository.KeyLanguagePreset, "id");
        while (PendingNotificationRepository.GetPending(100) is { Count: > 0 } pending)
        {
            foreach (var item in pending) PendingNotificationRepository.Delete(item.Id);
        }
    }

    private static void UnderThreshold_NoAlert()
    {
        ResetState("5");
        var t0 = new DateTime(2026, 12, 12, 14, 0, 0);
        var now = t0;
        var sent = new List<string>();
        var m = new VpsHealthMonitor(
            now: () => now,
            health: () => Task.FromResult(false),
            tunnelUp: () => false,
            hasInternet: () => Task.FromResult(true),
            sendTelegram: msg => { sent.Add(msg); return Task.FromResult(true); });

        m.CheckOnceAsync().GetAwaiter().GetResult();
        now = t0.AddMinutes(4);
        m.CheckOnceAsync().GetAwaiter().GetResult();

        Debug.Assert(sent.Count == 0, "Under the threshold: no alert");
        Debug.Assert(VpsHealthMonitor.CurrentOutage()?.Since == "14:00", "Outage since recorded for dashboard");
    }

    private static void OverThreshold_OneAlert()
    {
        ResetState("5");
        var t0 = new DateTime(2026, 12, 12, 14, 5, 0);
        var now = t0;
        var sent = new List<string>();
        var beforeEvents = EventRepository.GetEvents(DateTime.Now.AddMinutes(-5), DateTime.Now.AddMinutes(5))
            .Count(e => e.EventType == EventType.VPS_OUTAGE_ALERTED);

        var m = new VpsHealthMonitor(
            now: () => now,
            health: () => Task.FromResult(false),
            tunnelUp: () => false,
            hasInternet: () => Task.FromResult(true),
            sendTelegram: msg => { sent.Add(msg); return Task.FromResult(true); });

        m.CheckOnceAsync().GetAwaiter().GetResult();
        now = t0.AddMinutes(6);
        m.CheckOnceAsync().GetAwaiter().GetResult();

        var afterEvents = EventRepository.GetEvents(DateTime.Now.AddMinutes(-5), DateTime.Now.AddMinutes(5))
            .Count(e => e.EventType == EventType.VPS_OUTAGE_ALERTED);
        Debug.Assert(sent.Count == 1, "One alert after N minutes");
        Debug.Assert(afterEvents - beforeEvents == 1, "Events(VPS_OUTAGE_ALERTED) == 1");
    }

    private static void LongOutage_NoSpam()
    {
        ResetState("5");
        var t0 = new DateTime(2026, 12, 12, 15, 0, 0);
        var now = t0;
        var sent = new List<string>();
        var m = new VpsHealthMonitor(
            now: () => now,
            health: () => Task.FromResult(false),
            tunnelUp: () => false,
            hasInternet: () => Task.FromResult(true),
            sendTelegram: msg => { sent.Add(msg); return Task.FromResult(true); });

        for (var min = 0; min <= 60; min++)
        {
            now = t0.AddMinutes(min);
            m.CheckOnceAsync().GetAwaiter().GetResult();
        }

        Debug.Assert(sent.Count == 1, "No spam during a long outage");
    }

    private static void RecoverAfterAlert_SendsOneRecoveryWithDuration()
    {
        ResetState("5");
        var t0 = new DateTime(2026, 12, 12, 16, 0, 0);
        var now = t0;
        var sent = new List<string>();
        var reachable = false;
        var beforeRecovered = EventRepository.GetEvents(DateTime.Now.AddMinutes(-5), DateTime.Now.AddMinutes(5))
            .Count(e => e.EventType == EventType.VPS_RECOVERED);

        var m = new VpsHealthMonitor(
            now: () => now,
            health: () => Task.FromResult(reachable),
            tunnelUp: () => false,
            hasInternet: () => Task.FromResult(true),
            sendTelegram: msg => { sent.Add(msg); return Task.FromResult(true); });

        m.CheckOnceAsync().GetAwaiter().GetResult();
        now = t0.AddMinutes(6);
        m.CheckOnceAsync().GetAwaiter().GetResult();
        Debug.Assert(sent.Count == 1, "Alert sent");

        reachable = true;
        now = t0.AddMinutes(12);
        m.CheckOnceAsync().GetAwaiter().GetResult();
        now = t0.AddMinutes(13);
        m.CheckOnceAsync().GetAwaiter().GetResult();

        var afterRecovered = EventRepository.GetEvents(DateTime.Now.AddMinutes(-5), DateTime.Now.AddMinutes(5))
            .Count(e => e.EventType == EventType.VPS_RECOVERED);
        Debug.Assert(sent.Count == 2, "One recovery message");
        Debug.Assert(sent[^1].Contains("menit"), "Recovery message includes duration in menit");
        Debug.Assert(afterRecovered - beforeRecovered == 1, "Events(VPS_RECOVERED) == 1");
        Debug.Assert(VpsHealthMonitor.CurrentOutage() == null, "Outage cleared after recovery");
    }

    private static void RecoverBeforeAlert_SendsNothing()
    {
        ResetState("5");
        var t0 = new DateTime(2026, 12, 12, 17, 0, 0);
        var now = t0;
        var sent = new List<string>();
        var reachable = false;
        var m = new VpsHealthMonitor(
            now: () => now,
            health: () => Task.FromResult(reachable),
            tunnelUp: () => false,
            hasInternet: () => Task.FromResult(true),
            sendTelegram: msg => { sent.Add(msg); return Task.FromResult(true); });

        m.CheckOnceAsync().GetAwaiter().GetResult();
        now = t0.AddMinutes(3);
        m.CheckOnceAsync().GetAwaiter().GetResult();

        reachable = true;
        now = t0.AddMinutes(4);
        m.CheckOnceAsync().GetAwaiter().GetResult();

        Debug.Assert(sent.Count == 0, "A short blip sends nothing");
        Debug.Assert(SettingsRepository.Get(SettingsRepository.KeyVpsOutageSince) == "", "Outage since cleared");
    }

    private static void EitherSignalIsEnough()
    {
        ResetState("5");
        var t0 = new DateTime(2026, 12, 12, 18, 0, 0);
        var now = t0;
        var sent = new List<string>();

        // Tunnel up, health fails -> reachable.
        var m1 = new VpsHealthMonitor(
            now: () => now,
            health: () => Task.FromResult(false),
            tunnelUp: () => true,
            hasInternet: () => Task.FromResult(true),
            sendTelegram: msg => { sent.Add(msg); return Task.FromResult(true); });
        m1.CheckOnceAsync().GetAwaiter().GetResult();
        now = t0.AddMinutes(10);
        m1.CheckOnceAsync().GetAwaiter().GetResult();
        Debug.Assert(sent.Count == 0 && SettingsRepository.Get(SettingsRepository.KeyVpsOutageSince) == "", "TunnelUp alone is reachable");

        // Health ok, tunnel down -> reachable.
        var m2 = new VpsHealthMonitor(
            now: () => now,
            health: () => Task.FromResult(true),
            tunnelUp: () => false,
            hasInternet: () => Task.FromResult(true),
            sendTelegram: msg => { sent.Add(msg); return Task.FromResult(true); });
        m2.CheckOnceAsync().GetAwaiter().GetResult();
        now = t0.AddMinutes(20);
        m2.CheckOnceAsync().GetAwaiter().GetResult();
        Debug.Assert(sent.Count == 0 && SettingsRepository.Get(SettingsRepository.KeyVpsOutageSince) == "", "HealthOk alone is reachable");
    }

    private static void NoInternet_PausesAndDoesNotBlameVps()
    {
        ResetState("5");
        var t0 = new DateTime(2026, 12, 12, 19, 0, 0);
        var now = t0;
        var sent = new List<string>();
        var m = new VpsHealthMonitor(
            now: () => now,
            health: () => Task.FromResult(false),
            tunnelUp: () => false,
            hasInternet: () => Task.FromResult(false),
            sendTelegram: msg => { sent.Add(msg); return Task.FromResult(true); });

        for (var min = 0; min <= 10; min++)
        {
            now = t0.AddMinutes(min);
            m.CheckOnceAsync().GetAwaiter().GetResult();
        }

        Debug.Assert(sent.Count == 0, "PC offline sends nothing");
        Debug.Assert(SettingsRepository.Get(SettingsRepository.KeyVpsOutageSince) == "", "PC offline is not blamed on the VPS");
    }

    private static void RestartMidOutage_DoesNotAlertTwiceAndKeepsSince()
    {
        ResetState("5");
        var t0 = new DateTime(2026, 12, 12, 20, 0, 0);
        var now = t0;
        var sent = new List<string>();

        var m1 = new VpsHealthMonitor(
            now: () => now,
            health: () => Task.FromResult(false),
            tunnelUp: () => false,
            hasInternet: () => Task.FromResult(true),
            sendTelegram: msg => { sent.Add(msg); return Task.FromResult(true); });

        m1.CheckOnceAsync().GetAwaiter().GetResult();
        var sinceAfterStart = SettingsRepository.Get(SettingsRepository.KeyVpsOutageSince);
        now = t0.AddMinutes(6);
        m1.CheckOnceAsync().GetAwaiter().GetResult();
        Debug.Assert(sent.Count == 1, "First instance alerted once");

        // Simulate service restart: new VpsHealthMonitor instance.
        var m2 = new VpsHealthMonitor(
            now: () => now,
            health: () => Task.FromResult(false),
            tunnelUp: () => false,
            hasInternet: () => Task.FromResult(true),
            sendTelegram: msg => { sent.Add(msg); return Task.FromResult(true); });

        now = t0.AddMinutes(10);
        m2.CheckOnceAsync().GetAwaiter().GetResult();
        Debug.Assert(sent.Count == 1, "Restart mid-outage does not alert twice");
        Debug.Assert(SettingsRepository.Get(SettingsRepository.KeyVpsOutageSince) == sinceAfterStart, "Restart mid-outage keeps since");
    }

    private static void AlertMinutesZero_NoMessages()
    {
        ResetState("0");
        var t0 = new DateTime(2026, 12, 12, 21, 0, 0);
        var now = t0;
        var sent = new List<string>();
        var reachable = false;
        var m = new VpsHealthMonitor(
            now: () => now,
            health: () => Task.FromResult(reachable),
            tunnelUp: () => false,
            hasInternet: () => Task.FromResult(true),
            sendTelegram: msg => { sent.Add(msg); return Task.FromResult(true); });

        m.CheckOnceAsync().GetAwaiter().GetResult();
        now = t0.AddMinutes(30);
        m.CheckOnceAsync().GetAwaiter().GetResult();
        reachable = true;
        now = t0.AddMinutes(35);
        m.CheckOnceAsync().GetAwaiter().GetResult();

        Debug.Assert(sent.Count == 0, "0 turns it off");
    }

    private static void TelegramSendFailsThenRecovers_QueueDeliversOnce()
    {
        ResetState("5");
        var t0 = new DateTime(2026, 12, 12, 22, 0, 0);
        var now = t0;
        var m = new VpsHealthMonitor(
            now: () => now,
            health: () => Task.FromResult(false),
            tunnelUp: () => false,
            hasInternet: () => Task.FromResult(true),
            sendTelegram: _ => Task.FromResult(false));

        m.CheckOnceAsync().GetAwaiter().GetResult();
        now = t0.AddMinutes(6);
        m.CheckOnceAsync().GetAwaiter().GetResult();
        now = t0.AddMinutes(7);
        m.CheckOnceAsync().GetAwaiter().GetResult();

        var queued = PendingNotificationRepository.GetPending(10);
        Debug.Assert(queued.Count == 1 && queued[0].NotificationType == "VPS_NOTICE", "Unsent alert uses pending_telegram_queue, no duplicates");
        PendingNotificationRepository.Delete(queued[0].Id);
    }

    private static void NotPaired_MonitorIdle()
    {
        ResetState("5", vpsEnabled: false);
        var t0 = new DateTime(2026, 12, 12, 23, 0, 0);
        var now = t0;
        var called = 0;
        var m = new VpsHealthMonitor(
            now: () => now,
            health: () => { called++; return Task.FromResult(false); },
            tunnelUp: () => { called++; return false; },
            hasInternet: () => { called++; return Task.FromResult(true); },
            sendTelegram: _ => { called++; return Task.FromResult(true); });

        m.CheckOnceAsync().GetAwaiter().GetResult();
        now = t0.AddMinutes(10);
        m.CheckOnceAsync().GetAwaiter().GetResult();

        Debug.Assert(called == 0, "Idle without a VPS");
    }
}
