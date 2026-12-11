using ParentalControl.Core.Models;

namespace ParentalControl.Core.Services;

/// <summary>Whose page the child portal (/request) shows. It never sends the browser to the admin login.</summary>
public static class PortalUser
{
    /// <summary>
    /// ?user= wins. Otherwise the console child, but only for a browser on this PC: a phone may be a sibling's.
    /// Otherwise the only child. A null user means the page asks "who are you?".
    /// </summary>
    public static (User? User, bool IsAdminTesting) Resolve(
        string? queryUser, User? consoleUser, bool fromThisPc, IReadOnlyList<User> children)
    {
        var named = children.FirstOrDefault(c => string.Equals(c.Username, queryUser, StringComparison.OrdinalIgnoreCase));
        if (named != null) return (named, false);

        if (fromThisPc && consoleUser is { IsRestricted: true })
        {
            var atPc = children.FirstOrDefault(c => c.Sid == consoleUser.Sid);
            if (atPc != null) return (atPc, false);
        }

        if (children.Count != 1) return (null, false);
        return (children[0], fromThisPc && consoleUser is { IsRestricted: false });
    }
}
