# Project 2c: WPF and Agent Restyle Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Shrink the WPF Admin to a first-run wizard plus a status page, restyle it and the agent with the web's tokens, and move the child message templates to the web.

**Architecture:** `src/Shared/` holds the token, string and control dictionaries plus three small helpers, linked into both WPF projects. Setup rules live in `Core` where the self-check runner can test them; WPF view models only call them. A new `UiSmoke` project renders every WPF screen to PNG so a headless worker can check what it built.

**Tech Stack:** .NET 8 (net8.0-windows), WPF, CommunityToolkit.Mvvm 8.4.0, ASP.NET Core minimal API, plain HTML/CSS/ES modules. MaterialDesignThemes is removed.

**Spec:** `docs/superpowers/specs/2026-12-10-project2-ui-redesign-design.md` (Goals 1, 2, 5, 6, 7; sections 2, 3, 5, 6; Verification). Also `docs/superpowers/handoff/2026-12-10-project2-status.md` sections 6 and 7, whose decisions are final. Mockup: https://claude.ai/artifact/J9n8A5d1gU1P1n8MUxLPH7 (`project/WpfSetup.dc.html`, `project/AgentWidget.dc.html`). The mockup is the visual reference; where it disagrees with this plan, this plan wins.

## Global Constraints

- Branch: `feat/project2c-wpf-agent`, based on `feat/project2b-web-admin`.
- Commit messages carry **no** `Co-Authored-By` or other attribution lines.
- Tests: `dotnet run --project tests/ParentalControl.Tests -c Debug` → all `✅` lines, exit 0. The `UpdateService CheckForUpdatesAsync` assertion can fail with GitHub "Forbidden"; rerun once. Task 1 splits new checks into one file per task under `tests/ParentalControl.Tests/Phase2c/`.
- Build: `dotnet build ParentalControl.slnx -c Debug` → 0 errors.
- UI gate (every task that touches XAML): `dotnet run --project tests/ParentalControl.UiSmoke -c Debug -- <empty folder in your scratchpad>` → exit 0. Open the PNGs of the screens you changed and check them.
- JS syntax gate (Task 2): `for f in $(git ls-files -co --exclude-standard 'src/ParentalControl.Service/wwwroot/js/*.js'); do node --check "$f" || echo "FAIL $f"; done` → no `FAIL`.
- The web is the main panel. Nothing already on the web gets a second control in WPF.
- Code identifiers, DB columns and existing API fields keep their names. API changes are additive.
- Colours only through `{DynamicResource --name}` or `SetResourceReference`. No hex, `Brushes.*` or `Color.FromRgb` outside `src/Shared/Tokens.*.xaml`.
- **Muted text (`--fg-muted`) is never placed on `--raised`.**
- Gold (`--accent`) only for primary button fill (with `--on-accent` text), selected state and focus visuals.
- Remaining time uses `--info`; "almost out" uses `--warning`. No gradients, glows or blur; the only effect is `--shadow-elevated`.
- Motion: press `scale(.97)` over 160 ms with spline `0.23,1,0.32,1`; theme switch fades over 200 ms; hover effects are colour only. When Windows "Animation effects" is off (`SystemParameters.ClientAreaAnimation == false`) nothing animates, including the widget pulse.
- Every user-visible string in Admin and Agent is a key in both `Strings.id.xaml` and `Strings.en.xaml`. The term is "tambahan waktu" / "extra time"; grace, bonus and extension never appear. No emoji.
- `src/Shared/*.cs` compiles into the Agent, which has `UseWindowsForms`: fully qualify or alias `Application`, `Button`, `Color`, `Window`.
- Controls are at least 40 px high (primary actions 44 px) and reachable by Tab with a visible gold focus.
- Skills are in `~/.agents/skills` (`ui-ux-pro-max`, `emil-design-eng`). Tasks name the ones to load. A skill never overrides these constraints.

## Review Focus

- Setup is re-run, or opens on an existing install without TOTP → existing limits, day schedules and exceptions stay unless the parent changes them. Test in Task 3.
- One message template is saved blank → only that message falls back to its default; the other seven customised texts survive (today `GetMessage` rewrites all of them). Test in Task 2.
- Child language is changed on the web, then a message is edited in the same visit → the editor shows the new language's text, never writes the old one back. Task 2.
- Parent makes a new TOTP key or turns TOTP on, then closes the app or types a wrong code → the old key and state still work. Test in Task 3.
- The theme or language changes while the widget is in warning, locked or mini state → colours and texts update, the state is kept. Tasks 4, 8 (checklist).

## WPF screen inventory

| Screen / control today | Decision | Where it lives after 2c |
|---|---|---|
| Top nav: Dashboard, Settings | Deleted | — |
| Service status indicator | Kept | Sidebar card (Task 6) |
| First-launch language MessageBox | Kept | Language choice in wizard step 1, first run only |
| Standard user cards (limit, remaining, window) | Moved | Web Beranda child cards and Jadwal (has it) |
| Refresh users, account sync | Kept | Sync on app start; "Reload" in wizard step 1 |
| Administrator list and note | Kept | Disabled rows in wizard step 1 |
| Events grid (all users) | Moved, reduced | Web Beranda: 8 newest from 24 h (has it). The full log with SIDs is gone |
| User header: SID, account type | Deleted | — |
| Restricted flag, "Remove limits" | Kept | Unmark in wizard step 1 (the web cannot do this) |
| Today's usage "Set" (absolute) | Deleted | Web −15/+15/+30/+60 covers the need (has it) |
| +15 / +30 / +60 and today's extra time | Moved | Web child card (has it) |
| Daily minutes, start, end, "Set limits" | Moved | Web schedule editor (has it); first value set in wizard step 2 |
| 7-day grid, quick presets, save | Moved | Web schedule editor (has it; web preset numbers win) |
| Exceptions: add, list, delete | Moved | Web schedule editor (has it) |
| Today's app activity | Moved | Web Aktivitas (has it) |
| Per-user events grid | Moved, reduced | Web Beranda recent events |
| Telegram token, chat ID, detect, guide, test | Kept | Wizard step 3 and status page |
| 3 notification toggles | Moved | Web Pengaturan (has it) |
| Warning intervals | Moved | Web Pengaturan (has it) |
| Daily request limit | Moved | Web Pengaturan (has it) |
| ID/EN preset buttons | Moved | Web Pengaturan, "Bahasa di PC anak" (has it) |
| 8 child message templates | Moved | Web Pengaturan — **added by Task 2** |
| TOTP enable, new key, key, QR | Kept | Wizard step 3 and status page |
| TOTP setup URI box, typing a key by hand | Deleted | — |
| Version | Kept | Status page |
| Update check, changelog, download and install | Moved | Web Pengaturan (has it) |
| "Save all" bar, back buttons | Deleted | Each section saves itself |

## File Map

```
src/Shared/{Tokens.Dark,Tokens.Light,Strings.id,Strings.en,Controls}.xaml      T1
src/Shared/{ThemeManager,Motion,L}.cs                                          T1
src/ParentalControl.Core/UiPreferences.cs, ThemeChoice.cs                      T1
src/ParentalControl.{Admin,Agent}/*.csproj                                     T1 (T6 removes MaterialDesign)
tests/ParentalControl.Tests/{Program.cs,Phase2c/TestPaths.cs,Phase2c/UiChecks.cs}  T1
tests/ParentalControl.UiSmoke/{*.csproj,Program.cs}                            T1
tests/ParentalControl.Tests/Phase2c/MessageChecks.cs                           T2
src/ParentalControl.Core/{Data/SettingsRepository.cs,Models/SettingsInput.cs,WebAddress.cs}  T2
src/ParentalControl.Service/Web/WebServerHost.cs                               T2
wwwroot/js/admin/tabs/{settings,settings-messages}.js, css/admin/settings.css, i18n/*.json   T2
tests/ParentalControl.Tests/Phase2c/SetupChecks.cs                             T3
src/ParentalControl.Core/Setup/{SetupState,SetupSchedule,ChildSetup,UserSync,TotpSetup,TelegramSetup}.cs  T3
src/ParentalControl.Agent/{Program.cs,AgentController.cs,WidgetWindow.xaml(.cs)}, UiSmoke/WidgetCases.cs   T4
src/ParentalControl.Agent/{PromptDialogWindow,FullscreenSettingsWindow}.xaml(.cs), UiSmoke/DialogCases.cs  T5
src/ParentalControl.Admin/**, UiSmoke/AdminCases.cs                            T6 then T7
tests/ParentalControl.Tests/Phase2c/GuardChecks.cs, README.md                  T8
```

