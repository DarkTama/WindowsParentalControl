// Activity tab: screen time, hourly timeline and top apps for one child or all children.
// Reads its own dashboard request with user, date and range; it does not use store.data for the charts.
// Below the charts: every event of the selected day (the last day of the 7-day range).
import { t } from '/assets/js/i18n.js';
import { el } from '/assets/js/components/dom.js';
import { api } from '/assets/js/admin/api.js';
import { store } from '/assets/js/admin/store.js';
import { formatDuration, skeleton, noChildren, applyOnline } from '/assets/js/admin/ui.js';
import { dateLabel } from '/assets/js/components/date-label.js';
import { EVENT_KEYS } from '/assets/js/admin/tabs/home.js';

const POLL_MS = 10000;
const TOP_APPS = 8;
const APPS_LIMIT = 15;
const EVENT_PAGE = 100;

function localDate(d) {
  const mm = String(d.getMonth() + 1).padStart(2, '0');
  const dd = String(d.getDate()).padStart(2, '0');
  return `${d.getFullYear()}-${mm}-${dd}`;
}

// 'yyyy-MM-dd' shifted by whole days, using local calendar dates.
function shiftDays(date, days) {
  const [y, m, d] = date.split('-').map(Number);
  return localDate(new Date(y, m - 1, d + days));
}

function presetFor(preset) {
  const today = localDate(new Date());
  if (preset === 'yesterday') return { date: shiftDays(today, -1), range: 'day' };
  if (preset === 'week') return { date: today, range: 'week' };
  return { date: today, range: 'day' };
}

const pad = n => String(n).padStart(2, '0');

function timelineCard(hours) {
  const max = Math.max(1, ...hours);
  const readout = el('p', { class: 'act-readout', 'aria-live': 'polite' });
  const cols = hours.map((minutes, i) => {
    const label = t('admin.act.hour', { from: pad(i), to: pad(i + 1), m: Math.round(minutes) });
    const bar = el('span', { class: 'act-bar' });
    bar.style.height = `${(minutes / max) * 100}%`;
    const show = () => { readout.textContent = label; };
    return el('button', { type: 'button', class: 'act-col', 'aria-label': label, onClick: show, onFocus: show }, bar);
  });
  return el('section', { class: 'card' },
    el('h3', { class: 'act-card-title' }, t('admin.act.timeline')),
    el('div', { class: 'act-cols' }, cols),
    el('div', { class: 'act-hours', 'aria-hidden': 'true' },
      hours.map((_, i) => el('span', {}, i % 3 === 0 ? pad(i) : ''))),
    readout);
}

// Groups usage rows by process name; the title with the most minutes is shown as the second line.
function groupApps(apps, showUser) {
  const groups = new Map();
  for (const a of apps) {
    const name = a.processName || '';
    let g = groups.get(name);
    if (!g) {
      g = { name, minutes: 0, titles: new Map(), users: new Map() };
      groups.set(name, g);
    }
    g.minutes += a.minutes;
    if (a.windowTitle) g.titles.set(a.windowTitle, (g.titles.get(a.windowTitle) ?? 0) + a.minutes);
    g.users.set(a.username, (g.users.get(a.username) ?? 0) + a.minutes);
  }
  const best = map => [...map.entries()].sort((x, y) => y[1] - x[1])[0]?.[0];
  const sorted = [...groups.values()].sort((x, y) => y.minutes - x.minutes).map(g => ({
    name: g.name,
    minutes: g.minutes,
    meta: [showUser ? best(g.users) : null, best(g.titles)].filter(Boolean).join(' · ') || null
  }));
  const top = sorted.slice(0, TOP_APPS);
  const rest = sorted.slice(TOP_APPS);
  if (rest.length) {
    top.push({ name: t('admin.act.other'), minutes: rest.reduce((sum, r) => sum + r.minutes, 0), meta: null });
  }
  return top;
}

function appsCard(apps, showUser) {
  const rows = groupApps(apps, showUser);
  // The bars share one scale: the largest row, which can be the "Lainnya" group.
  const max = Math.max(1, ...rows.map(r => r.minutes));
  return el('section', { class: 'card' },
    el('h3', { class: 'act-card-title' }, t('admin.act.top_apps')),
    el('ol', { class: 'act-apps' }, rows.map(r => {
      const fill = el('span', { class: 'act-app-fill' });
      fill.style.width = `${(r.minutes / max) * 100}%`;
      return el('li', { class: 'act-app' },
        el('div', { class: 'act-app-head' },
          el('span', { class: 'act-app-name' }, r.name),
          el('span', { class: 'act-app-min' }, formatDuration(r.minutes))),
        r.meta ? el('span', { class: 'act-app-meta' }, r.meta) : null,
        el('span', { class: 'act-app-track' }, fill));
    })));
}

