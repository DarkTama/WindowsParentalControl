using System.Diagnostics;
using System.Security.AccessControl;
using System.Security.Principal;
using ParentalControl.Core.Setup;
using ParentalControl.Service.Web;
using ParentalControl.Tests.Phase2c;

namespace ParentalControl.Tests.Phase4;

/// <summary>LAN admin sessions in the database, remember device, login throttle, data folder ACL.</summary>
internal static class AdminSessionChecks
{
    public static void Run()
    {
        var t1 = AdminSessions.Create(remember: false, via: "lan");
        Debug.Assert(AdminSessions.IsValid(t1), "Fresh session valid");
        AdminSessions.ReloadFromDatabaseForTest();
        Debug.Assert(AdminSessions.IsValid(t1), "Survives a service restart");
        var t2 = AdminSessions.Create(true, "lan");
        Debug.Assert(AdminSessions.ExpiresAt(t2) - DateTime.UtcNow > TimeSpan.FromDays(29) && AdminSessions.ExpiresAt(t1) - DateTime.UtcNow < TimeSpan.FromHours(13), "Remember is 30 days, default 12 h");
        Debug.Assert(AdminSessions.ExpiresAt(t1) - DateTime.UtcNow > TimeSpan.FromHours(11), "Default is about 12 h");
        Debug.Assert(!AdminSessions.IsValid("") && !AdminSessions.IsValid(null) && !AdminSessions.IsValid("not-a-token"), "Unknown tokens are refused");
        AdminSessions.ExpireForTest(t1);
        Debug.Assert(!AdminSessions.IsValid(t1), "Expired");
        Debug.Assert(!AdminSessions.RawTokenInDatabase(t2), "Only the hash is stored");
        AdminSessions.Create(false, "lan"); // pruning on create drops the expired row
        Debug.Assert(AdminSessions.ExpiresAt(t1) == null, "Expired rows are pruned on create");
        AdminSessions.Delete(t2);
        Debug.Assert(!AdminSessions.IsValid(t2), "Delete ends a session");
        var t3 = AdminSessions.Create(false, "lan");
        AdminSessions.DeleteAll();
        Debug.Assert(!AdminSessions.IsValid(t3), "DeleteAll ends every session");

        for (int i = 0; i < 5; i++) LoginThrottle.RecordFailure("10.0.0.9");
        Debug.Assert(!LoginThrottle.TryAcquire("10.0.0.9") && LoginThrottle.TryAcquire("10.0.0.10"), "Throttle per IP");
        Debug.Assert(LoginThrottle.TryAcquire("10.0.0.9", DateTime.UtcNow.AddMinutes(5).AddSeconds(1)), "Throttle clears after 5 minutes");
        LoginThrottle.Reset("10.0.0.9");
        Debug.Assert(LoginThrottle.TryAcquire("10.0.0.9"), "A good login resets the count");

        var root = TestPaths.RepoRoot();
        var host = File.ReadAllText(Path.Combine(root, "src/ParentalControl.Service/Web/WebServerHost.cs"));
        Debug.Assert(!host.Contains("_validAdminTokens"), "No in-memory admin token set is left");
        Debug.Assert(host.Contains("LoginThrottle.TryAcquire") && host.Contains("StatusCodes.Status429TooManyRequests"), "Login answers 429 when throttled");
        Debug.Assert(host.Contains("form[\"remember\"]") && host.Contains("SameSite = SameSiteMode.Strict") && host.Contains("HttpOnly = true"), "Remember field read, cookie flags kept");
        var web = Path.Combine(root, "src/ParentalControl.Service/wwwroot");
        Debug.Assert(File.ReadAllText(Path.Combine(web, "admin/login.html")).Contains("name=\"remember\" value=\"1\""), "Login page sends remember=1");
        foreach (var lang in new[] { "id", "en" })
        {
            var json = File.ReadAllText(Path.Combine(web, $"i18n/{lang}.json"));
            Debug.Assert(json.Contains("\"login.remember\"") && json.Contains("\"login.error.throttled\""), $"{lang}: login keys");
        }
        Debug.Assert(File.ReadAllText(Path.Combine(web, "i18n/id.json")).Contains("Ingat perangkat ini (30 hari)"), "Indonesian label");

        // Installer locks the folder
        var iss = File.ReadAllText(Path.Combine(root, "installer/ParentalControl.iss"));
        Debug.Assert(iss.Contains("icacls.exe") && iss.Contains(@"{commonappdata}\ParentalControl") && iss.Contains("/inheritance:r") && iss.Contains("*S-1-5-18") && iss.Contains("*S-1-5-32-544"), "Installer runs icacls on the data folder");
        Debug.Assert(File.ReadAllText(Path.Combine(root, "src/ParentalControl.Service/Program.cs")).Contains("DataDirAcl.Apply("), "Service applies the ACL at start");

        // ACL: no-op under the override, else only SYSTEM and Administrators remain
        var scratch = Path.Combine(Path.GetTempPath(), "pc-acl-" + Guid.NewGuid().ToString("N"));
        Directory.CreateDirectory(scratch);
        try
        {
            Debug.Assert(!DataDirAcl.Apply(scratch), "No-op while PARENTAL_CONTROL_DATA_DIR is set");
            Debug.Assert(new DirectoryInfo(scratch).GetAccessControl().AreAccessRulesProtected == false, "Folder untouched by the no-op");
            Debug.Assert(DataDirAcl.Apply(scratch, ignoreOverride: true), "Applied when forced");
            var sec = new DirectoryInfo(scratch).GetAccessControl();
            var sids = sec.GetAccessRules(true, true, typeof(SecurityIdentifier)).Cast<FileSystemAccessRule>()
                .Select(r => r.IdentityReference.Value).Distinct().OrderBy(x => x).ToArray();
            Debug.Assert(sec.AreAccessRulesProtected && sids.SequenceEqual(new[] { "S-1-5-18", "S-1-5-32-544" }), "Only SYSTEM and Administrators, no inheritance");
        }
        finally
        {
            try
            {
                var me = WindowsIdentity.GetCurrent().User!;
                var di = new DirectoryInfo(scratch);
                var s = di.GetAccessControl();
                s.AddAccessRule(new FileSystemAccessRule(me, FileSystemRights.FullControl, InheritanceFlags.ContainerInherit | InheritanceFlags.ObjectInherit, PropagationFlags.None, AccessControlType.Allow));
                di.SetAccessControl(s);
                Directory.Delete(scratch, true);
            }
            catch { }
        }
        Console.WriteLine("✅ Admin Sessions Passed.");
    }
}
