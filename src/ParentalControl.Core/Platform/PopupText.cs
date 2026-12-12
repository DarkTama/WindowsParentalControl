using System.Globalization;
using ParentalControl.Core.Data;

namespace ParentalControl.Core.Platform;

public enum PopupTitle
{
    SessionActive,
    TimeWarning,
    CurfewWarning,
    ScreenLocking,
    ParentMessage,
    UrgentMessage,
    ExtraTimeApproved,
    ScheduleApproved,
    WeeklyScheduleApproved,
    RequestDeclined,
    TurnEnding
}

/// <summary>
/// The fixed text of the Windows popups the child sees, in the child's language (language_preset).
/// The editable messages are in <see cref="SettingsRepository"/>.
/// </summary>
public static class PopupText
{
    private static readonly string[] IndonesianDays = ["Minggu", "Senin", "Selasa", "Rabu", "Kamis", "Jumat", "Sabtu"];

    public static string Language() => SettingsRepository.Get(SettingsRepository.KeyLanguagePreset, "id");

    /// <summary>The admin's own name, as the child should read it; "admin" while none is set or the settings cannot be read.</summary>
    public static string AdminName()
    {
        try { return SettingsRepository.GetAdminName(); }
        catch { return "admin"; }
    }

    private static string Pick(string lang, string id, string en) => lang == "en" ? en : id;

    public static string Title(PopupTitle title, string lang) => "Parental Control — " + title switch
    {
        PopupTitle.SessionActive => Pick(lang, "Sesi Aktif", "Session Started"),
        PopupTitle.TimeWarning => Pick(lang, "Peringatan Waktu Layar", "Screen Time Warning"),
        PopupTitle.CurfewWarning => Pick(lang, "Peringatan Jam Batas", "Allowed Hours Warning"),
        PopupTitle.ScreenLocking => Pick(lang, "Layar Dikunci", "Screen Locking"),
        PopupTitle.ParentMessage => Pick(lang, "Pesan", "Message"),
        PopupTitle.UrgentMessage => Pick(lang, "Mendesak", "Urgent"),
        PopupTitle.ExtraTimeApproved => Pick(lang, "Tambahan Waktu Disetujui!", "Extra Time Approved!"),
        PopupTitle.ScheduleApproved => Pick(lang, "Jadwal Disetujui!", "Schedule Approved!"),
        PopupTitle.WeeklyScheduleApproved => Pick(lang, "Jadwal Permanen Disetujui!", "Weekly Schedule Updated!"),
        PopupTitle.TurnEnding => Pick(lang, "Giliran Segera Berganti", "Turn Ending Soon"),
        _ => Pick(lang, "Permintaan Ditolak", "Request Declined")
    };

    public static string LogonBanner(string lang, string username, int allowedMinutes, TimeOnly start, TimeOnly end)
    {
        var hours = allowedMinutes / 60;
        var mins = allowedMinutes % 60;
        var time = hours > 0
            ? Pick(lang, $"{hours} jam {mins} menit", $"{hours} h {mins} min")
            : Pick(lang, $"{mins} menit", $"{mins} min");
        var window = $"{start:HH:mm} – {end:HH:mm}";

        return Pick(lang,
            $"Halo, {username}!\n\n• Jatah Waktu Layar Hari Ini: {time}\n• Jam Yang Diizinkan: {window}\n\nAnda akan menerima peringatan otomatis sebelum waktu sesi habis.",
            $"Hello, {username}!\n\n• Screen time today: {time}\n• Allowed hours: {window}\n\nYou will get a warning before your time runs out.");
    }

    public static string LockCountdown(string lang, string message, int seconds) =>
        message + "\n\n" + Pick(lang,
            $"(Layar akan otomatis dikunci dalam {seconds} detik)",
            $"(The screen will lock automatically in {seconds} seconds)");

    /// <summary>Translates the " (boleh sampai HH:mm)" note of a bonus grant.</summary>
    public static string Until(string untilText, string lang) =>
        lang == "en" ? untilText.Replace("boleh sampai", "allowed until") : untilText;

    public static string SessionTerminated(string lang) =>
        Pick(lang, "Administrator mengakhiri sesi ini.", "Administrator has terminated this session.");

    public static string ExtraTimeApproved(string lang, int minutes, string untilText) => Pick(lang,
        $"Kabar baik! Administrator telah menyetujui tambahan waktu layar sebesar +{minutes} menit untuk hari ini{untilText}.",
        $"Good news! {AdminName()} approved +{minutes} minutes of extra time for today{Until(untilText, lang)}.");

    public static string ScheduleApproved(string lang, DateOnly date, int minutes, TimeOnly start, TimeOnly end) => Pick(lang,
        $"Jadwal khusus untuk tanggal {date.ToString("dd/MM/yyyy", CultureInfo.InvariantCulture)} ({minutes}m, {start:HH:mm}–{end:HH:mm}) telah disetujui {AdminName()}.",
        $"{AdminName()} approved a special schedule for {date.ToString("d MMM yyyy", CultureInfo.InvariantCulture)} ({minutes}m, {start:HH:mm}–{end:HH:mm}).");

    public static string WeeklyScheduleApproved(string lang, DayOfWeek day, int minutes, TimeOnly start, TimeOnly end) => Pick(lang,
        $"Jadwal mingguan hari {IndonesianDays[(int)day]} ({minutes}m, {start:HH:mm}–{end:HH:mm}) telah diperbarui permanen oleh {AdminName()}.",
        $"{AdminName()} updated the weekly schedule for {day} ({minutes}m, {start:HH:mm}–{end:HH:mm}).");

    /// <summary>
    /// The preset decline reasons: 1 homework, 2 bedtime, 3 meal, 4 broken rule, anything else no reason.
    /// The same sentences as the web decline sheet (js/components/decline-sheet.js).
    /// </summary>
    public static string DeclineReason(string lang, int preset) => preset switch
    {
        1 => Pick(lang, "Selesaikan tugas sekolah terlebih dahulu.", "Finish your schoolwork first."),
        2 => Pick(lang, "Sudah waktunya tidur/istirahat.", "It is time to sleep and rest."),
        3 => Pick(lang, "Waktunya makan bersama keluarga.", "It is time for a family meal."),
        4 => Pick(lang, "Waktu bermain dibatasi karena melanggar aturan.", "Play time is limited because a rule was broken."),
        _ => Pick(lang, $"Permintaan ditolak oleh {AdminName()}.", $"{AdminName()} declined the request.")
    };

    /// <summary>Shown to the holder one minute before the screen locks for the other child.</summary>
    public static string TurnWarning(string lang, string requester) => Pick(lang,
        $"Sebentar lagi giliran {requester}. Layar dikunci dalam 1 menit. Simpan permainan atau pekerjaan Anda sekarang.",
        $"{requester}'s turn is next. The screen locks in 1 minute. Save your game or work now.");

    /// <summary>Shown to a held child who tries to unlock or sign in.</summary>
    public static string TurnHeld(string lang, string requester) => Pick(lang,
        $"Sekarang giliran {requester}. Anda bisa memakai PC lagi setelah giliran {requester} selesai.",
        $"It is {requester}'s turn now. You can use the PC again when {requester}'s turn ends.");

    /// <summary><paramref name="reason"/> is shown as typed.</summary>
    public static string RequestDeclined(string lang, string? reason) => reason == null
        ? Pick(lang, "Permintaan tambahan waktu layar Anda ditolak oleh administrator.", $"{AdminName()} declined your request for extra time.")
        : Pick(lang, $"Permintaan Anda ditolak: \"{reason}\"", $"Your request was declined: \"{reason}\"");
}
