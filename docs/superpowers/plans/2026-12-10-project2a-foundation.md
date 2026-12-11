# Project 2a: UI Foundation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move the web admin and child portal out of C# strings into embedded static files, and give them shared Ink & Gold tokens, a system/manual theme and an ID/EN switch, with the current layout kept.

**Architecture:** `wwwroot/` in the Service project is embedded and served from `/assets` through `ManifestEmbeddedFileProvider`. The `/admin` and `/request` routes return HTML files from the same provider. `request` gets its data from a new JSON endpoint instead of server-side rendering. Three small ES modules (`theme.js`, `i18n.js`, plus one per page) carry the behaviour. The self-check runner gains file-based tests for contrast, banned CSS, i18n parity and asset links.

**Tech Stack:** .NET 8 (net8.0-windows), ASP.NET Core minimal API, `Microsoft.Extensions.FileProviders.Embedded` 8.0.x, plain HTML/CSS/ES modules (no Node build).

**Spec:** `docs/superpowers/specs/2026-12-10-project2-ui-redesign-design.md` (this plan covers phase 2a; 2b and 2c get their own plans after this one lands)

## Global Constraints

- Branch: `feat/project2a-foundation`.
- Tests: add to `tests/ParentalControl.Tests/Program.cs` (existing `Debug.Assert` runner). Run: `dotnet run --project tests/ParentalControl.Tests -c Debug`. Expect all `✅` lines and exit 0. File tests find the repo root by walking up from `AppContext.BaseDirectory` to the folder holding `ParentalControl.slnx`.
- Build: `dotnet build ParentalControl.slnx -c Debug` → 0 errors.
- Layout and behaviour of `/admin` and `/request` stay as they are. The redesign is phase 2b. Every existing action must still work.
- Token values are exactly those in Task 1. No other hex colours appear in `wwwroot` outside `tokens.css`.
- Banned in `wwwroot`: `gradient`, `backdrop-filter`, `drop-shadow`, `transition: all`, `transition-all`. Motion: press `scale(.97)` over 160 ms `var(--ease-out)`. Theme colour fade 200 ms. Under `prefers-reduced-motion: reduce`, no transforms.
- Gold (`--accent`) is used only for primary CTA fills, selected state and `:focus-visible` rings.
- User-facing term: **"tambahan waktu"** (ID) / **"extra time"** (EN). The words grace, bonus and extension never appear in `i18n/*.json`. Code identifiers and API fields keep their names.
- Storage keys: `pc.theme` (`system` | `light` | `dark`) and `pc.lang` (`id` | `en`). Every `localStorage` access is wrapped in try/catch, and the page works without storage.
- Commits end with: `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`

## Review Focus

- `--fg-muted` on `--raised` is 4.24:1 in dark, which fails. No CSS rule may combine `var(--raised)` background with `var(--fg-muted)` colour; use `--fg` there. Test in Task 1.
- Storage blocked (private window, cleared site data) → the page still renders in the system theme and the server's default language, with no console error. Manual step in Task 1 and Task 3.
- A stale or expired `pc_admin_session` cookie (service restarted, so tokens are gone) → `/admin` serves the login page, and any dashboard API 401 sends the browser to `/admin` instead of leaving a half-loaded page. Step in Task 5.
- `/request` opened by an unrestricted console user still redirects to `/admin`. An unknown `?user=` behaves as today. Step in Task 6.
- A missing translation key → `t()` falls back to `id`, then to the key itself, never to blank text. Parity test in Task 3.

---

### Task 1: Tokens, base styles and theme

**Files:**
- Create: `src/ParentalControl.Service/wwwroot/css/tokens.css`
- Create: `src/ParentalControl.Service/wwwroot/css/base.css`
- Create: `src/ParentalControl.Service/wwwroot/js/theme.js`
- Test: `tests/ParentalControl.Tests/Program.cs`

**Interfaces:**
- Produces:
  - CSS custom properties (same names in both themes): `--bg --surface --raised --line --fg-strong --fg --fg-muted --accent --on-accent --accent-text --accent-soft --info --success --success-bg --warning --warning-bg --danger --danger-bg --danger-solid --on-danger --ease-out --shadow-elevated`, plus the AnyLeap primitives `--ink-950/900/800/700 --gold-400/600 --mist-300` in `:root`.
  - `theme.js`: `export function initTheme(): void`, `export function setTheme(mode: 'system'|'light'|'dark'): void`, `export function getTheme(): 'system'|'light'|'dark'`.
  - Head snippet every page puts before its stylesheets: `<script>try{var m=localStorage.getItem('pc.theme');if(m==='light'||m==='dark')document.documentElement.dataset.theme=m}catch(e){}</script>`
  - Test helpers in `Program.cs`: `string RepoRoot()`, `Dictionary<string,string> CssVars(string css, string selector)`, `double Contrast(string hexA, string hexB)`.

