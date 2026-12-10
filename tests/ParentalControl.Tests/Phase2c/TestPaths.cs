using System.Text.RegularExpressions;

namespace ParentalControl.Tests.Phase2c;

/// <summary>Helpers for the file-based checks.</summary>
internal static class TestPaths
{
    public static string RepoRoot()
    {
        var dir = new DirectoryInfo(AppContext.BaseDirectory);
        while (dir != null && !File.Exists(Path.Combine(dir.FullName, "ParentalControl.slnx")))
            dir = dir.Parent;
        return dir?.FullName ?? throw new InvalidOperationException("Repo root (ParentalControl.slnx) not found");
    }

    /// <summary>The custom properties of the CSS block with exactly this selector; values upper-cased.</summary>
    public static Dictionary<string, string> CssVars(string css, string selector)
    {
        var withoutComments = Regex.Replace(css, @"/\*.*?\*/", "", RegexOptions.Singleline);
        foreach (Match block in Regex.Matches(withoutComments, @"([^{}]+)\{([^{}]*)\}"))
        {
            if (block.Groups[1].Value.Trim() != selector) continue;
            var vars = new Dictionary<string, string>();
            foreach (var decl in block.Groups[2].Value.Split(';'))
            {
                var idx = decl.IndexOf(':');
                if (idx <= 0) continue;
                var name = decl[..idx].Trim();
                if (!name.StartsWith("--")) continue;
                vars[name] = decl[(idx + 1)..].Trim().ToUpperInvariant();
            }
            return vars;
        }
        throw new InvalidOperationException($"Selector '{selector}' not found");
    }
}
