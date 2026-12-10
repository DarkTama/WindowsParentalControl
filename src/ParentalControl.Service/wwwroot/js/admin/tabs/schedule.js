// Jadwal tab (#/jadwal): child pills, the week and upcoming exceptions, read only.
// The bits shared with the editor page are exported from here.
import { t, getLang } from '/assets/js/i18n.js';
import { el } from '/assets/js/components/dom.js';
import { store } from '/assets/js/admin/store.js';
import { api } from '/assets/js/admin/api.js';
import { applyOnline, skeleton, noChildren } from '/assets/js/admin/ui.js';

const DAY_KEYS = ['admin.day.sun', 'admin.day.mon', 'admin.day.tue', 'admin.day.wed', 'admin.day.thu', 'admin.day.fri', 'admin.day.sat'];

export const dayName = dayOfWeek => t(DAY_KEYS[dayOfWeek]);

export const summary = ({ dailyMinutes, scheduleStart, scheduleEnd }) =>
  t('admin.sched.summary', { m: dailyMinutes, start: scheduleStart, end: scheduleEnd });

// "2026-12-12" -> "Sat, Dec 12", read as a local date.
export function dateLabel(iso) {
  const [y, m, d] = iso.split('-').map(Number);
  return new Date(y, m - 1, d).toLocaleDateString(getLang() === 'en' ? 'en-US' : 'id-ID',
    { weekday: 'short', day: 'numeric', month: 'short' });
}

export function exceptionItem(exception, action) {
  return el('li', { class: 'sched-exception' },
    el('div', { class: 'sched-exception-text' },
      el('div', { class: 'sched-exception-date' }, dateLabel(exception.date)),
      el('div', { class: 'sched-exception-detail' }, summary(exception))),
    action || null);
}

export const loadSchedule = userId => api(`/api/admin/schedule?userId=${encodeURIComponent(userId)}`);

export function loadError(onRetry) {
  return el('div', { class: 'card stack', role: 'alert' },
    el('p', { class: 'hint' }, t('admin.schedule.load_failed')),
    el('button', { type: 'button', class: 'btn', 'data-needs-pc': true, onClick: onRetry }, t('common.retry')));
}

// What the editor should do when it opens.
export const intent = { addException: false };

// Kept across visits, so returning from the editor shows the same child.
let selected = null;

export function mount(root) {
  let userId = null;
  let data = null;
  let failed = false;
  let request = 0;
  let shown = '';

  const editorHref = child => `#/jadwal/${encodeURIComponent(child.username)}`;

  async function load() {
    const mine = ++request;
    failed = false;
    try {
      const answer = await loadSchedule(userId);
      if (mine === request) data = answer;
    } catch (e) {
      if (mine === request) failed = true;
    }
    if (mine === request) render();
  }

  // Without a limit the server's values are only the editor's starting point, so they are not shown.
  function week() {
    if (!data.hasLimit && !data.days.some(day => day.isCustom)) {
      return el('section', { class: 'card stack' },
        el('h3', { class: 'sched-heading' }, t('admin.home.no_limit')),
        el('p', { class: 'hint' }, t('admin.sched.no_limit_hint')));
    }
    const today = new Date().getDay();
    return el('section', { class: 'card sched-week' },
      el('h3', { class: 'sched-heading' }, t('admin.sched.week')),
      el('ul', { class: 'sched-list' }, data.days.map(day => {
        const isToday = day.dayOfWeek === today;
        const tags = [isToday && t('admin.sched.today'), day.isCustom && t('admin.sched.custom')].filter(Boolean);
        return el('li', { class: `sched-week-row${isToday ? ' is-today' : ''}`, 'aria-current': isToday ? 'date' : null },
          el('span', { class: 'sched-week-day' },
            el('span', { class: 'sched-week-name' }, dayName(day.dayOfWeek)),
            tags.length ? el('span', { class: 'sched-week-tag' }, tags.join(' · ')) : null),
          el('span', { class: 'sched-week-value' }, data.hasLimit || day.isCustom ? summary(day) : t('admin.home.no_limit')));
      })));
  }

  function exceptions() {
    const list = data.upcomingExceptions || [];
    return el('section', { class: 'card stack' },
      el('h3', { class: 'sched-heading' }, t('admin.sched.exceptions')),
      list.length
        ? el('ul', { class: 'sched-list sched-exceptions' }, list.map(e => exceptionItem(e)))
        : el('p', { class: 'hint' }, t('admin.sched.no_exceptions')));
  }

  function actions(child) {
    return el('div', { class: 'sched-actions' },
      el('a', { class: 'btn btn-primary', href: editorHref(child), 'data-needs-pc': true }, t('admin.sched.edit')),
      el('a', {
        class: 'btn', href: editorHref(child), 'data-needs-pc': true,
        // Not after a click that the offline gate has already stopped.
        onClick: e => { if (!e.defaultPrevented) intent.addException = true; }
      }, t('admin.sched.add_exception')));
  }

  function render() {
    const children = store.data?.children;
    const child = children?.find(c => c.userId === selected) || children?.[0] || null;
    if (child && child.userId !== userId) {
      userId = selected = child.userId;
      data = null;
      load();
    }
    // The store notifies on every poll; rebuilding then would drop focus.
    const signature = JSON.stringify([!!store.data, children?.map(c => [c.userId, c.username]), userId, data, failed, new Date().getDay()]);
    if (signature === shown) return;
    shown = signature;

    const focused = root.contains(document.activeElement) ? document.activeElement.dataset.user : null;
    root.replaceChildren(...[
      el('h2', { class: 'view-title' }, t('admin.nav.schedule')),
      !store.data ? skeleton() : !child ? noChildren() : [
        el('div', { class: 'sched-pills' }, children.map(c => el('button', {
          type: 'button', class: 'chip sched-pill', 'aria-pressed': String(c.userId === userId),
          'data-user': c.userId, 'data-needs-pc': true,
          onClick: () => { selected = c.userId; render(); }
        }, el('span', {}, c.username)))),
        failed ? loadError(() => { load(); render(); })
          : data ? [week(), exceptions(), actions(child)]
            : skeleton(1)
      ]
    ].flat(Infinity));
    if (focused) root.querySelector(`[data-user="${focused}"]`)?.focus();
    applyOnline(root);
  }

  intent.addException = false;
  root.classList.add('sched-view');
  render();
  const unsubscribe = store.subscribe(() => {
    if (failed && store.online) load();
    render();
  });
  return { unmount: () => { request++; unsubscribe(); } };
}