Values (dark in `:root`; light in `:root[data-theme=light]`, and also in `@media (prefers-color-scheme: light) { :root:not([data-theme=dark]) {…} }`):

| var | dark | light |
|---|---|---|
| bg | #12141F | #F5F3EE |
| surface | #1B1E2E | #FFFFFF |
| raised | #2A2D40 | #F0EDE6 |
| line | #3A3D52 | #DDD9CF |
| fg-strong | #ECEAE3 | #12141F |
| fg | #C9CBD6 | #2B2E3E |
| fg-muted | #8B8FA3 | #5D6070 |
| accent | #D8B46A | #D8B46A |
| on-accent | #12141F | #12141F |
| accent-text | #D8B46A | #7A5C1E |
| accent-soft | #272519 | #F6EDD9 |
| info | #B7C9D6 | #3F5A6E |
| success / success-bg | #6DB88B / #1B2C28 | #2E7A50 / #E5F2EA |
| warning / warning-bg | #E0A858 / #2A231D | #B4501A / #FBEFE4 |
| danger / danger-bg | #E48282 / #2B1A22 | #A93636 / #F9E7E7 |
| danger-solid / on-danger | #B83D3D / #ECEAE3 | #B83D3D / #ECEAE3 |

`--ease-out: cubic-bezier(0.23, 1, 0.32, 1)`. `--shadow-elevated: 0 8px 24px rgba(0,0,0,.36)`.

- [ ] **Step 1: Write the failing tests**

```csharp
// Web tokens
var tokensCss = File.ReadAllText(Path.Combine(RepoRoot(), "src/ParentalControl.Service/wwwroot/css/tokens.css"));
var dark = CssVars(tokensCss, ":root");
var light = CssVars(tokensCss, ":root[data-theme=light]");
foreach (var (t, name) in new[] { (dark, "dark"), (light, "light") })
{
    foreach (var (fg, bg) in new[] { ("--fg-strong","--bg"), ("--fg-strong","--surface"), ("--fg","--surface"), ("--fg","--raised"),
        ("--fg-muted","--surface"), ("--fg-muted","--bg"), ("--on-accent","--accent"), ("--accent-text","--surface"),
        ("--info","--surface"), ("--success","--success-bg"), ("--warning","--warning-bg"), ("--danger","--danger-bg"), ("--on-danger","--danger-solid") })
        Debug.Assert(Contrast(t[fg], t[bg]) >= 4.5, $"{name}: {fg} on {bg} is {Contrast(t[fg], t[bg]):F2}");
}
Debug.Assert(dark["--bg"] == "#12141F" && dark["--accent"] == "#D8B46A" && light["--accent-text"] == "#7A5C1E", "Token values");
foreach (var f in Directory.EnumerateFiles(Path.Combine(RepoRoot(), "src/ParentalControl.Service/wwwroot"), "*.*", SearchOption.AllDirectories)
             .Where(p => p.EndsWith(".css") || p.EndsWith(".html") || p.EndsWith(".js")))
{
    var src = File.ReadAllText(f);
    foreach (var banned in new[] { "gradient", "backdrop-filter", "drop-shadow", "transition: all", "transition-all" })
        Debug.Assert(!src.Contains(banned, StringComparison.OrdinalIgnoreCase), $"{banned} in {f}");
    if (f.EndsWith(".css"))
        foreach (var block in src.Split('}'))
            Debug.Assert(!(block.Contains("var(--raised)") && block.Contains("var(--fg-muted)")), $"muted text on raised in {f}");
}
Console.WriteLine("✅ Web Tokens Contrast & Style Rules Passed.");
```

`CssVars` returns the `--name: value` pairs inside the first block whose selector text equals `selector`, with values uppercased and trimmed.

- [ ] **Step 2: Run, expect failure** (file not found).
- [ ] **Step 3: Implement** `tokens.css` with the table above. Implement `base.css`:
  - body uses `--bg`/`--fg` and `'Segoe UI Variable', 'Segoe UI', system-ui, sans-serif`;
  - button press, `:focus-visible` ring in `--accent`, hover gated by `(hover: hover) and (pointer: fine)`;
  - `transition: background-color 200ms, color 200ms, border-color 200ms` on themed surfaces;
  - a reduced-motion block.

  Then implement `theme.js`: `setTheme` stores `pc.theme` and sets or removes `data-theme`.
