using System.Diagnostics;
using System.Net;
using System.Text.Json;
using Microsoft.AspNetCore.Http;
using ParentalControl.Core.Data;
using ParentalControl.Core.Links;
using ParentalControl.Core.Models;
using ParentalControl.Core.Services;
using ParentalControl.Service;
using ParentalControl.Service.Web;
using ParentalControl.Tests.Phase2c;

namespace ParentalControl.Tests.Phase5;

/// <summary>Portal identity from Windows session (TCP owner), no LAN picker, and link/chat/vps settings round-trip.</summary>
internal static class PortalIdentityChecks
{
    public static void Run()
    {
        var kakak = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-9601", "PortalKakak", true);
        var adik = UserRepository.Upsert("S-1-5-21-999999999-999999999-999999999-9602", "PortalAdik", true);
        var tracker = new SessionTracker(new Serilog.LoggerConfiguration().CreateLogger());

        var prevResolver = RequestState.ResolveCallerSid;
        try
        {
            // 1. Non-loopback LAN phone with no tunnel identity: username is null, no availableUsers.
            RequestState.ResolveCallerSid = _ => null;
            var lanCtx = new DefaultHttpContext();
            lanCtx.Connection.RemoteIpAddress = IPAddress.Parse("192.168.1.50");
            var (lanUser, lanTesting) = RequestState.ResolveRequestUser(lanCtx, tracker, isAdminSession: false);
            Debug.Assert(lanUser is null && !lanTesting, "No identity for an unidentified LAN phone");

            // 2. Loopback caller with Kakak's SID -> resolves to Kakak.
            RequestState.ResolveCallerSid = _ => kakak.Sid;
            var pcCtx = new DefaultHttpContext();
            pcCtx.Connection.RemoteIpAddress = IPAddress.Loopback;
            var (pcUser, pcTesting) = RequestState.ResolveRequestUser(pcCtx, tracker, isAdminSession: false);
            Debug.Assert(pcUser?.Sid == kakak.Sid && !pcTesting, "PC identity from TCP owner");

            // 3. Loopback caller with Kakak's SID and ?user=PortalAdik (non-admin) -> ?user= ignored.
            var spoofCtx = new DefaultHttpContext();
            spoofCtx.Connection.RemoteIpAddress = IPAddress.Loopback;
            spoofCtx.Request.QueryString = new QueryString("?user=" + adik.Username);
            var (spoofUser, spoofTesting) = RequestState.ResolveRequestUser(spoofCtx, tracker, isAdminSession: false);
            Debug.Assert(spoofUser?.Sid == kakak.Sid && !spoofTesting, "?user= ignored for non-admin");

            // 4. Valid admin session with ?user=PortalAdik -> admin testing mode.
            var adminCtx = new DefaultHttpContext();
            adminCtx.Connection.RemoteIpAddress = IPAddress.Parse("192.168.1.10");
            adminCtx.Request.QueryString = new QueryString("?user=" + adik.Username);
            RequestState.ResolveCallerSid = _ => null;
            var (adminUser, adminTesting) = RequestState.ResolveRequestUser(adminCtx, tracker, isAdminSession: true);
            Debug.Assert(adminUser?.Sid == adik.Sid && adminTesting, "Admin testing kept for valid admin session");
        }
        finally
        {
            RequestState.ResolveCallerSid = prevResolver;
            UserRepository.DeleteBySid(kakak.Sid);
            UserRepository.DeleteBySid(adik.Sid);
        }

        // 5. Link settings round-trip and default Required.
        Debug.Assert(SettingsRepository.GetLinkMode("S-unknown-child-14") == LinkMode.Required, "Default link mode is Required");

        var sid = "S-1-5-21-999999999-999999999-999999999-9603";
        var payload = JsonDocument.Parse($$"""
        {
          "linkModes": { "{{sid}}": "remind" },
          "linkFreeMinutes": 20,
          "linkCoverIdleMinutes": 5,
          "chatEnabled": true,
          "dayoffTemplate": { "minutes": 360, "start": "08:00", "end": "21:00" },
          "vpsAlertMinutes": 10
        }
        """).RootElement;
        Debug.Assert(SettingsInput.TryApply(payload, out var err), "Valid Task 14 settings accepted: " + err);
        Debug.Assert(SettingsRepository.GetLinkMode(sid) == LinkMode.Remind, "linkModes round-trips");
        Debug.Assert(SettingsRepository.GetLinkFreeMinutes() == 20, "linkFreeMinutes round-trips");
        Debug.Assert(SettingsRepository.GetLinkCoverIdleMinutes() == 5, "linkCoverIdleMinutes round-trips");
        Debug.Assert(SettingsRepository.Get("chat_enabled") == "true", "chatEnabled round-trips");
        Debug.Assert(SettingsRepository.Get("dayoff_template") == "360,08:00,21:00", "dayoffTemplate round-trips");
        Debug.Assert(SettingsRepository.Get("vps_alert_minutes") == "10", "vpsAlertMinutes round-trips");

        var badLink = JsonDocument.Parse($$"""{ "linkModes": { "{{sid}}": "invalid" } }""").RootElement;
        Debug.Assert(!SettingsInput.TryApply(badLink, out _), "Invalid link mode rejected");

        var badVpsAlert = JsonDocument.Parse("""{ "vpsAlertMinutes": 121 }""").RootElement;
        Debug.Assert(!SettingsInput.TryApply(badVpsAlert, out _), "vpsAlertMinutes > 120 rejected");

        // 6. Source guards.
        var root = TestPaths.RepoRoot();
        var agentSrc = File.ReadAllText(Path.Combine(root, "src/ParentalControl.Agent/AgentController.cs"));
        Debug.Assert(!agentSrc.Contains("/request?user="), "OpenRequestPage stops sending ?user=");
        var requestJs = File.ReadAllText(Path.Combine(root, "src/ParentalControl.Service/wwwroot/js/request.js"));
        Debug.Assert(!requestJs.Contains("pc.me"), "No pc.me remains in request.js");

        Console.WriteLine("✅ Portal Identity & Settings Checks Passed.");
    }
}
