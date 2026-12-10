namespace ParentalControl.Core.Models;

/// <summary>
/// Turns a stored event into the kind the web admin has copy for. Grants and decisions are stored under
/// LOGIN / LOGIN_DENIED, so they are told apart by the start of their details text.
/// </summary>
public static class EventFeed
{
    private static readonly (EventType Type, string Prefix, string Kind)[] Prefixes =
    [
        (EventType.LOGIN, "Web Admin granted", "granted"),
        (EventType.LOGIN, "Admin menambahkan", "granted"),
        (EventType.LOGIN, "Admin granted", "granted"),
        (EventType.LOGIN, "Web Admin approved", "approved"),
        (EventType.LOGIN, "Grace granted", "approved"),
        (EventType.LOGIN, "Schedule exception approved", "approved"),
        (EventType.LOGIN, "Permanent schedule approved", "approved"),
        (EventType.LOGIN_DENIED, "Web Admin declined", "declined"),
        (EventType.LOGIN_DENIED, "Grace declined", "declined")
    ];

    public static string Kind(EventType type, string details)
    {
        foreach (var (prefixType, prefix, kind) in Prefixes)
            if (type == prefixType && details.StartsWith(prefix, StringComparison.Ordinal))
                return kind;
        return type.ToString().ToLowerInvariant();
    }
}
