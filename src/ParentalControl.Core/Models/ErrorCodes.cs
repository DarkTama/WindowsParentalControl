namespace ParentalControl.Core.Models;

/// <summary>Codes sent beside an API error text; the web shows "error.&lt;code&gt;" in the viewer's language.</summary>
public static class ErrorCodes
{
    public const string RequestInvalid = "request.invalid";
    public const string RequestMinutesExtension = "request.minutes_extension";
    public const string RequestMinutesSchedule = "request.minutes_schedule";
    public const string RequestNoChild = "request.no_child";
    public const string RequestDisabled = "request.disabled";
    public const string RequestPending = "request.pending";
    public const string RequestLimitReached = "request.limit_reached";
    public const string RequestBadDate = "request.bad_date";

    public const string TurnUnknownChild = "turn.unknown_child";
    public const string TurnNoHolder = "turn.no_holder";
    public const string TurnHolderNotChild = "turn.holder_not_child";
    public const string TurnSameChild = "turn.same_child";
    public const string TurnNotYourTime = "turn.not_your_time";
    public const string TurnAlreadyOpen = "turn.already_open";
    public const string TurnCooldown = "turn.cooldown";
    public const string TurnGone = "turn.gone";

    public const string ExceptionBadDate = "exception.bad_date";
    public const string ExceptionBadWindow = "exception.bad_window";
    public const string ExceptionBadMinutes = "exception.bad_minutes";
    public const string ExceptionRange = "exception.range";
}
