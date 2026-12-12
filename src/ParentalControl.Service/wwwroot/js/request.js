// Child portal: renders GET /api/request/state and posts requests to /api/request.
// The turn tab is request-turn.js.
import { initTheme, setTheme, getTheme } from '/assets/js/theme.js';
import { initI18n, t, tn, setLang, applyI18n } from '/assets/js/i18n.js';
import { initTurn, readMe, writeMe } from '/assets/js/request-turn.js';
import { el } from '/assets/js/components/dom.js';
import { portalMode, elsewhereFor } from '/assets/js/request-mode.js';

const THEME_ORDER = ['system', 'light', 'dark'];

const $ = id => document.getElementById(id);

let state = null;
let secondsLeft = 0;
let ticking = false;
let timerId = 0;
let selectedDay = 0;
let sending = null;      // 'ext' | 'sched' while a submit is in flight
let submitted = false;   // after a successful submit the forms stay hidden
let feedback = null;     // { ok, text() } so it follows the language switch
let activeTab = 'ext';
let turn = null;         // only with two or more children
let picking = false;     // the server cannot tell whose phone this is, so the page asks
let chosen = null;       // the child picked on this phone (pc.me)
let offline = null;      // the VPS answer while the PC is off: { queued: [...] }
let offlinePanel = null;
let watchId = 0;

function currentLang() {
  return document.documentElement.lang === 'en' ? 'en' : 'id';
}

// Writes a translated template into el, with each {name} value in bold.
function rich(el, template, vars) {
  el.append(...template.split(/\{([A-Za-z0-9_]+)\}/).map((part, i) => {
    if (i % 2 === 0) return document.createTextNode(part);
    const strong = document.createElement('strong');
    strong.textContent = String(vars[part] ?? '');
    return strong;
  }));
}

function formatTime(totalSec) {
  if (totalSec <= 0) return t('request.timer.expired');
  const hours = Math.floor(totalSec / 3600);
  const mm = String(Math.floor((totalSec % 3600) / 60)).padStart(2, '0');
  const ss = String(totalSec % 60).padStart(2, '0');
  return hours > 0 ? `${hours}:${mm}:${ss}` : `${mm}:${ss}`;
}

function paintCountdown() {
  const text = formatTime(secondsLeft);
  $('countdownTimer').textContent = text;
  $('countdownTimer').classList.toggle('expired', secondsLeft <= 0);
  document.title = `[${text}] Parental Control`;
}

function tickCountdown() {
  paintCountdown();
  if (secondsLeft > 0 && ticking) secondsLeft--;
}

function startCountdown() {
  clearInterval(timerId);
  secondsLeft = state.remainingSeconds;
  ticking = state.isSessionActive && !state.isSessionLocked;
  tickCountdown();
  if (ticking) timerId = setInterval(tickCountdown, 1000);
}

function statusLabel() {
  switch (state.latestStatus) {
    case 'PENDING': return t('request.status.pending');
    case 'APPROVED': return t('request.status.approved');
    case 'DECLINED': return t('request.status.declined');
    default: return state.latestStatus ?? '';
  }
}

function formsDisabled() {
  return (picking && chosen !== state.username) // still loading the name just tapped
    || state.isOffline
    || state.maxDailyRequests <= 0
    || state.hasPendingRequest
    || state.requestsSubmittedToday >= state.maxDailyRequests;
}

function renderSessionBadge() {
  const badge = $('sessionBadge');
  if (!state.isSessionActive) {
    badge.className = 'session-badge badge-offline';
    badge.textContent = `⏹ ${t('request.session.inactive')}`;
  } else if (state.isSessionLocked) {
    badge.className = 'session-badge badge-locked';
    badge.textContent = `⏸ ${t('request.session.locked')}`;
  } else {
    badge.className = 'session-badge badge-active';
    badge.textContent = `▶ ${t('request.session.active')}`;
  }
}

function renderDecline() {
  const show = (state.latestStatus ?? '').toUpperCase() === 'DECLINED'
    && !!(state.latestDeclineReason ?? '').trim();
  $('declineBanner').hidden = !show;
  if (!show) return;
  // HH:mm as the server wrote it, without converting to the viewer's time zone.
  const time = state.latestResolvedAt ? ` (${state.latestResolvedAt.slice(11, 16)})` : '';
  $('declineTitle').textContent = t('request.decline.title') + time;
  $('declineText').textContent = `"${state.latestDeclineReason}"`;
}

