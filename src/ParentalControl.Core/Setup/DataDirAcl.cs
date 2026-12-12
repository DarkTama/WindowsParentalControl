using System.Security.AccessControl;
using System.Security.Principal;

namespace ParentalControl.Core.Setup;

/// <summary>
/// Locks the data folder (database, VPS secret, captures, logs) to SYSTEM and Administrators.
/// Standard users, the children, get nothing: the agent and the widget reach the service over HTTP and keep
/// their own files under %LocalAppData%.
/// </summary>
public static class DataDirAcl
{
    public const string OverrideEnv = "PARENTAL_CONTROL_DATA_DIR";

    /// <summary>Returns true when the ACL was applied. A no-op (false) when the data folder is overridden (unless <paramref name="ignoreOverride"/>, for tests) or the call lacks the right to change it.</summary>
    public static bool Apply(string dir, bool ignoreOverride = false)
    {
        if (!ignoreOverride && !string.IsNullOrEmpty(Environment.GetEnvironmentVariable(OverrideEnv))) return false;
        try
        {
            var info = new DirectoryInfo(dir);
            if (!info.Exists) info.Create();
            var security = info.GetAccessControl();
            // Cut inheritance from C:\ProgramData (which grants Users read) and drop what was copied from it.
            security.SetAccessRuleProtection(true, false);
            foreach (FileSystemAccessRule rule in security.GetAccessRules(true, false, typeof(SecurityIdentifier)))
                security.RemoveAccessRuleSpecific(rule);
            foreach (var sid in new[] { WellKnownSidType.LocalSystemSid, WellKnownSidType.BuiltinAdministratorsSid })
            {
                security.AddAccessRule(new FileSystemAccessRule(
                    new SecurityIdentifier(sid, null),
                    FileSystemRights.FullControl,
                    InheritanceFlags.ContainerInherit | InheritanceFlags.ObjectInherit,
                    PropagationFlags.None,
                    AccessControlType.Allow));
            }
            info.SetAccessControl(security);
            return true;
        }
        catch
        {
            return false; // best effort: not elevated, or the folder is busy
        }
    }
}
