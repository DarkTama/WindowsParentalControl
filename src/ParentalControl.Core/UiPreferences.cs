using System.Text.Json;

namespace ParentalControl.Core;

/// <summary>Per-user look of the WPF apps. Kept outside the database because the agent runs as a standard user.</summary>
public sealed record UiPreferences(string Theme = "system", string Language = "id", string AdminName = "")
{
    private static string DefaultPath => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "ParentalControl", "ui.json");

    public static UiPreferences Load(string? path = null)
    {
        try
        {
            var loaded = JsonSerializer.Deserialize<UiPreferences>(File.ReadAllText(path ?? DefaultPath));
            if (loaded != null)
                return new UiPreferences(ThemeChoice.Normalize(loaded.Theme), loaded.Language == "en" ? "en" : "id", (loaded.AdminName ?? "").Trim());
        }
        catch { } // missing or broken file: defaults
        return new UiPreferences();
    }

    public void Save(string? path = null)
    {
        try
        {
            var file = path ?? DefaultPath;
            var dir = Path.GetDirectoryName(file);
            if (!string.IsNullOrEmpty(dir)) Directory.CreateDirectory(dir);
            File.WriteAllText(file, JsonSerializer.Serialize(this));
        }
        catch { } // a preference that cannot be stored is not worth crashing for
    }
}