// Frequently used apps of one child. `data` is null when no single child is picked; the card then only says so.
// Rows with no minutes in the chosen period are left out; the period chips re-sort without a request.
function frequentAppsCard({ data, period, expanded, onPeriod, onExpand }) {
  const title = el('h3', { class: 'act-card-title' }, t('admin.apps.title'));
  const note = el('p', { class: 'hint act-apps-note' }, t('admin.apps.note'));
  if (!data) {
    return el('section', { class: 'card' }, title, el('p', { class: 'muted' }, t('admin.apps.pick_child')));
  }
  const minutesOf = a => (period === 7 ? a.minutes7 : a.minutes30);
  const rows = data.filter(a => minutesOf(a) > 0).sort((x, y) => minutesOf(y) - minutesOf(x));
  const shown = expanded ? rows : rows.slice(0, APPS_LIMIT);
  const chips = [[7, 'admin.apps.chip7'], [30, 'admin.apps.chip30']].map(([days, key]) => {
    const btn = el('button', {
      type: 'button', class: 'chip', 'data-needs-pc': true,
      onClick: () => { if (period !== days) onPeriod(days); }
    }, t(key));
    btn.setAttribute('aria-pressed', String(period === days));
    return btn;
  });
  const appRow = a => el('li', { class: 'act-app' },
    el('div', { class: 'act-app-head' },
      el('span', { class: 'act-app-name' }, a.processName),
      el('span', { class: 'act-app-min' }, formatDuration(minutesOf(a)))),
    a.windowTitle ? el('span', { class: 'act-app-meta' }, a.windowTitle) : null,
    el('span', { class: 'act-app-foot' },
      t('admin.apps.totals', { week: formatDuration(a.minutes7), month: formatDuration(a.minutes30) }),
      ' · ',
      t('admin.apps.last_used', { date: dateLabel(a.lastUsed) })));
  return el('section', { class: 'card' },
    title,
    el('div', { class: 'act-row act-apps-period' }, chips),
    rows.length
      ? el('ol', { class: 'act-apps' }, shown.map(appRow))
      : el('p', { class: 'muted' }, t('admin.apps.none')),
    rows.length > APPS_LIMIT && !expanded
      ? el('div', { class: 'act-events-foot' },
        el('button', { type: 'button', class: 'btn btn-small', 'data-needs-pc': true, onClick: onExpand },
          t('admin.apps.show_all', { n: rows.length })))
      : null,
    note);
}

function eventRow(event) {
  const user = event.username ?? (event.isSystem ? t('admin.event.system_user') : t('admin.act.other_account'));
  const key = EVENT_KEYS[event.kind];
  return el('li', { class: 'act-event' },
    el('span', { class: 'act-event-time' }, event.time),
    el('div', { class: 'act-event-main' },
      el('span', { class: 'act-event-text' }, key ? t(key, { user }) : event.kind),
      event.details ? el('span', { class: 'act-event-detail' }, event.details) : null));
}

function eventsCard(data, onMore) {
  const events = data.events ?? [];
  const total = data.total ?? events.length;
  return el('section', { class: 'card' },
    el('h3', { class: 'act-card-title' }, t('admin.act.events', { date: dateLabel(data.date) })),
    events.length
      ? el('ol', { class: 'act-events' }, events.map(eventRow))
      : el('p', { class: 'muted' }, t('admin.act.events_none')),
    total > events.length
      ? el('div', { class: 'act-events-foot' },
        el('span', { class: 'hint' }, t('admin.act.events_count', { shown: events.length, total })),
        el('button', { type: 'button', class: 'btn btn-small', 'data-needs-pc': true, onClick: onMore }, t('admin.act.events_more')))
      : null);
}

