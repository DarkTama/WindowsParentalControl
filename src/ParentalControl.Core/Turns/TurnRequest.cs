namespace ParentalControl.Core.Turns;

/// <summary>
/// ASKING: the holder has the three choices. ESCALATED: waiting for the parent. COUNTDOWN: the holder's
/// screen locks at LockAt. HANDOVER: the holder is held. DECLINED, CANCELLED and DONE are closed.
/// </summary>
public enum TurnStatus { ASKING, ESCALATED, COUNTDOWN, HANDOVER, DECLINED, CANCELLED, DONE }

/// <summary>One "may I have the PC" request: codes, ids and local times, never sentences (except the parent's reason).</summary>
public sealed class TurnRequest
{
    public int Id { get; set; }
    public int RequesterId { get; set; }
    public int HolderId { get; set; }
    public TurnStatus Status { get; set; }
    public DateTime CreatedAt { get; set; }
    public DateTime AnswerBy { get; set; }
    public DateTime? LockAt { get; set; }
    /// <summary>During a hold: since when the requester has not been using the PC.</summary>
    public DateTime? IdleSince { get; set; }
    public DateTime? ResolvedAt { get; set; }
    /// <summary>Who started the countdown or declined: "schedule", "holder" or "admin".</summary>
    public string? DecidedBy { get; set; }
    /// <summary>"refused" or "no_answer".</summary>
    public string? EscalationReason { get; set; }
    public string? DeclineReason { get; set; }
    public bool Notified { get; set; }
    public bool Warned { get; set; }
}