- [ ] **Step 4: Run tests, expect PASS.**
- [ ] **Step 5: Commit** `feat(web): add Ink & Gold tokens, base styles and theme switch`

### Task 2: Serve embedded static files

**Files:**
- Modify: `src/ParentalControl.Service/ParentalControl.Service.csproj`
- Create: `src/ParentalControl.Service/Web/WebAssets.cs`
- Modify: `src/ParentalControl.Service/Web/WebServerHost.cs` (app setup, before the first `MapGet`)
- Test: `tests/ParentalControl.Tests/Program.cs`

**Interfaces:**
- Consumes: Task 1's files.
- Produces: `WebAssets.Provider : IFileProvider`, and `WebAssets.Html(string relativePath) : IResult` (`text/html; charset=utf-8`, `Cache-Control: no-cache`). Static files are served under `/assets/<path>` (for example `/assets/css/tokens.css`).

- [ ] **Step 1: Write the failing test.** Every `/assets/...` reference in `wwwroot/**/*.html` and `*.js` (regex `/assets/[A-Za-z0-9_./-]+`) must exist as a file under `wwwroot`. Also add a minimal `wwwroot/_check.html` that links `/assets/css/tokens.css`, `/assets/css/base.css` and `/assets/js/theme.js`, so there is something to check (Task 4 deletes it).

```csharp
var www = Path.Combine(RepoRoot(), "src/ParentalControl.Service/wwwroot");
var refs = Directory.EnumerateFiles(www, "*.*", SearchOption.AllDirectories).Where(p => p.EndsWith(".html") || p.EndsWith(".js"))
    .SelectMany(p => Regex.Matches(File.ReadAllText(p), @"/assets/[A-Za-z0-9_./-]+").Select(m => (p, m.Value))).ToList();
Debug.Assert(refs.Count > 0, "Expected asset references");
foreach (var (p, r) in refs) Debug.Assert(File.Exists(Path.Combine(www, r["/assets/".Length..])), $"Missing {r} referenced in {p}");
var csproj = File.ReadAllText(Path.Combine(RepoRoot(), "src/ParentalControl.Service/ParentalControl.Service.csproj"));
Debug.Assert(csproj.Contains("GenerateEmbeddedFilesManifest") && csproj.Contains("wwwroot\\**"), "wwwroot must be embedded");
Console.WriteLine("✅ Web Asset References Passed.");
```

- [ ] **Step 2: Run, expect failure** (csproj assert).
- [ ] **Step 3: Implement.**
  - csproj: `<GenerateEmbeddedFilesManifest>true</GenerateEmbeddedFilesManifest>`, `<EmbeddedResource Include="wwwroot\**" />`, `<Content Remove="wwwroot\**" />`, plus a package reference to `Microsoft.Extensions.FileProviders.Embedded` 8.0.x (the newest 8.0 patch on nuget).
  - `WebAssets.Provider = new ManifestEmbeddedFileProvider(typeof(WebAssets).Assembly, "wwwroot")`.
  - In `WebServerHost`: `app.UseStaticFiles(new StaticFileOptions { FileProvider = WebAssets.Provider, RequestPath = "/assets" })`.
- [ ] **Step 4: Run tests and build, expect PASS / 0 errors.** Manual: run the service in console mode, then `curl -I http://localhost:5050/assets/css/tokens.css` → `200`, `Content-Type: text/css`. `/api/admin/dashboard` without a cookie → still `401`.
- [ ] **Step 5: Commit** `feat(web): serve embedded wwwroot under /assets`

### Task 3: ID/EN switch

**Files:**
- Create: `src/ParentalControl.Service/wwwroot/js/i18n.js`
- Create: `src/ParentalControl.Service/wwwroot/i18n/id.json`, `src/ParentalControl.Service/wwwroot/i18n/en.json`
- Modify: `src/ParentalControl.Service/Web/WebServerHost.cs` (`GET /api/admin/settings`, ~line 1555)
- Test: `tests/ParentalControl.Tests/Program.cs`

**Interfaces:**
- Produces:
  - `i18n.js`: `export async function initI18n(serverDefault: 'id'|'en'): Promise<void>`, `export function t(key: string, vars?: Record<string, string|number>): string` (`{name}` placeholders), `export async function setLang(lang: 'id'|'en'): Promise<void>`, `export function applyI18n(root?: ParentNode): void`. `applyI18n` fills `[data-i18n]` (textContent), `[data-i18n-placeholder]`, `[data-i18n-aria]` (aria-label) and `[data-i18n-title]`, and sets `<html lang>`.
  - Keys are flat and dotted: `common.*`, `login.*`, `admin.*`, `request.*`. JSON files are loaded from `/assets/i18n/<lang>.json`.
  - `GET /api/admin/settings` response gains `languagePreset: "id"|"en"` (from `SettingsRepository.KeyLanguagePreset`, default `"id"`).