function renderAdminBanner() {
  const banner = $('adminBanner');
  banner.hidden = !state.isAdminTesting;
  banner.replaceChildren();
  if (!state.isAdminTesting) return;

  const title = document.createElement('strong');
  title.textContent = t('request.admin.title');
  banner.append('🔧 ', title, ': ');
  rich(banner, t('request.admin.showing'), { user: state.username });

  if (state.availableUsers.length > 1) {
    const row = document.createElement('div');
    row.className = 'switch-links';
    row.append(`${t('request.admin.switch')} `);
    state.availableUsers.forEach((name, i) => {
      const link = document.createElement('a');
      link.href = `/request?user=${encodeURIComponent(name)}`;
      link.textContent = name;
      row.append(i > 0 ? ' | ' : '', link);
    });
    banner.append(row);
  }
}

function renderLimitAlert() {
  const alert = $('limitAlert');
  const max = state.maxDailyRequests;
  const used = state.requestsSubmittedToday;
  let kind = 'info';
  let icon = 'ℹ️ ';
  let template = null;

  if (max <= 0) {
    kind = 'error';
    icon = '⚠️ ';
    template = t('request.limit.disabled');
  } else if (state.hasPendingRequest) {
    template = t('request.limit.pending');
  } else if (used >= max) {
    template = tn(max, 'request.limit.reached_one', 'request.limit.reached');
  } else if (used > 0) {
    template = tn(max, 'request.limit.used_one', 'request.limit.used');
  }

  alert.hidden = template === null;
  alert.replaceChildren();
  if (template === null) return;
  alert.className = `banner banner-${kind}`;
  alert.append(icon);
  rich(alert, template, { max, used, status: state.hasPendingRequest ? t('request.status.pending') : statusLabel() });
}

function dayText(day, part) {
  return t(`request.weekday.${day.day}.${part}`);
}

function renderDayStrip() {
  const strip = $('dayStrip');
  strip.replaceChildren(...state.days.map((d, i) => {
    const pill = document.createElement('button');
    pill.type = 'button';
    pill.className = `day-pill${i === selectedDay ? ' active' : ''}${d.isToday ? ' today' : ''}`;
    pill.setAttribute('aria-pressed', String(i === selectedDay));

    const code = document.createElement('span');
    code.className = 'pill-code';
    code.textContent = dayText(d, 'short');
    pill.append(code);

    if (d.hasException || d.isCustom) {
      const dot = document.createElement('span');
      dot.className = `pill-dot ${d.hasException ? 'dot-exception' : 'dot-custom'}`;
      dot.title = d.hasException ? t('request.day.exception_title') : t('request.day.custom');
      dot.textContent = d.hasException ? '★' : '•';
      pill.append(dot);
    }

    pill.addEventListener('click', () => {
      selectedDay = i;
      renderSchedule();
      $('dayStrip').children[i].focus();
    });
    return pill;
  }));
}

function durationText(minutes) {
  const h = Math.floor(minutes / 60);
  const m = minutes % 60;
  if (h === 0) return t('request.duration.minutes', { m });
  return m > 0 ? t('request.duration.hours_minutes', { h, m }) : t('request.duration.hours', { h });
}

function renderSchedule() {
  $('schedulePanel').hidden = state.days.length === 0;
  if (state.days.length === 0) return;

  $('scheduleBaseline').textContent = t('request.schedule.baseline', { summary: state.defaultScheduleSummary });
  renderDayStrip();

  const d = state.days[selectedDay];
  $('activeDayTitle').textContent = dayText(d, 'name') + (d.isToday ? ` (${t('request.day.today')})` : '');
  $('activeDaySubtitle').textContent = d.hasException ? `• ${t('request.day.exception_today')}` : '';

  const badge = $('activeDayBadge');
  if (d.hasException) {
    badge.className = 'badge-tag exception';
    badge.textContent = t('request.day.exception');
  } else if (d.isCustom) {
    badge.className = 'badge-tag custom';
    badge.textContent = t('request.day.custom');
  } else {
    badge.className = 'badge-tag';
    badge.textContent = t('request.day.standard');
  }

  $('activeDayMinutes').textContent = t('request.day.quota', { minutes: d.minutes, duration: durationText(d.minutes) });
  $('activeDayCurfew').textContent = d.timeWindow;
}

