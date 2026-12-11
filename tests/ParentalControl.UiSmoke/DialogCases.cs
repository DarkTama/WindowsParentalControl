using System.Windows;
using ParentalControl.Agent;

namespace ParentalControl.UiSmoke;

internal static class DialogCases
{
    // Worst case: well over 400 characters, so the first 400 are always there.
    private static readonly string LongMessage = string.Concat(Enumerable.Repeat(
        "Kerjakan PR matematika dulu sebelum main game, lalu makan malam bersama keluarga. ", 6));

    public static IEnumerable<(string Name, Func<FrameworkElement> Build)> All()
    {
        yield return ("prompt", () => new PromptDialogWindow(1, "Apakah sudah selesai belajarnya?", "NORMAL", -1, 120,
            ["Belum selesai", "Sebentar lagi"], (_, _, _) => { }));

        yield return ("prompt-urgent", () => new PromptDialogWindow(2, LongMessage.Substring(0, 400), "URGENT", -1, 15,
            [
                "Belum selesai", "Sebentar lagi", "Tugas sekolah belum",
                "Sedang mengerjakan PR", "Belum makan malam", "Sudah main tadi",
                "Lampu belum dimatikan", "Tunggu sampai selesai", "Nanti saja dulu",
                "Sedang ada tamu", "Sudah lewat jam", "Alasan lain di sini"
            ], (_, _, _) => { }));

        yield return ("prompt-reason", () =>
        {
            var prompt = new PromptDialogWindow(3, "Apakah sudah selesai belajarnya?", "NORMAL", -1, 120,
                ["Belum selesai", "Sebentar lagi"], (_, _, _) => { });
            // Same as pressing "No": Yes/No give way to the reason panel.
            ((UIElement)prompt.FindName("InitialActionGrid")).Visibility = Visibility.Collapsed;
            ((UIElement)prompt.FindName("ReasonPanel")).Visibility = Visibility.Visible;
            return prompt;
        });

        // Worst case: a 30 character requester name with no place to break.
        const string requester = "NamaAnakYangSangatPanjangSekal";
        yield return ("turn-asking", () => new TurnDialogWindow(new TurnDto(1, "ASKING", requester, false, 299, 0), _ => { }));
        yield return ("turn-forced", () => new TurnDialogWindow(new TurnDto(2, "COUNTDOWN", requester, true, 0, 600), _ => { }));

        yield return ("widget-settings", () => new FullscreenSettingsWindow(new WidgetSettings()));
    }
}
