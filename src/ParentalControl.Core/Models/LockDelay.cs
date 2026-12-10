namespace ParentalControl.Core.Models;

/// <summary>Warning time before a remote lock. 0 locks at once; otherwise 5 to 60 seconds.</summary>
public static class LockDelay
{
    public static int Normalize(int? seconds) => seconds switch
    {
        null => 15,
        <= 0 => 0,
        _ => Math.Clamp(seconds.Value, 5, 60)
    };
}
