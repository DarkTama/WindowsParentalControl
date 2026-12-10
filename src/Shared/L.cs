namespace ParentalControl.Shared;

/// <summary>User-visible text from Strings.id.xaml / Strings.en.xaml. XAML uses {DynamicResource key}.</summary>
public static class L
{
    public static string Lang { get; private set; } = "id";

    public static void Load(System.Windows.Application app, string lang)
    {
        Lang = string.Equals(lang, "en", StringComparison.OrdinalIgnoreCase) ? "en" : "id";
        SharedDictionaries.Put(app, "Strings.", $"Strings.{Lang}");
    }

    /// <summary>The text for a key, with string.Format slots filled. A missing key returns the key.</summary>
    public static string T(string key, params object[] args)
    {
        if (System.Windows.Application.Current?.TryFindResource(key) is not string text) return key;
        return args.Length == 0 ? text : string.Format(text, args);
    }
}

internal static class SharedDictionaries
{
    /// <summary>Merges Shared/{name}.xaml into the app, replacing the merged one whose file name starts with <paramref name="slot"/>.</summary>
    public static void Put(System.Windows.Application app, string slot, string name)
    {
        var assembly = typeof(SharedDictionaries).Assembly.GetName().Name;
        var dictionary = new System.Windows.ResourceDictionary
        {
            Source = new Uri($"/{assembly};component/Shared/{name}.xaml", UriKind.Relative)
        };
        var merged = app.Resources.MergedDictionaries;
        for (var i = 0; i < merged.Count; i++)
        {
            if (merged[i].Source?.OriginalString.Contains($"/Shared/{slot}", StringComparison.OrdinalIgnoreCase) != true) continue;
            merged[i] = dictionary;
            return;
        }
        merged.Add(dictionary);
    }
}
