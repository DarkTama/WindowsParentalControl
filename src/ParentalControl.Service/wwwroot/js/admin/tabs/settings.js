// Settings tab: this device's language and theme, the child's language, Telegram notifications,
// warnings and requests, updates and sign out.
//
// Device options work offline. Server options render only after the first successful GET, so a
// save can never write blank values over stored ones. Polls update switches and chips in place and
// never rebuild the form, so text typed in a field survives the 10 s refresh.
import { t, getLang } from '/assets/js/i18n.js';
import { el } from '/assets/js/components/dom.js';
import { openSheet } from '/assets/js/components/sheet.js';
import { api } from '/assets/js/admin/api.js';
import { store } from '/assets/js/admin/store.js';
import { runAction, isBusy, toast, confirmSheet, changeLanguage, skeleton } from '/assets/js/admin/ui.js';
import { getTheme, setTheme } from '/assets/js/theme.js';
import { messagesSection } from '/assets/js/admin/tabs/settings-messages.js';
import { vpsSection } from '/assets/js/admin/tabs/settings-vps.js';

const LANG_OPTIONS = [
  { value: 'id', key: 'common.lang.id' },
  { value: 'en', key: 'common.lang.en' }
];
const THEME_OPTIONS = [
  { value: 'system', key: 'common.theme.system' },
  { value: 'light', key: 'common.theme.light' },
  { value: 'dark', key: 'common.theme.dark' }
];
const TOGGLES = [
  { field: 'telegramNotifySignIn', key: 'admin.set.notify_signin' },
  { field: 'telegramNotifySignOut', key: 'admin.set.notify_signout' },
  { field: 'telegramNotifyAdminLogon', key: 'admin.set.notify_admin' }
];
const BUSY_LANG = 'set:languagePreset';
const BUSY_LIMITS = 'set:limits';

// Same rules as SettingsInput: digits only, 1 to 1440, comma separated. Stored distinct and descending.
// Returns null when invalid.
function normalizeIntervals(raw) {
  const text = String(raw ?? '').trim();
  if (!text) return '';
  const minutes = new Set();
  for (const part of text.split(',').map(p => p.trim()).filter(Boolean)) {
    if (!/^\d+$/.test(part)) return null;
    const value = Number(part);
    if (value < 1 || value > 1440) return null;
    minutes.add(value);
  }
  return [...minutes].sort((a, b) => b - a).join(',');
}

function isValidMaxRequests(raw) {
  return /^\d+$/.test(raw) && Number(raw) <= 100;
}

function isValidWrapUp(raw) {
  return /^\d+$/.test(raw) && Number(raw) >= 1 && Number(raw) <= 60;
}

// Release notes as plain lines. Headings and the changelog link are dropped; nothing is parsed as HTML.
function noteLines(text) {
  return String(text ?? '').split(/\r?\n/)
    .map(line => line.trim())
    .filter(line => line && !line.startsWith('##') && !line.startsWith('**Full Changelog**'))
    .map(line => line.replace(/\*\*/g, ''));
}

// A row of chips with aria-pressed. set(value) updates the state in place, so focus stays put.
function choices(label, options, onPick, extra = {}) {
  const buttons = options.map(option => el('button', {
    type: 'button', class: 'chip', 'data-value': option.value, ...extra,
    onClick: () => onPick(option.value)
  }, t(option.key)));
  const group = el('div', { class: 'chip-row', role: 'group', 'aria-label': label }, buttons);
  const set = value => buttons.forEach((button, i) => button.setAttribute('aria-pressed', String(options[i].value === value)));
  return { group, set };
}

// Saves fields to the service. A 400 shows the service's own message and returns false; any other
// failure throws to runAction, which shows the retry toast.
async function save(body) {
  try {
    await api('/api/admin/settings', { body });
    return true;
  } catch (e) {
    if (e?.status === 400 && e.serverMessage) {
      toast(e.serverMessage, { kind: 'error' });
      return false;
    }
    throw e;
  }
}

function deviceSection() {
  const language = choices(t('admin.set.language'), LANG_OPTIONS, lang => {
    if (lang !== getLang()) changeLanguage(lang);
  });
  language.set(getLang());

  const theme = choices(t('admin.set.theme'), THEME_OPTIONS, mode => {
    setTheme(mode);
    theme.set(mode);
  });
  theme.set(getTheme());

  return el('section', { class: 'card stack', 'aria-labelledby': 'set-device-title' },
    el('h3', { class: 'section-title', id: 'set-device-title' }, t('admin.set.language')),
    el('p', { class: 'hint' }, t('admin.set.language_hint')),
    language.group,
    el('h3', { class: 'section-title' }, t('admin.set.theme')),
    theme.group);
}

