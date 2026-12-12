using System.Runtime.InteropServices;

namespace ParentalControl.Core.Setup;

/// <summary>
/// The admin's default display name: the full name of the Windows account that runs the Admin app, else its
/// account name. The Admin app stores it the first time it runs and no name is saved yet; the admin can change
/// it later in the settings.
/// </summary>
public static class AdminNameDetector
{
    public static string Detect()
    {
        string account;
        try { account = Environment.UserName.Trim(); }
        catch { account = ""; }

        var full = "";
        try { full = FullNameOf(account).Trim(); }
        catch { /* No full name to read: the account name does. */ }

        var name = full.Length > 0 ? full : account;
        return Models.SettingsInput.TryCleanAdminName(name, out var clean) ? clean : "Admin";
    }

    /// <summary>Stores the detected name when none is saved yet; returns true when it stored one.</summary>
    public static bool SeedIfEmpty() => Data.SettingsRepository.SeedAdminName(Detect());

    private static string FullNameOf(string account)
    {
        if (account.Length == 0 || !OperatingSystem.IsWindows()) return "";
        if (NetUserGetInfo(null, account, 10, out var buffer) != 0 || buffer == IntPtr.Zero) return "";
        try
        {
            var info = Marshal.PtrToStructure<UserInfo10>(buffer);
            return info.FullName ?? "";
        }
        finally
        {
            NetApiBufferFree(buffer);
        }
    }

    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    private struct UserInfo10
    {
        public string Name;
        public string Comment;
        public string UserComment;
        public string FullName;
    }

    [DllImport("netapi32.dll", CharSet = CharSet.Unicode)]
    private static extern int NetUserGetInfo(string? server, string userName, int level, out IntPtr buffer);

    [DllImport("netapi32.dll")]
    private static extern int NetApiBufferFree(IntPtr buffer);
}