- [ ] **Step 1: Write the failing tests**

```csharp
var idKeys = JsonDocument.Parse(File.ReadAllText(Path.Combine(www, "i18n/id.json"))).RootElement.EnumerateObject().ToDictionary(p => p.Name, p => p.Value.GetString()!);
var enKeys = JsonDocument.Parse(File.ReadAllText(Path.Combine(www, "i18n/en.json"))).RootElement.EnumerateObject().ToDictionary(p => p.Name, p => p.Value.GetString()!);
Debug.Assert(idKeys.Keys.OrderBy(k => k).SequenceEqual(enKeys.Keys.OrderBy(k => k)), "id.json and en.json must have the same keys");
var used = Directory.EnumerateFiles(www, "*.*", SearchOption.AllDirectories).Where(p => p.EndsWith(".html") || p.EndsWith(".js"))
    .SelectMany(p => Regex.Matches(File.ReadAllText(p), @"data-i18n(?:-placeholder|-aria|-title)?=""([a-z0-9_.]+)""|\bt\('([a-z0-9_.]+)'").Select(m => m.Groups[1].Success ? m.Groups[1].Value : m.Groups[2].Value));
foreach (var k in used) Debug.Assert(idKeys.ContainsKey(k), $"Missing i18n key {k}");
foreach (var v in idKeys.Values.Concat(enKeys.Values)) Debug.Assert(!Regex.IsMatch(v, @"\b(grace|bonus|extension)\b", RegexOptions.IgnoreCase), $"Old term in: {v}");
Console.WriteLine("✅ I18n Parity & Terminology Passed.");
```

Seed both files with `common.theme.system/light/dark`, `common.lang.id/en`, `common.retry`, `common.cancel`, `common.save` so the test has data.

- [ ] **Step 2: Run, expect failure** (files missing).
- [ ] **Step 3: Implement.**
  - `i18n.js`: the language is `pc.lang`, falling back to `serverDefault`. Load the JSON; `t()` falls back to the `id` dictionary, then to the key.
  - Add `languagePreset` to the settings response.
- [ ] **Step 4: Run tests and build, expect PASS.** Manual: in a private window with storage blocked, `initI18n('en')` renders English and there are no console errors.
- [ ] **Step 5: Commit** `feat(web): add ID/EN dictionary and language switch`

### Task 4: Login page as a static file

**Files:**
- Create: `src/ParentalControl.Service/wwwroot/admin/login.html`, `src/ParentalControl.Service/wwwroot/js/login.js`
- Modify: `src/ParentalControl.Service/Web/WebServerHost.cs:755-805` (`/admin`, `/api/admin/login`)
- Modify: `src/ParentalControl.Service/Web/Pages/AdminPage.cs` (delete `RenderLogin`)
- Modify: `src/ParentalControl.Service/wwwroot/i18n/*.json` (`login.*`)
- Delete: `src/ParentalControl.Service/wwwroot/_check.html`

**Interfaces:**
- Consumes: Tasks 1–3 (`initTheme`, `initI18n`, `t`, `WebAssets.Html`).
- Produces: `/admin` without a valid cookie → `WebAssets.Html("admin/login.html")`. A failed `POST /api/admin/login` → `Results.Redirect("/admin?error=1")`. The form posts field `code` as today.

- [ ] **Step 1: Implement** `login.html`:
  - same fields and copy as the old `RenderLogin`, styled with tokens;
  - 6-digit `inputmode="numeric" autocomplete="one-time-code"` input;
  - the error message shown when `?error=1` is present;
  - theme and language toggles.

  `login.js` boots theme and i18n (server default `id`; the login page has no settings access). Switch the routes, delete `RenderLogin` and `_check.html`.
- [ ] **Step 2: Run tests and build, expect PASS.** Manual:
  - wrong code → login page with the error message;
  - right code → dashboard;
  - after a service restart, the old cookie → login page.
- [ ] **Step 3: Commit** `feat(web): serve the admin login page from wwwroot`

### Task 5: Admin dashboard as static files

