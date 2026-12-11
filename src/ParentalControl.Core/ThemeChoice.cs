namespace ParentalControl.Core;

/// <summary>The theme rule shared by the WPF apps: follow Windows unless the user picked one.</summary>
public static class ThemeChoice
{
    public static string Normalize(string? mode) => mode?.ToLowerInvariant() switch
    {
        "light" => "light",
        "dark" => "dark",
        _ => "system",
    };

    /// <param name="mode">"system", "light" or "dark".</param>
    /// <param name="appsUseLightTheme">The Windows "AppsUseLightTheme" value; null when it is missing, which means light.</param>
    public static bool IsLight(string mode, int? appsUseLightTheme) => Normalize(mode) switch
    {
        "light" => true,
        "dark" => false,
        _ => appsUseLightTheme != 0,
    };
}
