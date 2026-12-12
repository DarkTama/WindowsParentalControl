using ParentalControl.Core.Data;
using ParentalControl.Core.Models;

namespace ParentalControl.Core.Links;

public enum LinkGateState { None, Capped, Cover }

/// <summary>
/// The verdict of the mandatory phone link for one child right now. <c>DoNotCharge</c> is true while the link screen is
/// open: the caller must not add usage minutes for that time.
/// </summary>
public sealed record LinkGateResult(LinkGateState State, int FreeMinutes, string Reason, bool DoNotCharge = false)
{
    public bool IsCapped => State != LinkGateState.None;
    public static LinkGateResult NoLimit(string reason) => new(LinkGateState.None, 0, reason);
}

public enum LinkMode { Required, Remind, Off }

/// <summary>Whether a child is held to the free minutes until a phone is linked.</summary>
public static class LinkGate
{
    public const int DefaultFreeMinutes = 15;

    /// <summary>
    /// <c>None</c> unless the mode is <c>required</c>, the PC is paired, the tunnel is connected now and the child has no
    /// linked phone in the last known state. Then <c>Capped</c> while <c>used &lt; free</c>, <c>Cover</c> once used up.
    /// An unreachable VPS never limits anyone.
    /// </summary>
    public static LinkGateResult Evaluate(User user, bool tunnelConnected, bool paired, DateTime now,
        int used, int free, bool linkScreenActive)
    {
        if (!user.IsRestricted) return LinkGateResult.NoLimit("not restricted");
        if (SettingsRepository.GetLinkMode(user.Sid) != LinkMode.Required) return LinkGateResult.NoLimit("mode");
        if (!paired) return LinkGateResult.NoLimit("not paired");
        if (!tunnelConnected) return LinkGateResult.NoLimit("vps unreachable");
        if (ChildLinkState.IsLinked(user.Sid)) return LinkGateResult.NoLimit("linked");

        free = Math.Max(0, free);
        var state = used >= free ? LinkGateState.Cover : LinkGateState.Capped;
        return new LinkGateResult(state, free, state == LinkGateState.Cover ? "free minutes used" : "free minutes", linkScreenActive);
    }
}

/// <summary>What the runtime knows about the tunnel. The tunnel worker sets <see cref="TunnelConnected"/>.</summary>
public static class LinkRuntime
{
    private static volatile bool _tunnelConnected;
    private static volatile bool _linkScreenActive;

    public static bool TunnelConnected { get => _tunnelConnected; set => _tunnelConnected = value; }
    public static bool LinkScreenActive { get => _linkScreenActive; set => _linkScreenActive = value; }

    public static bool Paired() =>
        SettingsRepository.IsVpsEnabled() && !string.IsNullOrEmpty(SettingsRepository.Get(SettingsRepository.KeyVpsSecret));

    /// <summary>The gate for a child with the settings of this PC; <paramref name="used"/> is today's minutes used.</summary>
    public static LinkGateResult Gate(User user, int used, DateTime? now = null) =>
        LinkGate.Evaluate(user, TunnelConnected, Paired(), now ?? DateTime.Now, used,
            SettingsRepository.GetLinkFreeMinutes(), LinkScreenActive);
}