export function mount(root) {
  const state = { user: 'all', preset: 'today', ...presetFor('today') };
  let alive = true;
  let names = '';
  let shown = '';
  let polling = false;
  const chipUsers = new Map();
  const chipPresets = new Map();
  let dateInput = null;

  const filters = el('div', { class: 'stack act-filters' });
  const results = el('div', { class: 'stack' }, skeleton(1));
  const appsSlot = el('div', {});
  const eventsSlot = el('div', {});
  let eventLimit = EVENT_PAGE;
  let eventsShown = '';
  // Children from the last dashboard answer, and the frequently used apps card state.
  let kids = [];
  let appsKey = null;
  let appsData = null;
  let appsJson = '';
  let appsPeriod = 30;
  let appsExpanded = false;
  root.replaceChildren(el('h2', { class: 'view-title' }, t('admin.nav.activity')), filters, results, appsSlot, eventsSlot);

  const currentKey = () => new URLSearchParams({ user: state.user, date: state.date, range: state.range }).toString();
  const todayKey = () => localDate(new Date());

  function syncFilters() {
    for (const [user, btn] of chipUsers) btn.setAttribute('aria-pressed', String(state.user === user));
    for (const [preset, btn] of chipPresets) btn.setAttribute('aria-pressed', String(state.preset === preset));
    if (dateInput) dateInput.value = state.date;
  }

  function change(patch) {
    Object.assign(state, patch);
    shown = '';
    syncFilters();
    results.replaceChildren(skeleton(1));
    eventLimit = EVENT_PAGE;
    eventsShown = '';
    eventsSlot.replaceChildren();
    load();
    loadEvents();
    loadApps();
  }

  // The child whose apps the card shows: the chosen one, or the only child. Null with several children and "all".
  function appsChild() {
    if (state.user !== 'all') return kids.find(c => c.username === state.user) ?? null;
    return kids.length === 1 ? kids[0] : null;
  }

  function renderApps() {
    const hadFocus = appsSlot.contains(document.activeElement);
    appsSlot.replaceChildren(frequentAppsCard({
      data: appsData,
      period: appsPeriod,
      expanded: appsExpanded,
      onPeriod: days => { appsPeriod = days; renderApps(); },
      onExpand: () => { appsExpanded = true; renderApps(); }
    }));
    applyOnline(appsSlot);
    if (hadFocus) appsSlot.querySelector('.chip[aria-pressed="true"]')?.focus({ preventScroll: true });
  }

  // Its own request for the chosen child. The 10 s poll calls it too, but the card is redrawn only when the answer changed.
  async function loadApps() {
    if (!kids.length) return;
    const child = appsChild();
    if (!child) {
      appsKey = null;
      appsData = null;
      appsJson = '';
      appsSlot.replaceChildren(frequentAppsCard({ data: null }));
      return;
    }
    const want = child.userId;
    const switched = want !== appsKey;
    if (switched) {
      appsKey = want;
      appsData = null;
      appsJson = '';
      appsExpanded = false;
      appsSlot.replaceChildren(skeleton(1));
    }
    try {
      const data = await api(`/api/admin/apps?userId=${want}`);
      if (!alive || appsKey !== want) return; // The chosen child changed while this request was out.
      const apps = data.apps ?? [];
      const json = JSON.stringify(apps);
      if (!switched && json === appsJson) return;
      appsJson = json;
      appsData = apps;
      renderApps();
    } catch (e) {
      if (alive && appsKey === want && !appsData) {
        appsSlot.replaceChildren(el('section', { class: 'card' },
          el('h3', { class: 'act-card-title' }, t('admin.apps.title')),
          el('p', { class: 'muted' }, t('admin.apps.fail')),
          el('button', { type: 'button', class: 'btn btn-small', 'data-needs-pc': true, onClick: () => loadApps() }, t('common.retry'))));
      }
    }
  }

  const eventsQuery = () => new URLSearchParams({ user: state.user, date: state.date, limit: eventLimit }).toString();

  function showMore() {
    eventLimit += EVENT_PAGE;
    loadEvents();
  }

  async function loadEvents() {
    const want = eventsQuery();
    try {
      const data = await api(`/api/admin/events?${want}`);
      if (!alive || want !== eventsQuery() || !names) return;
      const json = JSON.stringify(data);
      if (json === eventsShown) return;
      eventsShown = json;
      const hadFocus = eventsSlot.contains(document.activeElement);
      eventsSlot.replaceChildren(eventsCard(data, showMore));
      applyOnline(eventsSlot);
      if (hadFocus) eventsSlot.querySelector('button')?.focus({ preventScroll: true });
    } catch (e) {
      // The list on screen stays; the next poll or filter change tries again.
    }
  }

  function buildFilters(children) {
    chipUsers.clear();
    chipPresets.clear();
    const users = ['all', ...children.map(c => c.username)];
    const userRow = el('div', { class: 'act-row' }, users.map(u => {
      const btn = el('button', {
        type: 'button', class: 'chip', title: u === 'all' ? null : u, 'data-needs-pc': true,
        onClick: () => { if (state.user !== u) change({ user: u }); }
      }, u === 'all' ? t('admin.act.all') : u);
      chipUsers.set(u, btn);
      return btn;
    }));
    const presetRow = el('div', { class: 'act-row' }, [
      ['today', 'admin.act.today'], ['yesterday', 'admin.act.yesterday'], ['week', 'admin.act.week']
    ].map(([p, key]) => {
      const btn = el('button', {
        type: 'button', class: 'chip', 'data-needs-pc': true,
        onClick: () => change({ preset: p, ...presetFor(p) })
      }, t(key));
      chipPresets.set(p, btn);
      return btn;
    }));
    dateInput = el('input', {
      type: 'date', class: 'field', max: todayKey(), value: state.date, 'data-needs-pc': true,
      onChange: () => {
        if (dateInput.value) change({ preset: 'date', date: dateInput.value, range: 'day' });
      }
    });
    filters.replaceChildren(
      userRow,
      presetRow,
      el('div', {}, el('label', { class: 'field-label' }, t('admin.act.date')), dateInput));
    syncFilters();
  }

  function renderResults(data) {
    const total = data.totalMinutes ?? 0;
    const hours = data.hourlyTimeline ?? [];
    const apps = data.appUsage ?? [];
    const parts = [
      el('section', { class: 'card act-total' },
        el('p', { class: 'muted act-label' }, t('admin.act.screen_time')),
        el('p', { class: 'act-total-value' }, formatDuration(total)))
    ];
    if (total === 0 && apps.length === 0) {
      parts.push(el('section', { class: 'card' }, el('p', { class: 'muted' }, t('admin.act.none'))));
    } else {
      parts.push(timelineCard(hours));
      if (apps.length) parts.push(appsCard(apps, state.user === 'all'));
    }
    results.replaceChildren(...parts);
  }

  function renderFailure() {
    results.replaceChildren(el('div', { class: 'card' },
      el('p', { class: 'muted' }, t('admin.fail.generic')),
      el('button', { type: 'button', class: 'btn btn-small', 'data-needs-pc': true, onClick: () => load() }, t('common.retry'))));
  }

  async function load({ quiet = false } = {}) {
    if (quiet && polling) return;
    const want = currentKey();
    if (quiet) polling = true;
    try {
      const data = await api(`/api/admin/dashboard?${want}`);
      if (!alive || want !== currentKey()) return; // A later filter owns the view now.
      const children = data.children ?? [];
      kids = children.map(c => ({ userId: c.userId, username: c.username }));
      if (!children.length) {
        filters.replaceChildren();
        names = '';
        results.replaceChildren(noChildren());
        appsSlot.replaceChildren();
        appsKey = null;
        eventsSlot.replaceChildren();
        eventsShown = '';
        return;
      }
      const sig = children.map(c => c.username).join('\n');
      if (sig !== names) {
        const first = !names;
        names = sig;
        buildFilters(children);
        if (first) loadEvents();
        loadApps();
      }
      const json = JSON.stringify([data.totalMinutes, data.hourlyTimeline, data.appUsage]);
      if (!quiet || json !== shown) {
        shown = json;
        renderResults(data);
      }
    } catch (e) {
      if (alive && !quiet && want === currentKey()) renderFailure();
    } finally {
      if (quiet) polling = false;
    }
  }

  // Seeds the filters from the shared store when it already has children.
  const seeded = store.data?.children ?? [];
  if (seeded.length) {
    names = seeded.map(c => c.username).join('\n');
    kids = seeded.map(c => ({ userId: c.userId, username: c.username }));
    buildFilters(seeded);
  }

  // Refresh only while the selected day includes today.
  const timer = setInterval(() => {
    loadApps();
    if (state.date !== todayKey()) return;
    load({ quiet: true });
    if (names) loadEvents();
  }, POLL_MS);

  load();
  if (names) loadEvents();
  loadApps();

  return {
    unmount() {
      alive = false;
      clearInterval(timer);
    }
  };
}