function addDays(isoDate, days) {
  const date = new Date(`${isoDate}T00:00:00Z`);
  date.setUTCDate(date.getUTCDate() + days);
  return date.toISOString().slice(0, 10);
}

function renderForms() {
  const disabled = formsDisabled();
  for (const form of [$('formExt'), $('formSched')]) {
    form.querySelectorAll('input, select, textarea, button').forEach(el => { el.disabled = disabled; });
  }
  if (sending) $(sending === 'ext' ? 'btnExt' : 'btnSched').disabled = true;

  $('btnExt').textContent = sending === 'ext' ? t('request.ext.sending') : t('request.ext.submit');
  $('btnSched').textContent = sending === 'sched' ? t('request.sched.sending') : t('request.sched.submit');

  const date = $('schedDate');
  date.min = state.today;
  date.max = addDays(state.today, 7);
  if (!date.value) date.value = state.today;

  $('tabBtnExt').classList.toggle('active', activeTab === 'ext');
  $('tabBtnSched').classList.toggle('active', activeTab === 'sched');
  $('formExt').hidden = submitted || activeTab !== 'ext';
  $('formSched').hidden = submitted || activeTab !== 'sched';

  // The panels above the tabs belong to the account on this page, which on a sibling's phone is
  // the child at the PC, not the one asking. They step aside on the turn tab.
  const turnOpen = activeTab === 'turn';
  $('portal').classList.toggle('turn-open', turnOpen);
  $('tabBtnTurn').classList.toggle('active', turnOpen);
  $('turnPanel').hidden = !turnOpen;
  turn?.setActive(turnOpen);
}

function renderFeedback() {
  const box = $('feedback');
  box.hidden = !feedback;
  if (!feedback) return;
  box.className = `banner banner-${feedback.ok ? 'success' : 'error'}`;
  box.textContent = `${feedback.ok ? '✅' : '❌'} ${feedback.text()}`;
}

function renderControls() {
  $('theme-toggle').hidden = false;
  $('lang-toggle').hidden = false;
  $('theme-toggle').textContent = `${t('request.theme.label')}: ${t(`request.theme.${getTheme()}`)}`;
  $('lang-toggle').textContent = `${t('request.lang.label')}: ${t(`request.lang.${currentLang()}`)}`;
}

function renderPicker() {
  $('mePicker').hidden = !picking;
  if (!picking) return;
  const names = state.availableUsers;
  // Rebuilt only when the list changes, so focus stays on the tapped name.
  if ($('meChips').children.length !== names.length) {
    $('meChips').replaceChildren(...names.map(name => el('button', {
      type: 'button', class: 'me-chip', onClick: () => chooseChild(name)
    }, name)));
  }
  for (const chip of $('meChips').children) chip.setAttribute('aria-pressed', String(chip.textContent === chosen));
  $('meLabel').hidden = names.length === 0;
  $('meHint').hidden = !!(state.username || chosen);
  $('meHint').textContent = names.length === 0 ? t('error.request.no_child') : t('request.turn.choose');
}

// A queued ask: kind, minutes, status ('queued' | 'applied' | 'dropped') and, for a dropped one, code.
function queuedLine(item) {
  const what = item.kind === 'schedule_change' ? t('request.offline.kind.schedule_change')
    : item.minutes ? t('request.offline.kind.extension_min', { m: item.minutes }) : t('request.offline.kind.extension');
  const status = t(`request.offline.status.${item.status}`);
  let text = `${what}: ${status}`;
  if (item.status === 'dropped') {
    const key = item.code ? `error.${item.code}` : null;
    const reason = key ? t(key) : key;
    text += ` (${reason && reason !== key ? reason : t('request.offline.dropped_generic')})`;
  }
  return text;
}

