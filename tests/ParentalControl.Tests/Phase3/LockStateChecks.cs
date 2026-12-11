using System.Diagnostics;
using ParentalControl.Core.Platform;

namespace ParentalControl.Tests.Phase3;

/// <summary>A Win+L lock keeps the session connected, so the connect state alone is not enough.</summary>
internal static class LockStateChecks
{
    public static void Run()
    {
        Debug.Assert(SessionManager.IsSessionLocked(true, 1), "Disconnected counts as locked");
        Debug.Assert(SessionManager.IsSessionLocked(false, 0), "Win+L: connected but locked");
        Debug.Assert(!SessionManager.IsSessionLocked(false, 1), "In use");
        Debug.Assert(!SessionManager.IsSessionLocked(false, null) && !SessionManager.IsSessionLocked(false, -1), "Unknown flags fall back to the connect state");
        var mine = Process.GetCurrentProcess().SessionId;
        Debug.Assert(SessionManager.GetSessionFlags(mine) is null or 0 or 1, "Flags read at the right offset");

        (int, string, string?, bool, bool)[] signedIn =
        [
            (1, "InUse", "S-1", false, false),
            (2, "WinL", "S-2", true, false),
            (3, "Disconnected", "S-3", true, true)
        ];
        Debug.Assert(SessionManager.Connected(signedIn).Select(s => s.SessionId).SequenceEqual([1, 2]), "Result popups still reach a Win+L locked child");
        Debug.Assert(SessionManager.Unlocked(signedIn).Select(s => s.SessionId).SequenceEqual([1]), "Only the session in use is unlocked");
        Console.WriteLine("✅ Session Lock State Passed.");
    }
}