## Waves

| Wave | Runs in parallel | Why it is safe | Suggested model |
|---|---|---|---|
| 1 | T1 | Everything else builds on it | Sonnet |
| 2 | T2, T3, T4, T5 | Disjoint files (map above). T1 creates every string key, every check file stub and every smoke case file | Sonnet for T2, T3, T4; Haiku for T5 |
| 3 | T6 | Needs T2 (web covers the messages before the WPF screen is deleted) and T3 | Sonnet |
| 4 | T7 | Fills the wizard inside T6's shell, reusing its two section controls | Sonnet |
| 5 | T8 | Touches files across the tree | Sonnet |

Merge each wave into `feat/project2c-wpf-agent` and rerun the gates before starting the next.

---

### Task 1: Shared theme, strings, controls, test scaffold and UI smoke

**Skills:** `ui-ux-pro-max` (control states).

**Files:** per the File Map.

**Interfaces (produced; every later task uses these):**
- Dictionaries: brush keys are the CSS names verbatim (`--bg`, `--fg-muted`, `--ink-950`, …); `--shadow-elevated` is a `DropShadowEffect` (`BlurRadius="24" ShadowDepth="8" Direction="270" Opacity="0.36"`).
- `Controls.xaml` styles: `Btn.Primary`, `Btn.Secondary`, `Btn.Danger` (`--danger-solid` / `--on-danger`), `Btn.Ghost`, `Chip` (for `RadioButton` and `ToggleButton`), `Card` (`Border`), `Text.Title`, `Text.Body`, `Text.Hint`, `Text.Label`; implicit styles for `TextBox`, `CheckBox`, `ComboBox`, `ComboBoxItem` (full templates, so dark mode has no white boxes).
- `ParentalControl.Core.ThemeChoice`: `static string Normalize(string? mode)` → `"system"|"light"|"dark"`; `static bool IsLight(string mode, int? appsUseLightTheme)`.
- `ParentalControl.Core.UiPreferences`: `record UiPreferences(string Theme = "system", string Language = "id")` with `static UiPreferences Load(string? path = null)` and `void Save(string? path = null)`; default path `%LocalAppData%\ParentalControl\ui.json`; neither throws.
- `ParentalControl.Shared.ThemeManager`: `static void Init(System.Windows.Application app)`, `static string Mode { get; }`, `static void SetMode(string mode)` (saves and applies), `static void Attach(System.Windows.Window window)` (dark title bar through `DwmSetWindowAttribute` 20, kept in step; 200 ms cross-fade for a window whose content is a `Panel` named `ThemeRoot`), `static void Shutdown()`.
- `ParentalControl.Shared.Motion`: `static bool Enabled`; attached property `Motion.PressScale` (set by the button styles).
- `ParentalControl.Shared.L`: `static string Lang { get; }`, `static void Load(System.Windows.Application app, string lang)` (anything but `en` is `id`), `static string T(string key, params object[] args)` (missing key → the key).
- XAML text: `{DynamicResource admin.next}`.
- Both csproj: `<Page Include="..\Shared\*.xaml" Link="Shared\%(Filename).xaml" />` and `<Compile Include="..\Shared\*.cs" Link="Shared\%(Filename).cs" />`. Dictionary URI: `/{assembly};component/Shared/{name}.xaml`.
- Tests: `TestPaths.RepoRoot()`, `TestPaths.CssVars(css, selector)` (moved from `Program.cs`), and `UiChecks.Run()`, `MessageChecks.Run()`, `SetupChecks.Run()`, `GuardChecks.Run()` called from `Program.cs` before "Cleanup test user" (the last three start empty).
- UiSmoke: console app, `[STAThread]`, `net8.0-windows`, `UseWPF`, references Admin and Agent, added to `ParentalControl.slnx`. Sets `PARENTAL_CONTROL_DATA_DIR` to a temp folder, loads the dictionaries from the Admin assembly, and renders each case for dark/light × id/en to `<out>/<case>-<theme>-<lang>.png` with `RenderTargetBitmap` (windows are never shown; render their `Content`). Any exception → exit 1. Case files `AdminCases.cs`, `WidgetCases.cs`, `DialogCases.cs` each expose `static IEnumerable<(string Name, Func<FrameworkElement> Build)> All()`. Seed them with the current `WidgetWindow` and both dialogs; `AdminCases` starts empty (today's `MainWindow` needs MaterialDesign resources and is replaced by Task 6). It must never reference a `ParentalControl.Shared` type by name (both assemblies define them).

**Theme rules:** system mode reads `HKCU\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize\AppsUseLightTheme` (missing = light) and re-reads on `SystemEvents.UserPreferenceChanged`, marshalled to the dispatcher. `Shutdown` unsubscribes.

**Strings.** Both dictionaries get exactly these keys (`{0}` are `string.Format` slots).

| key | id | en |
|---|---|---|
| admin.window_title | Kontrol Orang Tua · Setup | Parental Control · Setup |
| admin.first_setup | Setup pertama | First setup |
| admin.step.children | Pilih anak | Choose children |
| admin.step.schedule | Jadwal dasar | Base schedule |
| admin.step.connect | Telegram & kode masuk | Telegram & sign-in code |
| admin.step.done | Selesai | Done |
| admin.step.progress | Langkah {0} dari {1} | Step {0} of {1} |
| admin.next | Lanjut | Next |
| admin.back | Kembali | Back |
| admin.finish | Selesai | Finish |
| admin.cancel | Batal | Cancel |
| admin.confirm | Lanjutkan | Continue |
| admin.open_web | Buka dashboard web | Open web dashboard |
| admin.copy | Salin | Copy |
| admin.copied | Tersalin | Copied |
| admin.error | Terjadi kesalahan: {0} | Something went wrong: {0} |
| admin.service.running | Service berjalan | Service running |
| admin.service.console | Service berjalan (konsol) | Service running (console) |
| admin.service.stopped | Service berhenti | Service stopped |
| admin.service.stopped_hint | Batas waktu tidak ditegakkan dan dashboard web tidak bisa dibuka. Nyalakan ulang PC ini. | Limits are not enforced and the web dashboard will not open. Restart this PC. |
| admin.service.version_port | {0} · port {1} | {0} · port {1} |
| admin.language | Bahasa di PC anak | Language on the child's PC |
| admin.language.id | Bahasa Indonesia | Bahasa Indonesia |
| admin.language.en | English | English |
| admin.theme | Tema | Theme |
| admin.theme.system | Ikuti sistem | Follow system |
| admin.theme.light | Terang | Light |
| admin.theme.dark | Gelap | Dark |
| admin.children.title | Akun mana milik anak? | Which accounts belong to children? |
| admin.children.hint | Hanya akun Windows standar yang bisa dibatasi. | Only standard Windows accounts can be limited. |
| admin.children.administrator | Administrator | Administrator |
| admin.children.admin_note | Akun administrator tidak bisa dibatasi. Ubah dulu menjadi akun standar. | Administrator accounts cannot be limited. Change them to standard accounts first. |
| admin.children.none | Belum ada akun Windows standar. Buat akun untuk anak di Pengaturan Windows, lalu muat ulang. | No standard Windows account yet. Create one for your child in Windows Settings, then reload. |
| admin.children.reload | Muat ulang | Reload |
| admin.children.pick_one | Pilih minimal satu akun. | Choose at least one account. |
| admin.children.unmark_title | Hapus batas? | Remove limits? |
| admin.children.unmark_body | Batas dan jadwal mingguan {0} akan dihapus. | {0}'s limit and weekly schedule will be deleted. |
| admin.children.load_failed | Gagal membaca akun Windows: {0} | Could not read Windows accounts: {0} |
| admin.schedule.title | Jadwal dasar untuk {0} | Base schedule for {0} |
| admin.schedule.hint | Bisa diubah kapan saja dari dashboard web. Format jam boleh 1700 atau 17:00. | You can change this any time on the web dashboard. Times can be 1700 or 17:00. |
| admin.schedule.minutes | Jatah harian (menit) | Daily allowance (minutes) |
| admin.schedule.start | Boleh mulai | From |
| admin.schedule.end | Sampai | Until |
| admin.schedule.presets | Preset cepat | Quick presets |
| admin.schedule.preset_school | Hari sekolah | School days |
| admin.schedule.preset_weekend | Akhir pekan lebih lama | Longer weekends |
| admin.schedule.preset_holiday | Libur | Holiday |
| admin.schedule.keep | Pakai jadwal yang sudah ada | Keep the current schedule |
| admin.schedule.invalid_minutes | Menit harus antara 1 dan 1440. | Minutes must be 1 to 1440. |
| admin.schedule.invalid_time | Jam tidak valid. | That time is not valid. |
| admin.schedule.invalid_window | Jam mulai harus sebelum jam selesai. | The start must be before the end. |
| admin.telegram.title | Telegram (opsional) | Telegram (optional) |
| admin.telegram.token | Token bot | Bot token |
| admin.telegram.chat | Chat ID (angka) | Chat ID (number) |
| admin.telegram.guide | 1. Buat bot di @BotFather. 2. Buka bot itu dan kirim /start. 3. Tempel token, lalu tekan Deteksi ID. | 1. Create a bot with @BotFather. 2. Open it and send /start. 3. Paste the token, then press Detect ID. |
| admin.telegram.detect | Deteksi ID | Detect ID |
| admin.telegram.test | Kirim pesan tes | Send test message |
| admin.telegram.save | Simpan Telegram | Save Telegram |
| admin.telegram.saved | Telegram tersimpan | Telegram saved |
| admin.telegram.checking | Memeriksa… | Checking… |
| admin.telegram.need_token | Isi token bot dulu. | Enter the bot token first. |
| admin.telegram.need_both | Isi token bot dan Chat ID dulu. | Enter the bot token and chat ID first. |
| admin.telegram.numeric | Chat ID harus angka, bukan @username. | The chat ID must be a number, not @username. |
| admin.telegram.none | Belum ada pesan. Kirim /start ke bot dulu. | No messages yet. Send /start to the bot first. |
| admin.telegram.found | ID {0} ditemukan ({1}) | Found ID {0} ({1}) |
| admin.telegram.sent | Pesan tes terkirim | Test message sent |
| admin.telegram.failed | Gagal: {0} | Failed: {0} |
| admin.telegram.test_message | Pesan tes Parental Control dari {0} | Parental Control test message from {0} |
| admin.totp.title | Kode masuk dashboard web | Web dashboard sign-in code |
| admin.totp.intro | Dashboard web dikunci dengan kode 6 angka dari aplikasi authenticator, supaya anak tidak bisa membukanya. | The web dashboard is locked with a 6-digit code from an authenticator app, so your child cannot open it. |
| admin.totp.on | Aktif | On |
| admin.totp.off | Belum aktif. Siapa pun di jaringan rumah bisa membuka dashboard. | Off. Anyone on your home network can open the dashboard. |
| admin.totp.scan | Pindai kode QR ini dengan authenticator | Scan this QR code with your authenticator |
| admin.totp.key | Atau masukkan kunci ini | Or type this key |
| admin.totp.code | Kode 6 angka dari authenticator | 6-digit code from the authenticator |
| admin.totp.activate | Aktifkan | Turn on |
| admin.totp.bad_code | Kode salah. Periksa jam ponsel, lalu coba lagi. | Wrong code. Check your phone's clock and try again. |
| admin.totp.new_key | Buat kunci baru | New key |
| admin.totp.new_key_warning | Setelah kunci baru aktif, kode lama di ponsel tidak berlaku lagi. | Once the new key is on, the old codes on your phone stop working. |
| admin.totp.disable | Matikan | Turn off |
| admin.totp.disable_warning | Dashboard web akan terbuka tanpa kode. | The web dashboard will open without a code. |
| admin.done.title | Siap dipakai | All set |
| admin.done.body | Atur waktu, jadwal, dan pesan dari ponsel atau browser. | Manage time, schedules and messages from your phone or browser. |
| admin.status.title | Status | Status |
| admin.status.address | Alamat dashboard web | Web dashboard address |
| admin.status.scan | Pindai dari ponsel di jaringan yang sama | Scan with a phone on the same network |
| admin.status.no_network | PC ini tidak tersambung ke jaringan. Alamat hanya berlaku di PC ini. | This PC is not on a network. The address only works on this PC. |
| admin.status.rerun | Jalankan setup lagi | Run setup again |
| admin.status.settings_on_web | Jadwal, batas, notifikasi, pesan, bahasa, dan pembaruan ada di dashboard web. | Schedules, limits, notifications, messages, language and updates are on the web dashboard. |
| agent.widget.title | Widget Parental Control | Parental Control widget |
| agent.widget.remaining | SISA WAKTU HARI INI | TIME LEFT TODAY |
| agent.widget.window_unknown | Jam batas: --:-- | Allowed hours: --:-- |
| agent.widget.locked | Sesi terkunci (dijeda) | Session locked (paused) |
| agent.widget.curfew_tip | Waktu dibatasi oleh jam batas, bukan jatah harian | Limited by the allowed hours, not the daily allowance |
| agent.widget.request | Minta tambahan waktu | Ask for extra time |
| agent.widget.settings_tip | Pengaturan widget | Widget settings |
| agent.widget.collapse_tip | Kecilkan widget | Shrink widget |
| agent.widget.expand_tip | Perbesar widget | Expand widget |
| agent.widget.declined_title | Permintaan ditolak | Request declined |
| agent.widget.declined_default | Permintaan ditolak oleh orang tua. | Your parent declined the request. |
| agent.widget.close | Tutup | Close |
| agent.tray.name | Parental Control Agent | Parental Control Agent |
| agent.tray.user | Pengguna: {0} | User: {0} |
| agent.tray.toggle | Tampilkan / sembunyikan widget | Show / hide widget |
| agent.tray.settings | Pengaturan widget | Widget settings |
| agent.tray.request | Minta tambahan waktu… | Ask for extra time… |
| agent.tray.unrestricted | Parental Control: akun tidak dibatasi | Parental Control: no limits |
| agent.tray.locked | Parental Control: sesi dikunci | Parental Control: session locked |
| agent.tray.left_hm | Parental Control: sisa {0}j {1}m | Parental Control: {0}h {1}m left |
| agent.tray.left_m | Parental Control: sisa {0}m | Parental Control: {0}m left |
| agent.prompt.title | Pesan dari orang tua | Message from your parent |
| agent.prompt.urgent | Pesan mendesak dari orang tua | Urgent message from your parent |
| agent.prompt.countdown | {0} dtk | {0} s |
| agent.prompt.yes | Ya / Siap | Yes / OK |
| agent.prompt.no | Tidak | No |
| agent.prompt.reason_label | Pilih atau tulis alasan | Pick or write a reason |
| agent.prompt.back | Kembali | Back |
| agent.prompt.send | Kirim alasan | Send reason |
| agent.prompt.no_reason | Ditolak tanpa alasan khusus | No reason given |
| agent.settings.title | Pengaturan widget | Widget settings |
| agent.settings.heading | Saat layar penuh (game / video) | When full screen (game / video) |
| agent.settings.corner | Posisi sudut | Corner |
| agent.settings.top_right | Kanan atas | Top right |
| agent.settings.top_left | Kiri atas | Top left |
| agent.settings.bottom_right | Kanan bawah | Bottom right |
| agent.settings.bottom_left | Kiri bawah | Bottom left |
| agent.settings.monitor | Layar tujuan | Target screen |
| agent.settings.monitor_item | Monitor {0} [{1}x{2}] | Monitor {0} [{1}x{2}] |
| agent.settings.primary | (utama) | (primary) |
| agent.settings.opacity | Transparansi saat game | Opacity during games |
| agent.settings.collapse | Kecilkan jadi mini pada satu layar | Shrink to mini on a single screen |
| agent.settings.preview | Coba posisi (8 detik) | Preview position (8 s) |
| agent.settings.theme | Tema | Theme |
| agent.settings.theme_system | Ikuti sistem | Follow system |
| agent.settings.theme_light | Terang | Light |
| agent.settings.theme_dark | Gelap | Dark |
| agent.settings.cancel | Batal | Cancel |
| agent.settings.save | Simpan | Save |

- [ ] **Step 1: Write the failing tests** in `Phase2c/UiChecks.cs` (move `RepoRoot` and `CssVars` to `TestPaths` first):

```csharp
var css = File.ReadAllText(Path.Combine(TestPaths.RepoRoot(), "src/ParentalControl.Service/wwwroot/css/tokens.css"));
var dark = TestPaths.CssVars(css, ":root").Where(v => v.Value.StartsWith('#')).ToDictionary(v => v.Key, v => v.Value);
var light = TestPaths.CssVars(css, ":root[data-theme=light]");
XNamespace x = "http://schemas.microsoft.com/winfx/2006/xaml";
XDocument Shared(string name) => XDocument.Load(Path.Combine(TestPaths.RepoRoot(), "src/Shared", name));

foreach (var (file, expected) in new[] {
    ("Tokens.Dark.xaml", dark),
    ("Tokens.Light.xaml", dark.ToDictionary(v => v.Key, v => light.GetValueOrDefault(v.Key, v.Value))) })
{
    var brushes = Shared(file).Descendants().Where(e => e.Name.LocalName == "SolidColorBrush")
        .ToDictionary(e => (string)e.Attribute(x + "Key")!, e => ((string)e.Attribute("Color")!).ToUpperInvariant());
    Debug.Assert(brushes.Keys.Order().SequenceEqual(expected.Keys.Order()), $"{file}: token names differ from tokens.css");
    foreach (var (name, value) in expected) Debug.Assert(brushes[name] == value, $"{file}: {name} is {brushes[name]}, CSS says {value}");
    Debug.Assert(Shared(file).Descendants().Any(e => e.Name.LocalName == "DropShadowEffect" && (string?)e.Attribute(x + "Key") == "--shadow-elevated"), $"{file}: shadow");
}

Dictionary<string, string> Strings(string file) => Shared(file).Root!.Elements().ToDictionary(e => (string)e.Attribute(x + "Key")!, e => e.Value);
var sid = Strings("Strings.id.xaml");
var sen = Strings("Strings.en.xaml");
Debug.Assert(sid.Keys.Order().SequenceEqual(sen.Keys.Order()), "Strings.id and Strings.en need the same keys");
string Slots(string s) => string.Join(",", Regex.Matches(s, @"\{\d\}").Select(m => m.Value).Distinct().Order());
foreach (var key in sid.Keys) Debug.Assert(Slots(sid[key]) == Slots(sen[key]) && sid[key].Length > 0 && sen[key].Length > 0, $"Slots or blank: {key}");
foreach (var v in sid.Values.Concat(sen.Values)) Debug.Assert(!Regex.IsMatch(v, @"\b(grace|bonus|extension)\b", RegexOptions.IgnoreCase), $"Old term in: {v}");

Debug.Assert(ThemeChoice.Normalize(null) == "system" && ThemeChoice.Normalize("DARK") == "dark" && ThemeChoice.Normalize("x") == "system", "Theme mode");
Debug.Assert(ThemeChoice.IsLight("light", 0) && !ThemeChoice.IsLight("dark", 1) && !ThemeChoice.IsLight("system", 0) && ThemeChoice.IsLight("system", null), "Theme resolve");
var prefs = Path.Combine(Path.GetTempPath(), $"pc-ui-{Guid.NewGuid():N}.json");
Debug.Assert(UiPreferences.Load(prefs) == new UiPreferences(), "Missing file gives defaults");
new UiPreferences("dark", "en").Save(prefs);
Debug.Assert(UiPreferences.Load(prefs) == new UiPreferences("dark", "en"), "Round trip");
File.WriteAllText(prefs, "{oops");
Debug.Assert(UiPreferences.Load(prefs) == new UiPreferences(), "Broken file gives defaults");
File.Delete(prefs);
Console.WriteLine("✅ WPF Tokens, Strings & Theme Passed.");
```

- [ ] **Step 2: Run, expect a compile failure** (`ThemeChoice` not found).
- [ ] **Step 3: Implement** the Core types, the dictionaries, the helpers and the csproj links. Do not merge the new dictionaries into either app yet (MaterialDesign is still live in Admin; Tasks 4 and 6 do it).
- [ ] **Step 4: Create UiSmoke** with the three case files; add it to the solution.
- [ ] **Step 5: Run tests, build, UI gate → PASS.**
- [ ] **Step 6: Commit** `feat(wpf): shared tokens, strings, theme switching and UI smoke render`

### Task 2: Child messages on the web, agent language and web address

**Skills:** `ui-ux-pro-max`, `mobile-native`.

**Files:** per the File Map.

**Interfaces:**
- Produces (C#):
  - `static IReadOnlyDictionary<string,string> SettingsRepository.DefaultMessages(string lang)` keyed by the `KeyMsg*` constants; `ApplyLanguagePreset` uses it, texts unchanged.
  - `GetMessage`: a blank or missing value returns that key's default for the stored preset and **writes nothing**. Unknown key → `""`.
  - `SettingsInput.MessageNames`: API name → key, in this order: `limitWarn, curfewWarn, limitReached, curfewReached, loginDeniedLimit, loginDeniedCurfew, remoteLock, bonusGranted`.
  - `ParentalControl.Core.WebAddress`: `static int Port(string? envValue)` (1–65535, else 5050; `WebServerHost` uses it), `record NetworkCandidate(string Address, bool HasGateway, bool IsVirtual)`, `static string? PickLanAddress(IEnumerable<NetworkCandidate>)` (IPv4, no loopback or 169.254; order: gateway and physical, physical, gateway, any), `static IEnumerable<NetworkCandidate> Detect()` (up interfaces only), `static string AdminUrl(string host, int port)` → `http://{host}:{port}/admin`.
- Produces (HTTP):
  - `GET /api/admin/settings` gains `messages: {name: effective text}` and `messageDefaults: {name: default text}`.
  - `POST /api/admin/settings` accepts `messages: {name: string}`, any subset. Unknown name, non-string or more than 500 characters → 400, nothing written. Values are trimmed; blank stores `""`. `languagePreset` is applied before `messages`.
  - `GET /api/agent/status` gains `language` in both response branches (used by Task 4).
- Consumes (web): `openSheet`, `runAction`, `store`, `el`, `t` from the 2b shell.
- Produces (web): `messagesSection(): {root: HTMLElement, sync(): void}` in `settings-messages.js`.

**Web decisions:**
- A card "Pesan untuk anak" between the child-language card and notifications: eight rows (name, current text clamped to 2 lines, "Ubah" button with `data-needs-pc`). Muted text sits on the surface, never on raised.
- "Ubah" opens a sheet: textarea (`maxlength="500"`, 16 px) prefilled, placeholder hint (limitWarn `{minutes}`; curfewWarn `{curfew_end}, {minutes}`; bonusGranted `{minutes}`; none otherwise), "Kembalikan teks bawaan" (fills the default, does not save), Simpan. Close first, then `runAction` with key `set:message:<name>`; the retry keeps the text. After success `await store.loadSettings()`.
- `sync()` updates the row texts in place; an open sheet is never rebuilt.
- After a child-language change in `settings.js`, call `await store.loadSettings()` so the rows show the new texts.

New i18n keys (write each literally):

| key | id | en |
|---|---|---|
| admin.msg.title | Pesan untuk anak | Messages for the child |
| admin.msg.hint | Teks yang muncul di PC anak. | Text shown on the child's PC. |
| admin.msg.edit | Ubah | Edit |
| admin.msg.label | Teks pesan | Message text |
| admin.msg.placeholders | Bisa dipakai: {list} | You can use: {list} |
| admin.msg.empty_hint | Kosongkan untuk memakai teks bawaan. | Leave empty to use the default text. |
| admin.msg.reset | Kembalikan teks bawaan | Restore default text |
| admin.msg.saved | Pesan tersimpan | Message saved |
| admin.msg.limit_warn | Peringatan sisa jatah | Allowance warning |
| admin.msg.curfew_warn | Peringatan jam batas | Allowed-hours warning |
| admin.msg.limit_reached | Jatah harian habis | Daily allowance used up |
| admin.msg.curfew_reached | Jam batas tiba | Allowed hours are over |
| admin.msg.login_denied_limit | Login ditolak: jatah habis | Sign-in refused: no time left |
| admin.msg.login_denied_curfew | Login ditolak: di luar jam | Sign-in refused: outside allowed hours |
| admin.msg.remote_lock | Sebelum layar dikunci | Before the screen locks |
| admin.msg.extra_granted | Tambahan waktu diberikan | Extra time granted |

- [ ] **Step 1: Write the failing tests** in `MessageChecks.cs`:

```csharp
SettingsRepository.ApplyLanguagePreset("id");
SettingsRepository.Set(SettingsRepository.KeyMsgLimitWarn, "custom warn {minutes}");
SettingsRepository.Set(SettingsRepository.KeyMsgRemoteLock, "");
Debug.Assert(SettingsRepository.GetMessage(SettingsRepository.KeyMsgRemoteLock) == SettingsRepository.DefaultMessages("id")[SettingsRepository.KeyMsgRemoteLock], "Blank falls back");
Debug.Assert(SettingsRepository.Get(SettingsRepository.KeyMsgLimitWarn) == "custom warn {minutes}", "Fallback must not rewrite other messages");
Debug.Assert(SettingsInput.MessageNames.Count == 8 && SettingsRepository.DefaultMessages("en").Count == 8, "Eight messages");

bool Apply(string json) { using var d = System.Text.Json.JsonDocument.Parse(json); return SettingsInput.TryApply(d.RootElement, out _); }
Debug.Assert(Apply("""{"messages":{"remoteLock":"  Istirahat dulu  "}}""") && SettingsRepository.Get(SettingsRepository.KeyMsgRemoteLock) == "Istirahat dulu", "Saved trimmed");
foreach (var bad in new[] { """{"messages":{"nope":"x"}}""", """{"messages":{"remoteLock":5}}""", """{"messages":[]}""",
    "{\"messages\":{\"remoteLock\":\"ok\",\"limitWarn\":\"" + new string('a', 501) + "\"}}" })
    Debug.Assert(!Apply(bad), $"Should reject {bad[..Math.Min(60, bad.Length)]}");
Debug.Assert(SettingsRepository.Get(SettingsRepository.KeyMsgRemoteLock) == "Istirahat dulu", "Rejected payload changes nothing");
Debug.Assert(Apply("""{"languagePreset":"en","messages":{"remoteLock":"mine"}}""") && SettingsRepository.Get(SettingsRepository.KeyMsgRemoteLock) == "mine", "Language first, then messages");
SettingsRepository.ApplyLanguagePreset("id");

Debug.Assert(WebAddress.Port(null) == 5050 && WebAddress.Port("0") == 5050 && WebAddress.Port("8080") == 8080, "Port rule");
Debug.Assert(WebAddress.PickLanAddress([new("127.0.0.1", false, false), new("169.254.3.4", true, false), new("172.20.0.1", false, true), new("192.168.1.7", true, false)]) == "192.168.1.7", "LAN address");
Debug.Assert(WebAddress.PickLanAddress([new("127.0.0.1", false, false)]) == null, "No network");
Debug.Assert(WebAddress.AdminUrl("localhost", 5050) == "http://localhost:5050/admin", "URL");
var host = File.ReadAllText(Path.Combine(TestPaths.RepoRoot(), "src/ParentalControl.Service/Web/WebServerHost.cs"));
Debug.Assert(Regex.Matches(host, @"language = SettingsRepository\.Get\(SettingsRepository\.KeyLanguagePreset").Count >= 2, "Agent status carries the language");
Console.WriteLine("✅ Child Messages & Web Address Passed.");
```

- [ ] **Step 2: Run, expect a compile failure** (`DefaultMessages` not found).
- [ ] **Step 3: Implement** Core and the handlers.
- [ ] **Step 4: Implement the web card and sheet**, add the keys.
- [ ] **Step 5: Tests, build, JS syntax gate → PASS** (the unused-key and parity guards from 2b must pass). Manual, service in console mode at 390 px: edit a message and reload; restore default; save blank; change child language → rows change at once; stop the service → "Ubah" disabled.
- [ ] **Step 6: Commit** `feat(web): edit the child messages from the settings tab`

### Task 3: Setup rules in Core

**Files:** per the File Map.

**Interfaces (produced, namespace `ParentalControl.Core.Setup`):**
- `static bool SetupState.NeedsWizard(int restrictedUsers, bool totpEnabled, string? totpSecret)`; `static bool SetupState.NeedsWizard()` reads the repositories.
- `enum ScheduleError { None, Minutes, Time, Window }`; `record SetupSchedule(int DailyMinutes, TimeOnly Start, TimeOnly End, bool LongWeekend = false)`; `static ScheduleError SetupSchedule.TryParse(string minutes, string start, string end, bool longWeekend, out SetupSchedule schedule)` (uses `TimeInput`).
- `static SetupSchedule SetupSchedule.Preset(string id)`: `school` = 90, 15:00–20:00; `weekend` = 90, 15:00–20:00, `LongWeekend`; `holiday` = 240, 08:00–22:00. Default when nothing is chosen: 120, 08:00–22:00.
- `static void ChildSetup.Add(int userId, SetupSchedule? schedule)`: marks restricted. A non-null schedule writes the base limit, and with `LongWeekend` also Saturday and Sunday = 240, 08:00–22:00. A null schedule keeps what exists, and writes the default only if there is no limit.
- `static void ChildSetup.Remove(int userId)`: deletes the limit and day schedules, unmarks (as `RemoveLimits` did; exceptions stay).
- `record WindowsAccount(string Sid, string Username, bool IsAdmin)`; `static void UserSync.Apply(IEnumerable<WindowsAccount> accounts)`: the body of `DashboardViewModel.RefreshUsers` (upsert standard users keeping the flag; `DeleteBySid` for administrators).
- `static bool TotpSetup.TryEnable(string secret, string code)` (stores secret and `totp_enabled=true` only if `VerifyCode` passes); `static void TotpSetup.Disable()` (keeps the secret).
- `static bool TelegramSetup.TryParseChat(string getUpdatesJson, out string id, out string name)` (last update with a `message.from`; name = username else first name; bad JSON → false); `static string? TelegramSetup.TestInputError(string token, string chatId)` → null or `admin.telegram.need_both` / `admin.telegram.numeric`; `static void TelegramSetup.Save(string token, string chatId)` (trimmed).

- [ ] **Step 1: Write the failing tests** in `SetupChecks.cs`:

```csharp
Debug.Assert(SetupState.NeedsWizard(0, true, "ABC") && SetupState.NeedsWizard(1, false, "ABC") && SetupState.NeedsWizard(1, true, " ") && !SetupState.NeedsWizard(1, true, "ABC"), "First run rule");
Debug.Assert(SetupSchedule.TryParse("120", "0800", "17:00", false, out var ok) == ScheduleError.None && ok.End == new TimeOnly(17, 0), "Parses");
Debug.Assert(SetupSchedule.TryParse("0", "0800", "1700", false, out _) == ScheduleError.Minutes && SetupSchedule.TryParse("", "0800", "1700", false, out _) == ScheduleError.Minutes, "Minutes");
Debug.Assert(SetupSchedule.TryParse("60", "25:00", "1700", false, out _) == ScheduleError.Time && SetupSchedule.TryParse("60", "1700", "1700", false, out _) == ScheduleError.Window, "Times");

var kid = UserRepository.Upsert("S-1-5-21-2c-1", "SetupKid", false);
ChildSetup.Add(kid.Id, null);
Debug.Assert(UserRepository.GetById(kid.Id)!.IsRestricted && LimitRepository.GetByUserId(kid.Id)!.DailyMinutes == 120, "Default limit for a new child");
ChildSetup.Add(kid.Id, SetupSchedule.Preset("weekend"));
Debug.Assert(LimitRepository.GetByUserId(kid.Id)!.DailyMinutes == 90 && ScheduleRepository.GetWeeklySchedule(kid.Id).Count() == 2, "Longer weekends");
ChildSetup.Add(kid.Id, null);
Debug.Assert(LimitRepository.GetByUserId(kid.Id)!.DailyMinutes == 90 && ScheduleRepository.GetWeeklySchedule(kid.Id).Count() == 2, "Re-running setup keeps the schedule");
UserSync.Apply([new WindowsAccount(kid.Sid, "SetupKidRenamed", false)]);
Debug.Assert(UserRepository.GetBySid(kid.Sid) is { IsRestricted: true, Username: "SetupKidRenamed" }, "Sync keeps the flag");
ChildSetup.Remove(kid.Id);
Debug.Assert(!UserRepository.GetById(kid.Id)!.IsRestricted && LimitRepository.GetByUserId(kid.Id) == null && !ScheduleRepository.GetWeeklySchedule(kid.Id).Any(), "Unmark");
UserSync.Apply([new WindowsAccount(kid.Sid, "SetupKidRenamed", true)]);
Debug.Assert(UserRepository.GetBySid(kid.Sid) == null, "A promoted account is removed");

SettingsRepository.Set(SettingsRepository.KeyTotpSecret, "OLDSECRET");
SettingsRepository.Set(SettingsRepository.KeyTotpEnabled, "false");
Debug.Assert(!TotpSetup.TryEnable(TotpService.GenerateSecret(), "12345") && SettingsRepository.Get(SettingsRepository.KeyTotpSecret) == "OLDSECRET"
    && SettingsRepository.Get(SettingsRepository.KeyTotpEnabled) == "false", "Wrong code changes nothing");

Debug.Assert(TelegramSetup.TryParseChat("""{"result":[{"message":{"from":{"id":5,"first_name":"A"}}},{"edited_message":{}}]}""", out var chatId, out var chatName) && chatId == "5" && chatName == "A", "Chat found");
Debug.Assert(!TelegramSetup.TryParseChat("""{"result":[]}""", out _, out _) && !TelegramSetup.TryParseChat("nope", out _, out _), "No chat");
Debug.Assert(TelegramSetup.TestInputError("t", "") == "admin.telegram.need_both" && TelegramSetup.TestInputError("t", "@me") == "admin.telegram.numeric" && TelegramSetup.TestInputError("t", "-100") == null, "Test input");
Console.WriteLine("✅ Setup Rules Passed.");
```

- [ ] **Step 2: Run, expect a compile failure.**
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Tests and build → PASS.**
- [ ] **Step 5: Commit** `feat(core): setup wizard rules`

### Task 4: Agent widget, tray and language

**Skills:** `emil-design-eng` (toast and state motion).

**Files:** per the File Map.

**Interfaces:**
- Consumes: Task 1 helpers and dictionaries; `language` from `/api/agent/status` (Task 2; treat a missing field as unchanged so this task can be built before the merge).
- Produces: `AgentStatusResponse` gains `string? language = null`; `WidgetWindow.SetCollapsedState(bool)` becomes public (UiSmoke uses it).

**Decisions:** Layout, sizes, timers, thresholds, drag, fullscreen docking and tray actions stay as they are. Only these change:
- `Program.Main`: `ThemeManager.Init(app)`, `L.Load(app, UiPreferences.Load().Language)` before the controller; `ThemeManager.Shutdown()` on exit.
- A new `language` from the service → `L.Load`, save it in `UiPreferences`, rebuild the tray menu. Code-set texts are refreshed on the next tick.
- Colours, all via `SetResourceReference`:

| State | Fill | Border | Countdown |
|---|---|---|---|
| Normal (> 900 s) | `--surface` | `--line` | `--info` |
| Almost out (≤ 900 s) | `--warning-bg` | `--warning` | `--warning` |
| Locked | `--surface` | `--line` | `--warning` |

  The old red stage at ≤ 300 s uses the same warning colours. The ≤ 60 s pulse stays and starts only when `Motion.Enabled`.
- The countdown box is `--bg` with `--line`; muted labels sit on `--bg` or `--surface` only (inside the warning fill use `--fg`). "Minta tambahan waktu" is `Btn.Primary`. Decline toast: `--danger-bg`, `--danger` border and title, `--fg` text.
- Countdown font: Segoe UI with `Typography.NumeralAlignment="Tabular"`. Emoji icons become inline `Path` icons.
- Keys: all `agent.widget.*` and `agent.tray.*`. Tray tooltip stays cut to 63 characters. The server's `curfew` string is shown as sent; the fallback is `agent.widget.window_unknown`.

- [ ] **Step 1: Implement.**
- [ ] **Step 2: Add smoke cases** in `WidgetCases.cs`: normal (3600 s), almost out (298 s), locked, mini, decline toast with a 200-character reason.
- [ ] **Step 3: Tests, build, UI gate → PASS.** Check the PNGs: no clipped text in EN, mini pill readable in both themes.
- [ ] **Step 4: Commit** `feat(agent): restyle the widget and follow theme and language`

Manual (user): items A1–A6 below.

### Task 5: Prompt dialog and widget settings window

**Files:** per the File Map.

**Interfaces:**
- Consumes: Task 1 styles, `L`, `ThemeManager`.

**Decisions:** Same controls, same responses (`YES`, `NO` + reason, `TIMEOUT`), same monitor placement and sound.
- Prompt: `Card` with `--surface`, `--line`, `--shadow-elevated`; countdown badge `--raised` with `--fg-strong`; message `--fg-strong` 18 px, `TextWrapping="Wrap"`, in a `ScrollViewer` with `MaxHeight="240"`; Yes = `Btn.Primary`, No = `Btn.Secondary`; reason chips wrap; "Send reason" = `Btn.Primary`. Urgent: `--danger` border and title. Remove the hard-coded colours in `ConfigureUrgencyStyle` and the emoji. The blank-reason text is `agent.prompt.no_reason`.
- Settings window: add one "Tema" `ComboBox` (system/light/dark, selected from `ThemeManager.Mode`), applied with `ThemeManager.SetMode` on Save only. This is the agent's manual theme switch. `SizeToContent="Height"` replaces the fixed height. Call `ThemeManager.Attach(this)`.

- [ ] **Step 1: Implement.**
- [ ] **Step 2: Add smoke cases** in `DialogCases.cs`: prompt normal, prompt urgent with 12 options and a 400-character message, reason panel open (set its visibility), settings window.
- [ ] **Step 3: Tests, build, UI gate → PASS.**
- [ ] **Step 4: Commit** `feat(agent): restyle the prompt and widget settings dialogs`

Manual (user): items A7–A9.

### Task 6: WPF shell and status page

**Skills:** `ui-ux-pro-max`.

**Files:**
- Rewrite: `App.xaml(.cs)`, `MainWindow.xaml(.cs)`, `ViewModels/MainViewModel.cs`
- Create: `Views/StatusView.xaml(.cs)`, `ViewModels/StatusViewModel.cs`, `Views/TotpSection.xaml(.cs)`, `ViewModels/TotpViewModel.cs`, `Views/TelegramSection.xaml(.cs)`, `ViewModels/TelegramViewModel.cs`, `Views/WizardView.xaml(.cs)` and `ViewModels/WizardViewModel.cs` (stubs), `Services/ServiceMonitor.cs`
- Delete: `Views/{Dashboard,UserDetail,Settings}View.xaml(.cs)`, `ViewModels/{Dashboard,UserDetail,Settings}ViewModel.cs`, `ViewModels/UserRow.cs`, `Helpers/DataGridScrollHelper.cs`
- Modify: `ParentalControl.Admin.csproj` (drop `MaterialDesignThemes`), `UiSmoke/AdminCases.cs`

**Interfaces:**
- Consumes: Task 1 helpers; Task 2 `WebAddress`; Task 3 `SetupState`, `UserSync`, `TotpSetup`, `TelegramSetup`.
- Produces (used by Task 7):
  - `TotpSection` (DataContext `TotpViewModel { bool IsEnabled; event Action? Enabled; }`) and `TelegramSection` (`TelegramViewModel { void Save(); }`).
  - `static void MainViewModel.OpenWeb()`: `Process.Start("explorer.exe", WebAddress.AdminUrl("localhost", port))`, so the browser is not elevated.
  - `WizardViewModel(Action finished)`.
  - `class WebAccessViewModel { string Url; BitmapSource Qr; bool HasNetwork; ICommand Copy; }` in `StatusViewModel.cs` (the wizard's last step reuses it).

**Decisions (board `WpfSetup`):**
- Window 960 × 640, `MinWidth` 800, `MinHeight` 560. A `Grid` named `ThemeRoot`: 240 px sidebar on `--surface`, content on `--bg` inside a `ScrollViewer`. Sidebar: step list (wizard) or app name (status), theme chips, service card.
- `App.OnStartup`: initialise the DB, `ThemeManager.Init`, `L.Load` from `language_preset` (default `id`), then `UserSync.Apply(UserDiscovery.GetAllLocalUsers())` in try/catch (error → `admin.children.load_failed`). `MainViewModel` shows the wizard when `SetupState.NeedsWizard()`, else the status page. The language MessageBox is gone.
- `ServiceMonitor`: the current two-step check (ServiceController, then process), every 5 s; states running / console / stopped with `--success` / `--success` / `--danger` dots **plus** the text. Stopped shows `admin.service.stopped_hint`.
- Status page cards in order: web address (URL as selectable read-only text, Copy, QR 180 px of `AdminUrl(PickLanAddress(Detect()) ?? "localhost")`, `admin.status.no_network` when none), "Open web dashboard" (`Btn.Primary`), version, `TotpSection`, `TelegramSection`, `admin.status.settings_on_web`, "Run setup again" (`Btn.Ghost`). Address and QR refresh with the service timer when the address changes.
- `TotpSection`: enabled → "On", QR and key of the stored secret with Copy, "New key", "Turn off" (confirm). Disabled → warning text, a pending secret (the stored one if present, else new) with QR, a 6-digit box and "Turn on" → `TotpSetup.TryEnable`. "New key" shows a pending secret with the same code box; the old key stays active until the code passes. Cancel returns.
- `TelegramSection`: token, chat ID, Detect ID, Test, Save, guide, one status line. HTTP calls moved from `SettingsViewModel` (10 s timeout), the test message from `admin.telegram.test_message`; buttons disabled while one runs. Never put the token in the status line (strip it from exception text).
- Clipboard writes are wrapped in try/catch.
- Confirmations use `MessageBox` with localised text.

- [ ] **Step 1: Implement** the shell, status page and the two sections; delete the old files and the package.
- [ ] **Step 2: Update `AdminCases.cs`:** status page with TOTP on and off, with a running and a stopped service state.
- [ ] **Step 3: Tests, build, UI gate → PASS.** `grep -rn MaterialDesign src` → nothing.
- [ ] **Step 4: Commit** `feat(wpf): replace the admin app with a status page`

Manual (user): items W6–W10.

### Task 7: First-run wizard

**Skills:** `ui-ux-pro-max`, `emil-design-eng` (step change: 160 ms opacity only).

**Files:** implement `Views/WizardView.xaml(.cs)`, `ViewModels/WizardViewModel.cs`; modify `UiSmoke/AdminCases.cs`.

**Interfaces:**
- Consumes: Task 3 rules, Task 6 sections and `WebAccessViewModel`.
- Produces: `WizardViewModel.StepIndex` (0–3, settable, for UiSmoke).

**Decisions:**
- Footer as in the mockup: "Open web dashboard" left, Back and Next (`Btn.Primary`) right. The last step has "Finish" → status page.
- **Step 1, children:** a check row per standard account, pre-checked if already restricted; administrators as disabled rows with the note; Reload; empty state. The language choice (`admin.language.*`) shows only when `language_preset` is blank, preselects `id`, and calls `ApplyLanguagePreset` + `L.Load` on selection (on Next if untouched). Next needs at least one child.
- **Step 2, base schedule:** one page per checked child (Next and Back walk through them; the title names the child). Minutes, from, until, three preset chips. A child that already has a limit starts with "Keep the current schedule" checked and the fields disabled. Errors show under the fields and block Next.
- **Nothing is written before leaving step 2.** Then: confirm `admin.children.unmark_body` for each previously restricted account now unchecked (cancel → back to step 1, nothing written), call `ChildSetup.Remove` for them and `ChildSetup.Add` for each checked child (`null` when keeping).
- **Step 3:** `TelegramSection` (optional; Next calls `Save()` when both fields are filled) and `TotpSection`. Next is disabled until TOTP is enabled.
- **Step 4:** `admin.done.*`, web address and QR, "Open web dashboard".

- [ ] **Step 1: Implement.**
- [ ] **Step 2: Add smoke cases** for each step, including step 1 with zero accounts and step 2 with a 40-character username.
- [ ] **Step 3: Tests, build, UI gate → PASS.**
- [ ] **Step 4: Commit** `feat(wpf): first-run setup wizard`

Manual (user): items W1–W5.

### Task 8: Guards, docs and sign-off

**Files:** `Phase2c/GuardChecks.cs`, `README.md`, anything a guard flags.

- [ ] **Step 1: Write the guards** in `GuardChecks.cs`:

```csharp
var src = Path.Combine(TestPaths.RepoRoot(), "src");
var files = new[] { "ParentalControl.Admin", "ParentalControl.Agent", "Shared" }
    .SelectMany(d => Directory.EnumerateFiles(Path.Combine(src, d), "*.*", SearchOption.AllDirectories))
    .Where(p => (p.EndsWith(".xaml") || p.EndsWith(".cs")) && !Regex.IsMatch(p, @"[\\/](obj|bin)[\\/]"))
    .Where(p => !Regex.IsMatch(Path.GetFileName(p), @"^(Tokens|Strings)\.")).ToList();
foreach (var f in files)
{
    var text = File.ReadAllText(f);
    Debug.Assert(!Regex.IsMatch(text, @"""#[0-9a-fA-F]{6,8}""|\bBrushes\.|Color\.From(A?)rgb|MaterialDesign|BlurEffect|GradientBrush"), $"Hard-coded colour or banned effect: {f}");
    if (f.EndsWith(".xaml"))
        Debug.Assert(!Regex.IsMatch(text, @"\s(Text|Content|Title|ToolTip|Header)=""[^""{]*[A-Za-z]{3,}[^""]*"""), $"Literal user text: {f}");
}

// Muted text never on the raised surface: not on one element, not in one style, not on a descendant
foreach (var f in files.Where(p => p.EndsWith(".xaml")))
{
    var doc = XDocument.Load(f);
    bool Uses(XElement e, string property, string token) =>
        e.Attributes().Any(a => a.Name.LocalName.EndsWith(property) && a.Value.Contains($"DynamicResource {token}}}"))
        || (e.Name.LocalName == "Setter" && (string?)e.Attribute("Property") == property && ((string?)e.Attribute("Value"))?.Contains($"DynamicResource {token}}}") == true);
    foreach (var raised in doc.Descendants().Where(e => Uses(e, "Background", "--raised")))
    {
        var scope = raised.Name.LocalName == "Setter" ? raised.Parent! : raised;
        Debug.Assert(!scope.DescendantsAndSelf().Any(e => Uses(e, "Foreground", "--fg-muted") || ((string?)e.Attribute("Style"))?.Contains("Text.Hint") == true), $"Muted text on raised: {f}");
    }
}

XNamespace x = "http://schemas.microsoft.com/winfx/2006/xaml";
var keys = XDocument.Load(Path.Combine(src, "Shared/Strings.id.xaml")).Root!.Elements().Select(e => (string)e.Attribute(x + "Key")!).ToHashSet();
var all = string.Join("\n", files.Concat(Directory.EnumerateFiles(Path.Combine(src, "ParentalControl.Core/Setup"), "*.cs")).Select(File.ReadAllText));
var used = Regex.Matches(all, @"\b(?:admin|agent)\.[a-z_]+(?:\.[a-z_]+)*\b").Select(m => m.Value).ToHashSet();
Debug.Assert(!used.Except(keys).Any(), "Missing strings: " + string.Join(", ", used.Except(keys)));
Debug.Assert(!keys.Except(used).Any(), "Unused strings: " + string.Join(", ", keys.Except(used)));
Console.WriteLine("✅ WPF Guards Passed.");
```

- [ ] **Step 2: Run, fix what they flag** (delete unused keys from both dictionaries; keys must be written literally). A style that lets muted text land on a raised hover or pressed state must be changed even if the scan misses it.
- [ ] **Step 3: Review every smoke PNG** (all cases, both themes, both languages) with `ui-ux-pro-max`: clipping, contrast, focus visuals, muted on raised.
- [ ] **Step 4: Update `README.md`:** the desktop app is setup and status only; presets, exceptions, messages and updates are on the web; remove the "WPF Desktop Admin" management claims and the MaterialDesign/acrylic wording; note the new checks in the test section.
- [ ] **Step 5: All gates → PASS. Commit** `test(wpf): guard strings and colours, refresh the README`
- [ ] **Step 6: Hand the manual checklist to the user.** Do not tick it.

---

## Deliberate departures from the mockup and spec

- TOTP is required to finish the wizard. The spec counts a missing TOTP as "first run", and without it the child can open the web panel. Turning it on needs one correct code (new; prevents a lock-out from an unscanned key).
- The mockup's "Telegram / VPS" step is Telegram only (VPS is project 4).
- The agent gets the language from `/api/agent/status`, not from the database: it runs as a standard user.
- The widget keeps its current layout. The mockup's progress bar, "sampai 17:00" header and "Simpan game kamu" line are not added.
- The prompt keeps Yes/No with a reason step, not the mockup's always-visible reply box.
- Wizard presets reuse the web's numbers; the old WPF preset numbers are dropped.
- The theme fade in WPF is a cross-fade of the window content; the small agent windows switch at once.

## Spec gaps (not solved here)

- The lock warning, time-left warnings, limit-reached and login-denied popups are native Windows message boxes sent by the service. They cannot use the tokens; spec section 6 does not list them. Restyling them means moving them into the agent, which is a behaviour change.
- The logon banner, popup titles and the lock countdown line are hard-coded in one language and ignore `language_preset`.
- The installer adds no firewall rule, so a phone may not reach the address or QR shown on the status page.
- The web cannot add or remove a child account; only the wizard can.
- The full event log is no longer visible anywhere (web: 8 newest events).
- The agent still calls port 5050 even if `PARENTAL_CONTROL_WEB_PORT` is set.

---

## Manual checklist for the user

Build and install on a PC (or run the service in console mode after stopping the installed one). Use a test child account.

**Setup app (run as administrator)**
- [ ] W1. Fresh database: the wizard opens; choose the language; the child account is listed; administrator accounts are disabled.
- [ ] W2. Step 2: `1700` and `17:00` both work; bad time is refused; "Longer weekends" shows 240 min on Saturday and Sunday in the web schedule.
- [ ] W3. Close the app during step 1 or 2, reopen: nothing was changed.
- [ ] W4. Step 3: Detect ID and Test work with a real bot; Next stays disabled until a correct authenticator code is entered.
- [ ] W5. "Run setup again": existing schedules are kept; unchecking a child asks first.
- [ ] W6. Status page: stop the service → "stopped" within 5 s; start it → "running".
- [ ] W7. Scan the QR with a phone on the same Wi-Fi: the login page opens (if not, check Windows Firewall).
- [ ] W8. Copy and "Open web dashboard" work, and the browser does not run as administrator.
- [ ] W9. "New key", then cancel: the old code still signs in. Finish a new key: only the new code works.
- [ ] W10. Switch Windows between light and dark: the app and title bar follow; Light and Dark chips override it and survive a restart. With "Animation effects" off nothing fades or scales. Tab reaches every control.

**Child PC**
- [ ] A1. Widget in normal, almost-out (≤ 15 min), last minute (pulses) and locked states.
- [ ] A2. Mini pill; drag position is remembered; fullscreen game moves and fades it as before.
- [ ] A3. Change the child language on the web: widget and tray menu change within about 10 s.
- [ ] A4. Change the Windows theme while the widget is in the almost-out state: colours change, the state stays.
- [ ] A5. Decline a request: the toast shows the reason.
- [ ] A6. "Animation effects" off: no pulse.
- [ ] A7. Send a normal and an urgent message to two monitors; answer yes, no with a chip, and let one time out.
- [ ] A8. Widget settings: preview, save, and the theme choice survives sign-out.
- [ ] A9. Lock with a 15 s warning and let a time-left warning appear: the Windows popups still show (they are unchanged).

**Web**
- [ ] B1. Edit a child message, then trigger it (for example lock the screen): the new text appears.
