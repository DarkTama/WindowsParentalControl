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

        // Parent on the console
        Debug.Assert(PortalUser.Resolve(null, parent, false, two) == (null, false), "Parent at the PC: a phone is asked who it is");
        Debug.Assert(PortalUser.Resolve(null, parent, true, two) == (null, false), "Parent at the PC, browsing there: asked too");
        Debug.Assert(PortalUser.Resolve(null, parent, false, one) == (kakak, false), "Only child: shown to a phone, no test banner");
        Debug.Assert(PortalUser.Resolve(null, parent, true, one) == (kakak, true), "Only child, parent on the PC: test banner");

        // Child on the console
        Debug.Assert(PortalUser.Resolve(null, adik, true, two) == (adik, false), "The child's own browser on the PC");
        Debug.Assert(PortalUser.Resolve(null, adik, false, two) == (null, false), "A phone may be the sibling's");

        // Nobody signed in
        Debug.Assert(PortalUser.Resolve(null, null, false, two) == (null, false), "Nobody signed in: asked");
        Debug.Assert(PortalUser.Resolve("", null, true, one) == (kakak, false), "Nobody signed in, only child");
        Debug.Assert(PortalUser.Resolve(null, null, false, []) == (null, false), "No child accounts: still no redirect");

        // Explicit ?user=
        foreach (var console in new[] { parent, adik, null })
            Debug.Assert(PortalUser.Resolve("kakak", console, true, two) == (kakak, false), "?user= wins, any case");
        Debug.Assert(PortalUser.Resolve("Ibu", parent, false, two) == (null, false), "?user= cannot name a parent");

        var src = TestPaths.RepoRoot() + "/src/ParentalControl.Service/";
        var state = File.ReadAllText(src + "Web/RequestState.cs");
        Debug.Assert(state.Contains("PortalUser.Resolve") && !state.Contains("/admin"), "The portal has no redirect to the admin pages");
        Debug.Assert(File.ReadAllText(src + "Web/WebServerHost.cs").Contains("app.MapGet(\"/request\", () => WebAssets.Html(\"request/index.html\"))"), "/request always serves the portal");
        var portal = File.ReadAllText(src + "wwwroot/js/request.js");
        Debug.Assert(!portal.Contains("redirect") && portal.Contains("readMe()"), "The portal asks instead, and remembers");
        Console.WriteLine("✅ Child Portal Account Passed.");
    }
}