function renderOffline() {
  const portal = $('portal');
  portal.classList.add('pc-off');
  portal.classList.remove('needs-child');
  if (!offlinePanel) {
    offlinePanel = el('section', { id: 'pcOffPanel', 'aria-live': 'polite' });
    portal.querySelector('.header-row').after(offlinePanel);
  }
  const items = offline.queued ?? [];
  const waiting = items.some(i => i.status === 'queued');
  offlinePanel.replaceChildren(...[
    el('div', { class: 'banner banner-error' }, el('strong', {}, t('request.offline.title')), el('br'), t('request.offline.body')),
    items.length ? el('ul', { class: 'queue-list', 'aria-label': t('request.offline.queued') },
      items.map(item => el('li', { class: `queue-item is-${item.status}` }, queuedLine(item)))) : null,
    waiting ? el('p', { class: 'turn-hint' }, t('request.offline.waiting')) : null
  ].filter(Boolean));
  // Only the extension ask is possible without the PC's schedule; one waiting ask blocks another.
  activeTab = 'ext';
  $('tabBtnTurn').disabled = true;
  $('formExt').hidden = submitted || waiting;
  $('formExt').querySelectorAll('input, textarea, button').forEach(node => { node.disabled = !!sending; });
  $('btnExt').textContent = sending === 'ext' ? t('request.ext.sending') : t('request.ext.submit');
}

function render() {
  renderControls();
  const off = portalMode(offline ? { pcOffline: true } : state) === 'offline';
  $('portal').classList.toggle('pc-off', off);
  if (off) {
    renderFeedback();
    renderOffline();
    return;
  }
  $('tabBtnTurn').disabled = false;
  offlinePanel?.replaceChildren();
  if (!state) return;
  renderPicker();
  $('portal').classList.toggle('needs-child', !state.username);
  if (!state.username) {
    renderFeedback();
    return;
  }
  $('username').textContent = state.username;
  $('curfew').textContent = state.curfew;
  renderSessionBadge();
  paintCountdown();
  renderDecline();
  renderSchedule();
  renderAdminBanner();
  $('offlineAlert').hidden = !state.isOffline;
  renderLimitAlert();
  renderFeedback();
  renderForms();
  turn?.render();
}

async function getState(query) {
  const res = await fetch(`/api/request/state${query}`, { cache: 'no-store' });
  if (!res.ok) {
    const to = elsewhereFor(res.status, await res.json().catch(() => null));
    if (to) {
      // Not a connection problem: this visitor belongs elsewhere. Hold here while the browser navigates.
      location.replace(to);
      await new Promise(() => {});
    }
    throw new Error(String(res.status));
  }
  return res.json();
}

const forChild = name => getState(`?user=${encodeURIComponent(name)}`);

// username is null when the page still has to ask who is holding the phone.
async function fetchState() {
  if (chosen) return forChild(chosen);
  const data = await getState(location.search);
  // The PC is off: nothing to ask or show except the queue.
  if (portalMode(data) === 'offline') return data;
  if (data.username) return data;
  picking = true;
  const stored = readMe();
  if (!data.availableUsers.includes(stored)) return data;
  chosen = stored;
  return forChild(chosen);
}

function useState(next) {
  const mode = portalMode(next);
  offline = mode === 'offline' ? next : null;
  if (offline) return;
  const changed = next.username !== state?.username;
  state = next;
  // Through the VPS the phone is one child: the page never asks "who is this".
  if (mode === 'linked') picking = false;
  if (!state.username) return;
  if (changed) selectedDay = Math.max(0, state.days.findIndex(d => d.isToday));
  startCountdown();
  if (!turn && mode !== 'linked' && (state.availableUsers ?? []).length > 1) startTurns(state.availableUsers);
}

async function chooseChild(name) {
  if (!picking || sending || name === chosen) return;
  const previous = chosen;
  chosen = name;
  writeMe(name);
  submitted = false;
  feedback = null;
  turn?.choose(name);
  render();
  try {
    const next = await fetchState();
    if (chosen !== name) return; // a later tap won
    useState(next);
  } catch (e) {
    if (chosen !== name) return;
    chosen = previous;
    feedback = { ok: false, text: () => t('request.feedback.connect') };
  }
  render();
}

