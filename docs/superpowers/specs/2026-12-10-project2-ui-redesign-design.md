# Project 2: UI redesign and theme

Date: 2026-12-10 · Roadmap: [Parental Control v2](https://claude.ai/artifact/4L39i9hG1YP3ViMg36GVD9), project 2 of 5 · Mockup: [canvas](https://claude.ai/artifact/J9n8A5d1gU1P1n8MUxLPH7)

## Intent

The web UI becomes the main control panel, usable from a phone. The WPF Admin app shrinks to a setup tool. Every screen (web admin, child portal, WPF, agent widget) shares the AnyLeap Ink & Gold palette and one set of tokens. HTML leaves the C# strings so tooling can check it.

## Goals

1. **Shared tokens**: Ink & Gold dark (AnyLeap `src/index.css`, exact values) plus a derived light variant, in `tokens.css` (web) and `Tokens.xaml` (WPF + agent) with identical values.
2. **Theme**: follows the system (browser/phone for web, Windows for WPF/agent), with a manual Terang / Gelap / Ikuti sistem toggle. Switching fades colors in 200 ms. Under `prefers-reduced-motion` there is no transform motion, only opacity.
3. **HTML out of C#**: `AdminPage.cs` (1,506 lines) and `RequestPage.cs` (953 lines) become embedded static files (HTML/CSS/vanilla JS, no Node build).
4. **Web admin redesign**, phone-first, per the mockup: 4 tabs (Beranda, Jadwal, Aktivitas, Pengaturan), with a 5th slot reserved for Chat (project 5). Child cards on Beranda. The screen view opens from a child card. The modals become a schedule editor page and bottom sheets (lock, message, decline).
5. **WPF trimmed**: first-run wizard (choose children → base schedule → connect Telegram → done), a service status page, and an "Open web dashboard" button. Daily schedule/time work moves to the web.
6. **Language**: ID/EN switch on every web page. One user-facing term: **"tambahan waktu" / "extra time"** replaces grace / bonus / extension.
7. **Agent widget and dialogs** restyled with the tokens.

## Non-goals

- Chat, passkeys, VPS, phone linking (projects 4–5). Turn-taking and new exception presets (project 3).
- Redesigning the child portal layout. `/request` is retired by the chat in project 5, so here it only moves to static files and gets the tokens and the ID/EN switch.
- Renaming code identifiers, DB columns or API fields (`BonusMinutes`, `GraceRequest`…). Only user-facing text changes.
- Telegram bot text and behaviour.
- New features. Every control in the mockup maps to an existing endpoint or setting, except the settings moved from WPF (Goal 5).

## Design

### 1. Static web assets (Service)

- `src/ParentalControl.Service/wwwroot/` holds `admin/index.html`, `admin/login.html`, `request/index.html`, `css/tokens.css`, `css/base.css`, `js/*.js` (ES modules), `i18n/id.json`, `i18n/en.json`.
- The files are embedded with `<EmbeddedResource>` and served through `ManifestEmbeddedFileProvider` (`Microsoft.Extensions.FileProviders.Embedded` 8.0.x). The service stays a single published folder with no loose files, and the installer is unchanged.
- Routes stay the same: `/admin` serves `login.html` or `index.html` based on the `pc_admin_session` cookie. A failed login redirects to `/admin?error=1` instead of re-rendering HTML. `/request` serves `request/index.html`.
- `RequestPage.Render(...)` is replaced by `GET /api/request/state?user=` returning the same data as JSON, with the same user resolution logic as today's `/request` handler. Then `RequestPage.cs` and `AdminPage.cs` are deleted.

### 2. Tokens and theme

- `tokens.css`: `:root` holds the dark values with AnyLeap names (`--ink-950…700`, `--text-strong`, `--text`, `--text-muted`, `--gold-400/600`, `--mist-300`, `--status-*`, `--ease-out`, `--shadow-elevated`). `[data-theme=light]` and `@media (prefers-color-scheme: light)` (when the toggle is on system) hold the light values: bg `#F5F3EE`, surface `#FFFFFF`, raised `#F0EDE6`, border `#DDD9CF`, text `#12141F`, muted `#5D6070`, gold text `#7A5C1E`, info `#3F5A6E`, warning `#B4501A`, danger `#A93636`. Gold `#D8B46A` stays the CTA fill with `#12141F` text in both themes.
- Rules from AnyLeap SPEC-26:
  - Gold only for primary CTAs, selected state and focus rings.
  - Remaining time and charts use mist/info. "Almost out" uses status-warning.
  - No gradients, glows or blur. Buttons press to `scale(.97)` over 160 ms. No `transition: all`. Hover effects only under `(hover: hover) and (pointer: fine)`.
- The theme choice is per device (`localStorage`, wrapped in try/catch). An inline script in `<head>` sets `data-theme` before first paint.
- `Tokens.xaml` holds the same values as `SolidColorBrush` resources, in `Tokens.Dark.xaml` and `Tokens.Light.xaml`. It is shared by Admin and Agent as a linked file (`<Page Include="..\Shared\Tokens.*.xaml" Link=...>`). The dictionary is swapped on `SystemEvents.UserPreferenceChanged`, reading `AppsUseLightTheme`.

### 3. Language

- `i18n.js` loads `id.json` / `en.json` and fills `[data-i18n]` elements. The language is chosen per device (`localStorage`), defaulting to the server's `language_preset` (exposed in the existing settings response and in `/api/request/state`).
- The WPF and the agent read `language_preset` (already in `SettingsRepository`). Their strings live in two `ResourceDictionary` files (id/en).

### 4. Web admin structure

| Tab | Contents | Existing API |
|---|---|---|
| Beranda | Time-request card (approve / give 15 / decline sheet), child cards (remaining time, −15/+15/+30/+60, lock sheet, message sheet, screen view), recent events | `dashboard`, `grant`, `resolve-request`, `lock-session`, `force-logoff`, `prompt/send`, `capture/*` |
| Jadwal | Per child: weekly list, editor page (standard, quick fill, per-day custom, exceptions), sticky save bar | `schedule`, `schedule-exception` |
| Aktivitas | Child pills, date presets, timeline, top apps | `dashboard` (range) |
| Pengaturan | Language, theme, notifications, warning intervals, daily request limit, reply presets, updates, sign out | `settings` (extended), `update/*`, `logout` |

- Desktop: the same tabs in a side menu, with child cards side by side.
- States from the mockup: PC unreachable (last data dimmed, actions disabled, retry), no children, failed action (toast + retry), loading skeleton.
- Request card, decline sheet and message sheet are self-contained modules (`js/components/`) so project 5 can reuse them inside the chat.

### 5. WPF Admin

- **First run** (no restricted users, or TOTP not set up): wizard, 4 steps.
  1. Mark children (Standard accounts → restricted).
  2. Base schedule with presets.
  3. Telegram token + Detect ID, plus TOTP QR.
  4. Done → Open web dashboard.
- **After setup**: a status page with service state, version, web URL, Open web dashboard, re-run wizard, and the TOTP/Telegram sections.
- Moved to the web: UserDetail time and schedule controls, warning intervals, request limit, notification toggles, language. The Dashboard events list goes away (the web has it). `DashboardView`/`UserDetailView` and their ViewModels are deleted once the web covers them.

### 6. Agent

Widget (normal, almost out, mini), prompt dialog and fullscreen settings use the token brushes and follow the Windows theme. Layout and behaviour are unchanged.

## Verification

- Existing self-check runner (`tests/ParentalControl.Tests/Program.cs`), extended to:
  - assert every `data-i18n` key in `wwwroot` exists in both `id.json` and `en.json`, and that the two files have the same keys;
  - parse `tokens.css` and assert WCAG contrast ≥ 4.5:1 for text/surface and CTA pairs in both themes;
  - scan `wwwroot` for `gradient`, `backdrop-filter`, `transition: all` and `transition-all`, and assert there are none;
  - assert `Tokens.Dark.xaml` / `Tokens.Light.xaml` hex values equal `tokens.css`.
- `dotnet build ParentalControl.slnx` → 0 errors. The self-check passes.
- Manual checks, with the service in console mode, on a 390 px phone and on desktop:
  - each tab in both themes and both languages;
  - every action from the old dashboard still works;
  - `break-ui` worst-case data (long names, 0 children, 10 children, 0 / 1440 minutes);
  - reduced motion;
  - the WPF wizard on a fresh DB.

## Phases (each ships on its own)

- **2a Foundation**: static file serving, tokens, theme, i18n, tests. `/admin` and `/request` move to files with their current layout and are restyled with the tokens.
- **2b Web admin**: the new structure (section 4).
- **2c WPF + agent**: `Tokens.xaml`, theme switching, wizard + status page, removal of moved views.

## Left to the builder

- Exact Indonesian/English copy (keep the existing presets' wording).
- The schedule editor's route shape (`#/jadwal/<user>` hash routing is enough).
- Which skills to apply where: `ui-ux-pro-max` and `emil-design-eng` (polish), `mobile-native` (phone web), `break-ui` (worst-case data), `dataviz` (activity chart), all from `~/.agents/skills`.
