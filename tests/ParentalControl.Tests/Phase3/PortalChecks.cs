using System.Diagnostics;
using ParentalControl.Core.Models;
using ParentalControl.Core.Services;
using ParentalControl.Tests.Phase2c;

namespace ParentalControl.Tests.Phase3;

/// <summary>Whose page /request shows. A phone is never sent to the admin login.</summary>
internal static class PortalChecks
{
    public static void Run()
    {
        var parent = new User { Id = 1, Sid = "S-parent", Username = "Ibu", IsRestricted = false };
        var kakak = new User { Id = 2, Sid = "S-kakak", Username = "Kakak", IsRestricted = true };
        var adik = new User { Id = 3, Sid = "S-adik", Username = "Adik", IsRestricted = true };
        User[] two = [kakak, adik], one = [kakak];

        // Non-admin caller: only TCP owner SID resolves to a restricted user; ?user= and console guesses are ignored.
        Debug.Assert(PortalUser.Resolve(null, null, false, two) == (null, false), "No SID: unidentified");
        Debug.Assert(PortalUser.Resolve(null, null, false, one) == (null, false), "Only child, no SID: still unidentified");
        Debug.Assert(PortalUser.Resolve(parent.Sid, null, false, two) == (null, false), "Parent SID: not a child");
        Debug.Assert(PortalUser.Resolve(adik.Sid, null, false, two) == (adik, false), "Child SID on PC resolves to that child");
        Debug.Assert(PortalUser.Resolve(adik.Sid, "Kakak", false, two) == (adik, false), "Non-admin ?user= cannot override SID");
        Debug.Assert(PortalUser.Resolve(null, "Kakak", false, two) == (null, false), "Non-admin ?user= without SID is ignored");

        // Valid admin session: ?user= testing mode works.
        Debug.Assert(PortalUser.Resolve(null, "kakak", true, two) == (kakak, true), "Admin ?user= wins, any case");
        Debug.Assert(PortalUser.Resolve(null, "Ibu", true, two) == (null, false), "Admin ?user= cannot name a parent");
        Debug.Assert(PortalUser.Resolve(null, null, true, two) == (null, false), "Admin with no ?user= has no target");

        var src = TestPaths.RepoRoot() + "/src/ParentalControl.Service/";
        var state = File.ReadAllText(src + "Web/RequestState.cs");
        Debug.Assert(state.Contains("PortalUser.Resolve") && !state.Contains("/admin"), "The portal has no redirect to the admin pages");
        Debug.Assert(File.ReadAllText(src + "Web/WebServerHost.cs").Contains("app.MapGet(\"/request\", () => WebAssets.Html(\"request/index.html\"))"), "/request always serves the portal");
        var portal = File.ReadAllText(src + "wwwroot/js/request.js");
        Debug.Assert(!portal.Contains("redirect") && !portal.Contains("pc.me"), "The portal has no redirect and no pc.me");
        Console.WriteLine("✅ Child Portal Account Passed.");
    }
}
