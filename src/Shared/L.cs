namespace ParentalControl.Shared;

/// <summary>User-visible text from Strings.id.xaml / Strings.en.xaml. XAML uses {DynamicResource key}.</summary>
public static class L
{
    public static string Lang { get; private set; } = "id";

    /// <summary>The admin's own name, put in place of {admin} in every string; "admin" until it is known.</summary>
    public static string AdminName { get; private set; } = "admin";

    /// <param name="adminName">A new admin name; null keeps the current one.</param>
    public static void Load(System.Windows.Application app, string lang, string? adminName = null)
    {
        Lang = string.Equals(lang, "en", StringComparison.OrdinalIgnoreCase) ? "en" : "id";
        if (adminName != null)
        {
            // Braces would read as format slots in L.T.
            var clean = adminName.Replace("{", "").Replace("}", "").Trim();
            AdminName = clean.Length == 0 ? "admin" : clean;
        }
        SharedDictionaries.Put(app, "Strings.", $"Strings.{Lang}", AdminName);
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
    public static void Put(System.Windows.Application app, string slot, string name, string adminName = "admin")
    {
        var assembly = typeof(SharedDictionaries).Assembly.GetName().Name;
        var dictionary = new System.Windows.ResourceDictionary
        {
            Source = new Uri($"/{assembly};component/Shared/{name}.xaml", UriKind.Relative)
        };
        foreach (var key in dictionary.Keys.OfType<string>().ToList())
        {
            if (dictionary[key] is string text && text.Contains("{admin}", StringComparison.Ordinal))
                dictionary[key] = text.Replace("{admin}", adminName, StringComparison.Ordinal);
        }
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