**Files:**
- Create: `src/ParentalControl.Service/wwwroot/admin/index.html`, `src/ParentalControl.Service/wwwroot/css/admin.css`, `src/ParentalControl.Service/wwwroot/js/admin.js`
- Modify: `src/ParentalControl.Service/Web/WebServerHost.cs` (`/admin` with a valid cookie → `WebAssets.Html("admin/index.html")`)
- Delete: `src/ParentalControl.Service/Web/Pages/AdminPage.cs`
- Modify: `src/ParentalControl.Service/wwwroot/i18n/*.json` (`admin.*`)

**Interfaces:**
- Consumes: Tasks 1–4. Uses every existing `/api/admin/*` endpoint unchanged.
- Produces: `admin.js` exports nothing. Phase 2b replaces it. It has one helper, `async function api(path, options?) : Promise<any>`, that redirects to `/admin` on 401 and throws on other errors.

- [ ] **Step 1: Move** the markup, `<style>` and `<script>` of `AdminPage.RenderDashboard` into the three files, unchanged in structure.
  - Replace every hard-coded colour with token vars.
  - Replace every visible string with `data-i18n` or `t()`, in ID and EN. Grace/bonus/extension wording becomes "tambahan waktu" / "extra time".
  - Add the theme (Sistem/Terang/Gelap) and language controls to the header.
  - Route every `fetch` through `api()`.
- [ ] **Step 2: Delete** `AdminPage.cs`. Run `grep -rn "AdminPage" src` → no matches. Build → 0 errors. Tests → PASS (asset, i18n and banned-pattern checks now cover the real pages).
- [ ] **Step 3: Manual click-through** on a 390 px viewport and on desktop, in both themes and both languages:
  - add and take time;
  - approve and decline a request with a reason;
  - lock with a 15 s delay, and force logoff;
  - send a message;
  - capture, watch mode, send capture to Telegram;
  - edit the schedule, add and delete an exception, apply the presets;
  - activity date presets;
  - notification settings;
  - update check.

  Stop the service with the page open → the next API call shows an error and no blank page. Restart the service → the next call redirects to login.
- [ ] **Step 4: Commit** `refactor(web): move the admin dashboard into wwwroot`

### Task 6: Child portal from a JSON endpoint

**Files:**
- Create: `src/ParentalControl.Service/Web/RequestState.cs`
- Create: `src/ParentalControl.Service/wwwroot/request/index.html`, `src/ParentalControl.Service/wwwroot/css/request.css`, `src/ParentalControl.Service/wwwroot/js/request.js`
- Modify: `src/ParentalControl.Service/Web/WebServerHost.cs:169-343` (`/request`)
- Delete: `src/ParentalControl.Service/Web/Pages/RequestPage.cs`
- Modify: `src/ParentalControl.Service/wwwroot/i18n/*.json` (`request.*`)

**Interfaces:**
- Consumes: Tasks 1–3.
- Produces:
  - `record RequestStateDto(string Username, int RemainingMinutes, int RemainingSeconds, string Curfew, bool IsOffline, int RequestsSubmittedToday, int MaxDailyRequests, bool HasPendingRequest, string? LatestStatus, string? LatestDeclineReason, DateTime? LatestResolvedAt, IReadOnlyList<ScheduleDayView> Days, string LanguagePreset)`, plus any other parameter `RequestPage.Render` takes today, under the same name. The `ScheduleDayView` record moves unchanged from `RequestPage` into `RequestState.cs`.
  - `static (User? User, IResult? Redirect) ResolveRequestUser(HttpContext ctx)` holds the current `/request` user-resolution logic (query `?user=`, then the console user, with the redirect to `/admin` for an unrestricted user).
  - `GET /request` → the redirect if one applies, else `WebAssets.Html("request/index.html")`.
  - `GET /api/request/state?user=` → `RequestStateDto` JSON (camelCase), or `{ redirect: "/admin" }`.

- [ ] **Step 1: Implement.**
  - Extract `ResolveRequestUser` and build `RequestStateDto` from the same values the handler computes now.
  - `request.js` renders the current portal (countdown, day strip with ★/• marks, the two request forms, status, request quota) from the DTO.
  - `POST /api/request` is unchanged. Refresh the state after submitting.
  - Delete `RequestPage.cs`.
- [ ] **Step 2: Build and tests → PASS.** `grep -rn "RequestPage" src` → no matches.
- [ ] **Step 3: Manual:**
  - restricted console user → their own portal;
  - unrestricted console user → redirect to `/admin`;
  - `?user=<restricted>` → that child's portal;
  - `?user=unknown` → same behaviour as before;
  - offline state;
  - pending request → form disabled;
  - daily limit reached → message;
  - countdown ticks;
  - both themes and languages.
- [ ] **Step 4: Commit** `refactor(web): serve the child portal from wwwroot with a JSON state endpoint`