// Builds the server-side controls from store.settings. Called once; sync() follows the store.
function serverSection() {
  const first = store.settings;

  // ─ Child language
  const childLanguage = choices(t('admin.set.child_language'), LANG_OPTIONS, pickChildLanguage, { 'data-needs-pc': true });

  async function pickChildLanguage(lang) {
    if (lang === store.settings?.languagePreset || isBusy(BUSY_LANG)) return;
    const confirmed = await confirmSheet({
      title: t('admin.set.child_language_confirm_title'),
      body: t('admin.set.child_language_confirm_body', { lang: t(lang === 'en' ? 'common.lang.en' : 'common.lang.id') }),
      confirmLabel: t('admin.set.child_language_confirm'),
      danger: true,
      needsPc: true
    });
    if (!confirmed) return;
    await runAction({
      key: BUSY_LANG,
      failMessage: t('admin.settings.save_failed'),
      doneMessage: ok => (ok ? t('admin.set.saved') : null),
      run: async () => {
        if (!await save({ languagePreset: lang })) return false;
        // The old language's texts are dropped, so they cannot be edited or saved back.
        store.settings = { ...store.settings, languagePreset: lang, messages: undefined, messageDefaults: undefined };
        await store.loadSettings();
        return true;
      }
    });
  }

  const messages = messagesSection();

  // ─ Telegram notifications: each switch posts only its own field and follows the store once settled.
  const toggleRows = TOGGLES.map(item => {
    const labelId = `set-${item.field}-label`;
    const sw = el('button', {
      type: 'button', role: 'switch', class: 'switch', 'aria-labelledby': labelId,
      'aria-checked': String(Boolean(first?.[item.field])), 'data-needs-pc': true,
      onClick: () => flipToggle(item, sw)
    });
    return { item, sw, row: el('div', { class: 'setting-row' }, el('span', { class: 'setting-label', id: labelId }, t(item.key)), sw) };
  });

  async function flipToggle(item, sw) {
    const key = `set:${item.field}`;
    if (isBusy(key)) return;
    const next = !store.settings?.[item.field];
    sw.setAttribute('aria-checked', String(next));
    await runAction({
      key,
      failMessage: t('admin.settings.save_failed'),
      doneMessage: ok => (ok ? t('admin.set.saved') : null),
      run: async () => {
        if (!await save({ [item.field]: next })) return false;
        store.settings = { ...store.settings, [item.field]: next };
        return true;
      }
    });
  }

  const telegramWarning = el('div', { class: 'banner banner-warning', hidden: true }, t('admin.settings.telegram_warning'));

  // ─ Warnings and requests: one Save for the four fields.
  const intervals = el('input', {
    id: 'set-intervals', class: 'field', type: 'text', autocomplete: 'off',
    'aria-describedby': 'set-intervals-hint set-intervals-error', value: first?.alertIntervals ?? ''
  });
  const intervalsError = el('p', { class: 'field-error', id: 'set-intervals-error', hidden: true }, t('admin.set.intervals_invalid'));
  const maxRequests = el('input', {
    id: 'set-max', class: 'field', type: 'text', inputmode: 'numeric', autocomplete: 'off',
    'aria-describedby': 'set-max-hint set-max-error', value: first ? String(first.maxDailyRequests) : ''
  });
  const maxError = el('p', { class: 'field-error', id: 'set-max-error', hidden: true }, t('admin.set.max_requests_invalid'));
  const wrapUp = el('input', {
    id: 'set-wrapup', class: 'field', type: 'number', min: 1, max: 60, inputmode: 'numeric', autocomplete: 'off',
    'aria-describedby': 'set-wrapup-hint set-wrapup-error', value: String(first?.turnWrapUpMinutes ?? 10)
  });
  const wrapUpError = el('p', { class: 'field-error', id: 'set-wrapup-error', hidden: true }, t('admin.set.turn_wrapup_invalid'));
  const presets = el('textarea', {
    id: 'set-presets', class: 'field', rows: 4, value: first?.promptResponsePresets ?? ''
  });

  function limitsDirty() {
    const s = store.settings;
    if (!s) return false;
    const stored = String(s.promptResponsePresets ?? '').replace(/\r\n/g, '\n');
    return intervals.value !== String(s.alertIntervals ?? '')
      || maxRequests.value !== String(s.maxDailyRequests)
      || wrapUp.value !== String(s.turnWrapUpMinutes ?? 10)
      || presets.value.replace(/\r\n/g, '\n') !== stored;
  }

  async function saveLimits() {
    if (isBusy(BUSY_LIMITS)) return;
    const normalized = normalizeIntervals(intervals.value);
    const max = maxRequests.value.trim();
    const maxOk = isValidMaxRequests(max);
    intervalsError.hidden = normalized !== null;
    maxError.hidden = maxOk;
    const wrap = wrapUp.value.trim();
    const wrapOk = isValidWrapUp(wrap);
    wrapUpError.hidden = wrapOk;
    wrapUp.setAttribute('aria-invalid', String(!wrapOk));
    intervals.setAttribute('aria-invalid', String(normalized === null));
    maxRequests.setAttribute('aria-invalid', String(!maxOk));
    if (normalized === null) intervals.focus();
    else if (!maxOk) maxRequests.focus();
    else if (!wrapOk) wrapUp.focus();
    if (normalized === null || !maxOk || !wrapOk) return;

    const body = {
      alertIntervals: normalized, maxDailyRequests: Number(max), turnWrapUpMinutes: Number(wrap),
      promptResponsePresets: presets.value
    };
    await runAction({
      key: BUSY_LIMITS,
      failMessage: t('admin.settings.save_failed'),
      doneMessage: ok => (ok ? t('admin.set.saved') : null),
      run: async () => {
        if (!await save(body)) return false;
        store.settings = { ...store.settings, ...body };
        // Show what was stored: the intervals come back distinct and descending.
        intervals.value = normalized;
        maxRequests.value = String(body.maxDailyRequests);
        wrapUp.value = String(body.turnWrapUpMinutes);
        return true;
      }
    });
  }

  const limitsSave = el('button', { type: 'button', class: 'btn btn-primary btn-block', 'data-needs-pc': true, onClick: saveLimits }, t('common.save'));

  // ─ Updates
  const version = document.querySelector('meta[name="app-version"]')?.content ?? '';
  const updateStatus = el('p', { class: 'update-status', role: 'status' }, version);
  const checkButton = el('button', { type: 'button', class: 'btn', 'data-needs-pc': true, onClick: checkUpdates }, t('admin.set.check'));
  let checking = false;
  let applying = false;

  async function checkUpdates() {
    if (checking) return;
    checking = true;
    updateStatus.textContent = t('admin.set.checking');
    try {
      const info = await api('/api/admin/update/check', { timeoutMs: 20000 });
      if (info?.error) {
        updateStatus.textContent = version;
        toast(t('admin.update.check_failed', { error: info.error }), { kind: 'error' });
      } else if (info?.hasUpdate) {
        updateStatus.textContent = version;
        openUpdateSheet(info);
      } else {
        updateStatus.textContent = t('admin.set.up_to_date', { version: info?.currentVersion || version });
      }
    } catch (e) {
      updateStatus.textContent = version;
      toast(t('admin.update.check_failed', { error: e?.serverMessage || t('admin.offline.title') }), { kind: 'error' });
    } finally {
      checking = false;
    }
  }

  function openUpdateSheet(info) {
    const lines = noteLines(info.releaseNotes);
    let sheet = null;
    const apply = el('button', {
      type: 'button', class: 'btn btn-primary btn-block', 'data-needs-pc': true,
      onClick: () => { sheet?.close(); applyUpdate(info); }
    }, t('admin.update.apply'));
    sheet = openSheet({
      title: t('admin.update.available'),
      subtitle: t('admin.update.versions', { current: info.currentVersion || version, latest: info.latestVersion || '' }),
      content: el('div', { class: 'stack' },
        el('div', { class: 'release-notes' },
          lines.length ? lines.map(line => el('p', { class: 'release-line' }, line)) : t('admin.update.default_notes')),
        el('p', { class: 'hint' }, t('admin.update.restart_warning')),
        apply)
    });
  }

  async function applyUpdate(info) {
    if (applying) return;
    if (!info.downloadUrl) {
      toast(t('admin.update.no_url'), { kind: 'error' });
      return;
    }
    applying = true;
    toast(t('admin.update.applying'));
    try {
      const res = await api('/api/admin/update/apply', { body: { downloadUrl: info.downloadUrl }, timeoutMs: 600000 });
      if (res?.success) toast(t('admin.update.running'));
      else toast(t('admin.update.apply_failed', { error: res?.message || '' }), { kind: 'error' });
    } catch (e) {
      toast(t('admin.update.apply_failed', { error: e?.serverMessage || t('admin.offline.title') }), { kind: 'error' });
    } finally {
      applying = false;
    }
  }

  // ─ Sign out
  const signOut = el('a', { class: 'btn btn-danger settings-signout', href: '/api/admin/logout', 'data-needs-pc': true }, t('admin.set.sign_out'));

  const root = el('div', { class: 'stack' },
    el('section', { class: 'card stack', 'aria-labelledby': 'set-child-title' },
      el('h3', { class: 'section-title', id: 'set-child-title' }, t('admin.set.child_language')),
      el('p', { class: 'hint' }, t('admin.set.child_language_hint')),
      childLanguage.group),
    messages.root,
    el('section', { class: 'card stack', 'aria-labelledby': 'set-notify-title' },
      el('h3', { class: 'section-title', id: 'set-notify-title' }, t('admin.set.notifications')),
      telegramWarning,
      toggleRows.map(r => r.row)),
    el('section', { class: 'card stack', 'aria-labelledby': 'set-limits-title' },
      el('h3', { class: 'section-title', id: 'set-limits-title' }, t('admin.set.limits')),
      el('div', { class: 'settings-group' },
        el('label', { class: 'field-label', for: 'set-intervals' }, t('admin.set.intervals')),
        intervals,
        el('p', { class: 'hint', id: 'set-intervals-hint' }, t('admin.set.intervals_hint')),
        intervalsError),
      el('div', { class: 'settings-group' },
        el('label', { class: 'field-label', for: 'set-max' }, t('admin.set.max_requests')),
        maxRequests,
        el('p', { class: 'hint', id: 'set-max-hint' }, t('admin.set.max_requests_hint')),
        maxError),
      el('div', { class: 'settings-group' },
        el('label', { class: 'field-label', for: 'set-wrapup' }, t('admin.set.turn_wrapup')),
        wrapUp,
        el('p', { class: 'hint', id: 'set-wrapup-hint' }, t('admin.set.turn_wrapup_hint')),
        wrapUpError),
      el('div', { class: 'settings-group' },
        el('label', { class: 'field-label', for: 'set-presets' }, t('admin.set.presets')),
        presets),
      limitsSave),
    el('section', { class: 'card stack', 'aria-labelledby': 'set-updates-title' },
      el('h3', { class: 'section-title', id: 'set-updates-title' }, t('admin.set.updates')),
      el('div', { class: 'update-row' }, updateStatus, checkButton)),
    signOut);

  function sync() {
    const s = store.settings;
    if (!s) return;
    telegramWarning.hidden = Boolean(s.telegramConfigured);
    for (const { item, sw } of toggleRows) {
      if (!isBusy(`set:${item.field}`)) sw.setAttribute('aria-checked', String(Boolean(s[item.field])));
    }
    if (!isBusy(BUSY_LANG)) childLanguage.set(s.languagePreset);
    messages.sync();
  }

  return { root, sync, limitsDirty };
}

export function mount(root) {
  const title = el('h2', { class: 'view-title' }, t('admin.nav.settings'));
  const device = deviceSection();
  const serverSlot = el('div', { class: 'stack' }, skeleton(2));
  const vps = vpsSection();
  root.replaceChildren(title, device, serverSlot, vps.root);

  let server = null;
  const update = () => {
    if (!server && store.settings) {
      server = serverSection();
      serverSlot.replaceChildren(server.root);
    }
    server?.sync();
  };
  const unsubscribe = store.subscribe(update);
  update();

  return {
    unmount: () => { unsubscribe(); vps.unmount(); },
    // Unsaved warning and request edits are asked about before the view goes; a discard lets it go.
    canLeave: async () => {
      if (!server?.limitsDirty()) return true;
      return confirmSheet({
        title: t('admin.set.discard_title'),
        body: t('admin.set.discard_body'),
        confirmLabel: t('admin.set.discard'),
        danger: true
      });
    }
  };
}
