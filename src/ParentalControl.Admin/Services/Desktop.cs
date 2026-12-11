using System.IO;
using System.Windows;
using System.Windows.Media.Imaging;
using ParentalControl.Core.Security;

namespace ParentalControl.Admin.Services;

/// <summary>Small desktop helpers the view models share.</summary>
public static class Desktop
{
    /// <returns>False when another program holds the clipboard.</returns>
    public static bool TryCopy(string text)
    {
        try
        {
            Clipboard.SetText(text);
            return true;
        }
        catch
        {
            return false;
        }
    }

    public static bool Confirm(string title, string text) =>
        MessageBox.Show(text, title, MessageBoxButton.YesNo, MessageBoxImage.Warning, MessageBoxResult.No) == MessageBoxResult.Yes;

    /// <summary>Black on white with its own quiet zone, so it scans in both themes.</summary>
    public static BitmapSource Qr(string content)
    {
        using var stream = new MemoryStream(TotpService.GenerateQrCodePng(content, 6));
        var image = new BitmapImage();
        image.BeginInit();
        image.CacheOption = BitmapCacheOption.OnLoad;
        image.StreamSource = stream;
        image.EndInit();
        image.Freeze();
        return image;
    }
}
