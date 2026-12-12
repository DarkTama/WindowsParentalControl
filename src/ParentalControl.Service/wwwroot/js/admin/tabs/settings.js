// Settings tab: this device's language and theme, the child's language, Telegram notifications,
// warnings and requests, updates and sign out.
//
// Device options work offline. Server options render only after the first successful GET, so a
// save can never write blank values over stored ones. Polls update switches and chips in place and
// never rebuild the form, so text typed in a field survives the 10 s refresh.
import { t, getLang, setAdminName } from '/assets/js/i18n.js';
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
const BUSY_NAME = 'set:adminName';
const BUSY_LANG = 'set:languagePreset';
const BUSY_LIMITS = 'set:limits';
const BUSY_LINK = 'set:link';
const BUSY_VPS_ALERT = 'set:vpsAlert';
const LINK_MODES = [
  { value: 'required', key: 'admin.settings.link.mode_required' },
  { value: 'remind', key: 'admin.settings.link.mode_remind' },
  { value: 'off', key: 'admin.settings.link.mode_off' }
];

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

  // ─ The admin's own name: the child sees it instead of "parent"; chat shows it with an Admin badge.
  const adminNameInput = el('input', {
    id: 'set-admin-name', class: 'field', type: 'text', maxlength: 40, autocomplete: 'name',
    value: String(first?.adminName ?? '')
  });
  const adminNameError = el('p', { class: 'field-error', hidden: true }, t('admin.set.admin_name_invalid'));
  async function saveAdminName() {
    if (isBusy(BUSY_NAME)) return;
    const name = adminNameInput.value.trim();
    const valid = name.length >= 1 && [...name].length <= 40 && ![...name].some((c) => c.charCodeAt(0) < 32 || (c.charCodeAt(0) > 126 && c.charCodeAt(0) < 160));
    adminNameError.hidden = valid;
    if (!valid) return;
    await runAction({
      key: BUSY_NAME,
      failMessage: t('admin.settings.save_failed'),
      doneMessage: ok => (ok ? t('admin.set.saved') : null),
      run: async () => {
        if (!await save({ adminName: name })) return false;
        store.settings = { ...store.settings, adminName: name };
        adminNameInput.value = name;
        setAdminName(name);
        return true;
      }
    });
  }
  const adminNameSave = el('button', { type: 'button', class: 'btn btn-primary btn-block', 'data-needs-pc': true, onClick: saveAdminName }, t('common.save'));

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

  // ─ Hubungkan HP (per-child link mode, grace/free/cover minutes, chat & day-off template)
  const linkChildren = Array.isArray(first?.linkChildren) ? first.linkChildren : [];
  const linkRows = linkChildren.map(child => {
    const modeChoices = choices(child.username, LINK_MODES, async mode => {
      const key = `set:linkMode:${child.sid}`;
      if (isBusy(key) || store.settings?.linkModes?.[child.sid] === mode) return;
      modeChoices.set(mode);
      await runAction({
        key,
        failMessage: t('admin.settings.save_failed'),
        doneMessage: ok => (ok ? t('admin.set.saved') : null),
        run: async () => {
          if (!await save({ linkModes: { [child.sid]: mode } })) return false;
          store.settings = {
            ...store.settings,
            linkModes: { ...(store.settings?.linkModes ?? {}), [child.sid]: mode }
          };
          return true;
        }
      });
    }, { 'data-needs-pc': true });
    modeChoices.set(first?.linkModes?.[child.sid] ?? child.mode ?? 'required');
    return { sid: child.sid, modeChoices, group: el('div', { class: 'settings-group' }, el('span', { class: 'field-label' }, child.username), modeChoices.group) };
  });

  const linkFree = el('input', {
    id: 'set-link-free', class: 'field', type: 'number', min: 1, max: 240, inputmode: 'numeric',
    value: String(first?.linkFreeMinutes ?? 15)
  });
  const linkIdle = el('input', {
    id: 'set-link-idle', class: 'field', type: 'number', min: 1, max: 60, inputmode: 'numeric',
    value: String(first?.linkCoverIdleMinutes ?? 3)
  });
  const chatSwitch = el('button', {
    type: 'button', role: 'switch', class: 'switch', 'aria-labelledby': 'set-chat-enabled-label',
    'aria-checked': String(first?.chatEnabled !== false), 'data-needs-pc': true,
    onClick: () => flipToggle({ field: 'chatEnabled' }, chatSwitch)
  });
  const dayoffMinutes = el('input', {
    id: 'set-dayoff-mins', class: 'field', type: 'number', min: 1, max: 1440, inputmode: 'numeric',
    value: String(first?.dayoffTemplate?.minutes ?? 480)
  });
  const dayoffStart = el('input', {
    id: 'set-dayoff-start', class: 'field', type: 'time',
    value: String(first?.dayoffTemplate?.start ?? '07:00')
  });
  const dayoffEnd = el('input', {
    id: 'set-dayoff-end', class: 'field', type: 'time',
    value: String(first?.dayoffTemplate?.end ?? '22:00')
  });
  const linkError = el('p', { class: 'field-error', hidden: true }, t('admin.settings.link.invalid'));

  async function saveLinkSettings() {
    if (isBusy(BUSY_LINK)) return;
    const freeVal = Number(linkFree.value);
    const idleVal = Number(linkIdle.value);
    const minsVal = Number(dayoffMinutes.value);
    const startVal = dayoffStart.value;
    const endVal = dayoffEnd.value;
    const valid = Number.isInteger(freeVal) && freeVal >= 1 && freeVal <= 240
      && Number.isInteger(idleVal) && idleVal >= 1 && idleVal <= 60
      && Number.isInteger(minsVal) && minsVal >= 1 && minsVal <= 1440
      && /^\d{2}:\d{2}$/.test(startVal) && /^\d{2}:\d{2}$/.test(endVal) && startVal < endVal;
    linkError.hidden = valid;
    if (!valid) return;
    const body = {
      linkFreeMinutes: freeVal,
      linkCoverIdleMinutes: idleVal,
      dayoffTemplate: { minutes: minsVal, start: startVal, end: endVal }
    };
    await runAction({
      key: BUSY_LINK,
      failMessage: t('admin.settings.save_failed'),
      doneMessage: ok => (ok ? t('admin.set.saved') : null),
      run: async () => {
        if (!await save(body)) return false;
        store.settings = { ...store.settings, ...body };
        return true;
      }
    });
  }
  const linkSave = el('button', { type: 'button', class: 'btn btn-primary btn-block', 'data-needs-pc': true, onClick: saveLinkSettings }, t('common.save'));

  // ─ Hubungkan VPS (outage alert threshold for Task 19)
  const vpsAlert = el('input', {
    id: 'set-vps-alert', class: 'field', type: 'number', min: 0, max: 120, inputmode: 'numeric',
    value: String(first?.vpsAlertMinutes ?? 5)
  });
  const vpsAlertError = el('p', { class: 'field-error', hidden: true }, t('admin.settings.vps_alert.invalid'));
  async function saveVpsAlert() {
    if (isBusy(BUSY_VPS_ALERT)) return;
    const val = Number(vpsAlert.value);
    const valid = Number.isInteger(val) && val >= 0 && val <= 120;
    vpsAlertError.hidden = valid;
    if (!valid) return;
    await runAction({
      key: BUSY_VPS_ALERT,
      failMessage: t('admin.settings.save_failed'),
      doneMessage: ok => (ok ? t('admin.set.saved') : null),
      run: async () => {
        if (!await save({ vpsAlertMinutes: val })) return false;
        store.settings = { ...store.settings, vpsAlertMinutes: val };
        return true;
      }
    });
  }
  const vpsAlertSave = el('button', { type: 'button', class: 'btn btn-primary btn-block', 'data-needs-pc': true, onClick: saveVpsAlert }, t('common.save'));

  // ─ Sign out
  const signOut = el('a', { class: 'btn btn-danger settings-signout', href: '/api/admin/logout', 'data-needs-pc': true }, t('admin.set.sign_out'));

  const root = el('div', { class: 'stack' },
    el('section', { class: 'card stack', 'aria-labelledby': 'set-admin-name-title' },
      el('h3', { class: 'section-title', id: 'set-admin-name-title' }, t('admin.set.admin_name')),
      el('div', { class: 'settings-group' },
        el('label', { class: 'field-label', for: 'set-admin-name' }, t('admin.set.admin_name_label')),
        adminNameInput,
        el('p', { class: 'hint' }, t('admin.set.admin_name_hint')),
        adminNameError),
      adminNameSave),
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
    el('section', { class: 'card stack', 'aria-labelledby': 'set-chat-title' },
      el('h3', { class: 'section-title', id: 'set-chat-title' }, t('admin.settings.chat.title')),
      el('div', { class: 'setting-row' },
        el('span', { class: 'setting-label', id: 'set-chat-enabled-label' }, t('admin.settings.chat.enabled')),
        chatSwitch),
      el('p', { class: 'hint' }, t('admin.settings.chat.hint'))),
    el('section', { class: 'card stack', 'aria-labelledby': 'set-link-title' },
      el('h3', { class: 'section-title', id: 'set-link-title' }, t('admin.settings.link.title')),
      linkRows.length ? linkRows.map(r => r.group) : el('p', { class: 'hint' }, t('admin.settings.link.no_children')),
      el('div', { class: 'settings-group' },
        el('label', { class: 'field-label', for: 'set-link-free' }, t('admin.settings.link.free_minutes')),
        linkFree),
      el('div', { class: 'settings-group' },
        el('label', { class: 'field-label', for: 'set-link-idle' }, t('admin.settings.link.cover_idle_minutes')),
        linkIdle),
      el('div', { class: 'settings-group' },
        el('label', { class: 'field-label', for: 'set-dayoff-mins' }, t('admin.settings.link.dayoff_minutes')),
        dayoffMinutes),
      el('div', { class: 'settings-group' },
        el('label', { class: 'field-label', for: 'set-dayoff-start' }, t('admin.settings.link.dayoff_start')),
        dayoffStart),
      el('div', { class: 'settings-group' },
        el('label', { class: 'field-label', for: 'set-dayoff-end' }, t('admin.settings.link.dayoff_end')),
        dayoffEnd),
      linkError,
      linkSave),
    el('section', { class: 'card stack', 'aria-labelledby': 'set-vps-alert-title' },
      el('h3', { class: 'section-title', id: 'set-vps-alert-title' }, t('admin.settings.vps_alert.section')),
      el('div', { class: 'settings-group' },
        el('label', { class: 'field-label', for: 'set-vps-alert' }, t('admin.settings.vps_alert.label')),
        vpsAlert,
        el('p', { class: 'hint' }, t('admin.settings.vps_alert.hint')),
        vpsAlertError),
      vpsAlertSave),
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
    if (!isBusy('set:chatEnabled')) chatSwitch.setAttribute('aria-checked', String(s.chatEnabled !== false));
    for (const r of linkRows) {
      if (!isBusy(`set:linkMode:${r.sid}`) && s.linkModes?.[r.sid]) r.modeChoices.set(s.linkModes[r.sid]);
    }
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