async function submit(kind, body, successText, failKey) {
  sending = kind;
  feedback = null;
  render();

  try {
    const res = await fetch('/api/request', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ...body, username: state?.username })
    });
    const data = await res.json();
    const to = elsewhereFor(res.status, data);
    if (to) {
      location.replace(to);
      return;
    }
    if (res.status === 202 && data.queued) {
      // The PC is off: the VPS keeps the ask and hands it over when the PC starts.
      submitted = true;
      feedback = { ok: true, text: () => t('request.offline.sent') };
    } else if (res.ok && data.success) {
      submitted = true;
      feedback = { ok: true, text: successText };
    } else {
      // Coded errors are shown in the viewer's language; anything without a translation gets the general message.
      const codeKey = data.code ? `error.${data.code}` : null;
      feedback = {
        ok: false,
        text: () => {
          const text = codeKey ? t(codeKey, data.args) : codeKey;
          return text && text !== codeKey ? text : t(failKey);
        }
      };
    }
  } catch (e) {
    feedback = { ok: false, text: () => t('request.feedback.connect') };
  }

  try {
    useState(await fetchState());
  } catch (e) {
    // Keep what is on screen; the feedback above already says what happened.
  }

  sending = null;
  render();
}

$('formExt').addEventListener('submit', e => {
  e.preventDefault();
  const minutes = parseInt(document.querySelector('input[name="minutes"]:checked').value, 10);
  submit(
    'ext',
    { requestType: 'extension', minutes, reason: $('extReason').value },
    () => t('request.feedback.ext_sent', { minutes }),
    'request.feedback.ext_failed');
});

$('formSched').addEventListener('submit', e => {
  e.preventDefault();
  const targetDate = $('schedDate').value;
  const minutes = parseInt($('schedMinutes').value, 10);
  const date = targetDate.split('-').reverse().join('/');
  submit(
    'sched',
    {
      requestType: 'schedule_change',
      targetDate,
      minutes,
      requestedStart: $('schedStart').value,
      requestedEnd: $('schedEnd').value,
      reason: $('schedReason').value
    },
    () => t('request.feedback.sched_sent', { date, minutes }),
    'request.feedback.sched_failed');
});

for (const [id, tab] of [['tabBtnExt', 'ext'], ['tabBtnSched', 'sched'], ['tabBtnTurn', 'turn']]) {
  $(id).addEventListener('click', () => {
    activeTab = tab;
    renderForms();
  });
}

$('theme-toggle').addEventListener('click', () => {
  setTheme(THEME_ORDER[(THEME_ORDER.indexOf(getTheme()) + 1) % THEME_ORDER.length]);
  renderControls();
});

$('lang-toggle').addEventListener('click', async () => {
  await setLang(currentLang() === 'en' ? 'id' : 'en');
  render();
});

async function load() {
  $('loadError').hidden = true;
  try {
    const next = await fetchState();
    await initI18n(next.languagePreset ?? readLangFallback());
    useState(next);
    $('portal').hidden = false;
    watch();
  } catch (e) {
    await initI18n('id');
    applyI18n();
    $('loadError').hidden = false;
  }
  render();
}

function startTurns(children) {
  $('tabBtnTurn').hidden = false;
  turn = initTurn($('turnPanel'), {
    children,
    initialUser: chosen ?? new URLSearchParams(location.search).get('user'),
    onChoose: chooseChild,
    // A reloaded phone goes straight back to the request it is waiting on.
    onFirstLive: () => {
      activeTab = 'turn';
      renderForms();
    }
  });
}

// A phone through the VPS can lose the PC (or get it back) while the page is open, so it asks again now and then.
// Nothing changes on the home network, where the page is only refreshed by what the child does.
function watch() {
  clearInterval(watchId);
  if (!offline && portalMode(state) !== 'linked') return;
  watchId = setInterval(async () => {
    if (document.hidden || sending) return;
    try {
      const was = offline !== null;
      const next = await fetchState();
      useState(next);
      if (was && !offline) submitted = false;
      render();
      watch();
    } catch (e) { /* the next tick tries again */ }
  }, 20000);
}

function readLangFallback() {
  return document.documentElement.lang === 'en' ? 'en' : 'id';
}

$('retryBtn').addEventListener('click', load);

initTheme();
load();
