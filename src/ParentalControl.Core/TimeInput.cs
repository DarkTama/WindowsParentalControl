namespace ParentalControl.Core;

/// <summary>
/// Parses a time typed by an admin: "21:30", "9:05", "21.30", "2130", "930", "7".
/// Ported from ituzlukov/WindowsParentalControl (MIT).
/// </summary>
public static class TimeInput
{
    public static bool TryParse(string? text, out TimeOnly time)
    {
        time = default;
        var s = text?.Trim().Replace('.', ':');
        if (string.IsNullOrEmpty(s)) return false;

        string hh, mm;
        var colon = s.IndexOf(':');
        if (colon >= 0)
        {
            hh = s[..colon];
            mm = s[(colon + 1)..];
            if (mm.Length != 2) return false;
        }
        else if (s.Length <= 2) { hh = s; mm = "0"; }
        else if (s.Length <= 4) { hh = s[..^2]; mm = s[^2..]; }
        else return false;

        if (hh.Length is < 1 or > 2 || !hh.All(char.IsAsciiDigit) || !mm.All(char.IsAsciiDigit)) return false;
        var h = int.Parse(hh);
        var m = int.Parse(mm);
        if (h > 23 || m > 59) return false;

        time = new TimeOnly(h, m);
        return true;
    }
}
