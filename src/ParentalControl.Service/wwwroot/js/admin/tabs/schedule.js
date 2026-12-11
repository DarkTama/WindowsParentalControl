// Jadwal tab (#/jadwal): child pills, presets and the dated week. A date opens its exception sheet.
// The bits shared with the editor page are exported from here.
import { t } from '/assets/js/i18n.js';
import { el } from '/assets/js/components/dom.js';
import { dateLabel } from '/assets/js/components/date-label.js';
import { store } from '/assets/js/admin/store.js';
import { api } from '/assets/js/admin/api.js';
import { applyOnline, skeleton, noChildren } from '/assets/js/admin/ui.js';
import * as model from '/assets/js/admin/schedule-model.js';
import { openExceptionSheet, openRangeSheet, openUntilSheet, todayIso } from '/assets/js/admin/tabs/exception-sheet.js';

const DAY_KEYS = ['admin.day.sun', 'admin.day.mon', 'admin.day.tue', 'admin.day.wed', 'admin.day.thu', 'admin.day.fri', 'admin.day.sat'];

export const dayName = dayOfWeek => t(DAY_KEYS[dayOfWeek]);

export const summary = ({ dailyMinutes, scheduleStart, scheduleEnd }) =>
  t('admin.sched.summary', { m: dailyMinutes, start: scheduleStart, end: scheduleEnd });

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
  let page = 0; // weeks ahead of today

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

  const hasValues = date => data.hasLimit || data.days.find(d => d.dayOfWeek === model.weekdayOf(date)).isCustom;

  function openDate(date) {
    const { exceptionId, ...values } = model.effectiveFor(data, date);
    openExceptionSheet({ userId, date, values, existingId: exceptionId, onSaved: load });
  }

  function presets() {
    const preset = (key, label, onClick) => el('button', {
      type: 'button', class: 'btn btn-small', 'data-key': key, 'data-needs-pc': true, onClick
    }, label);
    return el('div', { class: 'sched-quick' },
      el('h3', { class: 'field-label' }, t('admin.sched.presets')),
      el('div', { class: 'sched-quick-buttons' },
        preset('until', t('admin.sched.preset_until'), () => openUntilSheet({ userId, schedule: data, onSaved: load })),
        preset('tomorrow', t('admin.sched.preset_tomorrow'), () => {
          const date = model.addDays(todayIso(), 1);
          openExceptionSheet({
            userId, date, values: model.holidayValues(data),
            existingId: model.effectiveFor(data, date).exceptionId, onSaved: load
          });
        }),
        preset('range', t('admin.sched.preset_range'), () =>
          openRangeSheet({ userId, values: model.holidayValues(data), onSaved: load }))));
  }

  function noLimit() {
    if (data.hasLimit || data.days.some(day => day.isCustom)) return null;
    return el('section', { class: 'card stack' },
      el('h3', { class: 'sched-heading' }, t('admin.home.no_limit')),
      el('p', { class: 'hint' }, t('admin.sched.no_limit_hint')));
  }

  function dateRow(date) {
    const day = model.effectiveFor(data, date);
    const isToday = date === todayIso();
    const isException = day.exceptionId !== null;
    const custom = !isException && data.days.find(d => d.dayOfWeek === model.weekdayOf(date)).isCustom;
    const tags = [
      isToday && t('admin.sched.today'),
      isException ? t('admin.sched.exception_tag') : custom && t('admin.sched.custom')
    ].filter(Boolean);
    return el('li', {},
      el('button', {
        type: 'button', class: `sched-date${isToday ? ' is-today' : ''}${isException ? ' is-exception' : ''}`,
        'aria-current': isToday ? 'date' : null, 'data-key': date, 'data-needs-pc': true,
        onClick: () => openDate(date)
      },
        el('span', { class: 'sched-week-day' },
          el('span', { class: 'sched-week-name' }, dateLabel(date)),
          tags.length ? el('span', { class: 'sched-week-tag' }, tags.join(' · ')) : null),
        el('span', { class: 'sched-week-value' },
          isException || hasValues(date) ? summary(day) : t('admin.home.no_limit'))));
  }

  function calendar() {
    const first = model.addDays(todayIso(), page * 7);
    const dates = Array.from({ length: 7 }, (_, i) => model.addDays(first, i));
    const pager = (key, label, step, disabled) => el('button', {
      type: 'button', class: 'btn btn-small', 'data-key': key, disabled,
      onClick: () => { page += step; render(); }
    }, label);
    return el('section', { class: 'card sched-week' },
      el('h3', { class: 'sched-heading' }, t('admin.sched.week')),
      el('div', { class: 'sched-pager' },
        pager('prev', t('admin.sched.prev_week'), -1, page === 0),
        pager('next', t('admin.sched.next_week'), 1, false)),
      el('ul', { class: 'sched-list' }, dates.map(dateRow)));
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
      page = 0;
      data = null;
      load();
    }
    // The store notifies on every poll; rebuilding then would drop focus.
    const signature = JSON.stringify([!!store.data, children?.map(c => [c.userId, c.username]), userId, data, failed, page, todayIso()]);
    if (signature === shown) return;
    shown = signature;

    const active = root.contains(document.activeElement) ? document.activeElement.dataset : {};
    const focused = active.user ? `[data-user="${active.user}"]` : active.key ? `[data-key="${active.key}"]` : null;
    root.replaceChildren(...[
      el('h2', { class: 'view-title' }, t('admin.nav.schedule')),
      !store.data ? skeleton() : !child ? noChildren() : [
        el('div', { class: 'sched-pills' }, children.map(c => el('button', {
          type: 'button', class: 'chip sched-pill', 'aria-pressed': String(c.userId === userId),
          'data-user': c.userId, 'data-needs-pc': true,
          onClick: () => { selected = c.userId; render(); }
        }, el('span', {}, c.username)))),
        failed ? loadError(() => { load(); render(); })
          : data ? [noLimit(), presets(), calendar(), actions(child)]
            : skeleton(1)
      ]
    ].flat(Infinity).filter(Boolean));
    if (focused) root.querySelector(focused)?.focus();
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
