using ParentalControl.Core.Models;

namespace ParentalControl.Core.Services;

/// <summary>Whose page the child portal (/request) shows. It never sends the browser to the admin login.</summary>
public static class PortalUser
{
    /// <summary>
    /// Only a valid admin session may use ?user= for testing. Otherwise, only a loopback caller's
    /// Windows session SID (<paramref name="callerSid"/>) identifies a restricted child; there is
    /// no console-user guess and no single-child fallback.
    /// </summary>
    public static (User? User, bool IsAdminTesting) Resolve(
        string? callerSid, string? queryUser, bool isAdmin, IReadOnlyList<User> children)
    {
        if (isAdmin && !string.IsNullOrWhiteSpace(queryUser))
        {
            var named = children.FirstOrDefault(c => string.Equals(c.Username, queryUser, StringComparison.OrdinalIgnoreCase));
            if (named != null) return (named, true);
        }

        if (!string.IsNullOrWhiteSpace(callerSid))
        {
            var atPc = children.FirstOrDefault(c => string.Equals(c.Sid, callerSid, StringComparison.OrdinalIgnoreCase));
            if (atPc != null) return (atPc, false);
        }

        return (null, false);
    }
}
