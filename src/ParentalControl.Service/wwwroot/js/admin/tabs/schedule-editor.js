// Schedule editor (#/jadwal/<user>). The weekly draft is saved by the save bar; exceptions save
// at once through their sheet and only reload their own list, so the draft survives.
// The form is built once and updated in place: store polls never re-render it.
import { t } from '/assets/js/i18n.js';
import { el, icon } from '/assets/js/components/dom.js';
import { store } from '/assets/js/admin/store.js';
import { api } from '/assets/js/admin/api.js';
import { runAction, confirmSheet, applyOnline, skeleton } from '/assets/js/admin/ui.js';
import * as model from '/assets/js/admin/schedule-model.js';
import { dayName, summary, loadSchedule, loadError, intent } from '/assets/js/admin/tabs/schedule.js';
import { openExceptionSheet, todayIso } from '/assets/js/admin/tabs/exception-sheet.js';
import { dateLabel } from '/assets/js/components/date-label.js';

const toMinutes = input => input.value.trim() === '' ? NaN : Number(input.value);

function invalidMessage(kind, day) {
  return kind === 'minutes' ? t('admin.editor.invalid_minutes', { day }) : t('admin.editor.invalid_window', { day });
}

function field(label, attrs) {
  const input = el('input', { class: 'field', ...attrs });
  return { input, node: el('label', { class: 'sched-field' }, el('span', { class: 'field-label' }, label), input) };
}

const minutesAttrs = { type: 'number', inputmode: 'numeric', min: 1, max: 1440, step: 1 };

const rangeLabel = ({ from, to }) => from === to ? dateLabel(from) : `${dateLabel(from)} – ${dateLabel(to)}`;

function exceptionItem(group, action) {
  return el('li', { class: 'sched-exception' },
    el('div', { class: 'sched-exception-text' },
      el('div', { class: 'sched-exception-date' }, rangeLabel(group)),
      el('div', { class: 'sched-exception-detail' }, summary(group))),
    action);
}

export function mount(root, params) {
  let userId = null;
  let username = params.user;
  let saved = null;
  let draft = null;
  let unset = false; // no limit yet: saving the schedule is what sets one
  let loading = false;
  let dead = false;
  let sync = () => {};
  let siblings = []; // other children's weekly windows, for the overlap note

  const title = el('h2', { class: 'sched-editor-title' }, t('admin.editor.title', { user: username }));
  const body = el('div', { class: 'stack' }, skeleton());
  root.classList.add('sched-view', 'sched-editor');
  root.replaceChildren(
    el('div', { class: 'sched-editor-header' },
      el('a', { class: 'btn btn-quiet sched-back', href: '#/jadwal', 'aria-label': t('common.back') }, icon('back', 20)),
      title),
    body);

  const dirty = () => !!draft && model.isDirty(saved, draft);

  function beforeUnload(e) {
    e.preventDefault();
    e.returnValue = '';
  }

  async function load() {
    loading = true;
    try {
      const data = await loadSchedule(userId);
      if (!dead) build(data);
    } catch (e) {
      if (dead) return;
      body.replaceChildren(loadError(() => { if (!loading) load(); }));
      applyOnline(body);
    } finally {
      loading = false;
    }
  }

  // Only a note, so a failure leaves the editor usable without it.
  async function loadSiblings() {
    try {
      const answer = await api(`/api/admin/schedule/siblings?userId=${encodeURIComponent(userId)}`);
      if (dead) return;
      siblings = answer.siblings;
      if (draft) sync();
    } catch (e) {
      console.error(e);
    }
  }

  // Waits for the first dashboard answer to turn the name into a user id.
  function start() {
    if (dead || draft || loading || !store.data) return;
    const child = store.child(params.user);
    if (!child) {
      location.replace('#/jadwal');
      return;
    }
    ({ userId, username } = child);
    title.textContent = t('admin.editor.title', { user: username });
    load();
    loadSiblings();
  }

  function build(data) {
    saved = draft = model.fromResponse(data);
    unset = !data.hasLimit;
    const unsetNote = el('div', { class: 'banner banner-warning', hidden: !unset },
      el('strong', {}, t('admin.home.no_limit')),
      el('div', {}, t('admin.editor.no_limit_hint')));
    let open = null;
    let problem = null;

    const change = (next, source) => {
      draft = next;
      problem = null;
      sync(source);
    };

    // ── Standard schedule ──
    const baseMinutes = field(t('admin.editor.minutes'), minutesAttrs);
    const baseStart = field(t('admin.editor.from'), { type: 'time' });
    const baseEnd = field(t('admin.editor.until'), { type: 'time' });
    for (const [control, read] of [
      [baseMinutes, input => ({ dailyMinutes: toMinutes(input) })],
      [baseStart, input => ({ scheduleStart: input.value })],
      [baseEnd, input => ({ scheduleEnd: input.value })]
    ]) {
      control.input.addEventListener('input', () => change(model.setBase(draft, read(control.input)), control.input));
    }
    const standard = el('section', { class: 'card stack' },
      el('div', {},
        el('h3', { class: 'sched-heading' }, t('admin.editor.standard')),
        el('p', { class: 'hint' }, t('admin.editor.standard_hint'))),
      el('div', { class: 'sched-fields' }, baseMinutes.node, baseStart.node, baseEnd.node));

    // ── Quick fill ──
    const preset = (name, label, extra = '') => el('button', {
      type: 'button', class: `btn btn-small ${extra}`, onClick: () => change(model.applyPreset(draft, name))
    }, label);
    const quickFill = el('div', { class: 'sched-quick' },
      el('h3', { class: 'field-label' }, t('admin.editor.quick_fill')),
      el('div', { class: 'sched-quick-buttons' },
        preset('school', t('admin.editor.preset_school')),
        preset('weekend', t('admin.editor.preset_weekend')),
        preset('reset', t('admin.editor.preset_reset'), 'btn-quiet')));

    // ── The seven days ──
    const rows = draft.days.map(({ dayOfWeek }) => {
      const name = dayName(dayOfWeek);
      const panelId = `sched-day-${dayOfWeek}`;
      const text = el('span', { class: 'sched-day-summary' });
      const tag = el('span', { class: 'sched-day-tag' });
      const overlap = el('span', { class: 'sched-day-overlap', hidden: true });
      const head = el('button', {
        type: 'button', class: 'sched-day-head', 'aria-controls': panelId,
        onClick: () => { open = open === dayOfWeek ? null : dayOfWeek; sync(); }
      }, el('span', { class: 'sched-day-name' }, name), text, tag, overlap);

      const toggle = el('button', {
        type: 'button', role: 'switch', class: 'switch', 'aria-label': `${name}: ${t('admin.editor.custom_day')}`,
        onClick: () => change(model.setCustom(draft, dayOfWeek, toggle.getAttribute('aria-checked') !== 'true'))
      });
      const minutes = el('input', { class: 'field sched-step-input', ...minutesAttrs });
      minutes.addEventListener('input', () => change(model.setDay(draft, dayOfWeek, { dailyMinutes: toMinutes(minutes) }), minutes));
      const step = (delta, sign, label) => el('button', {
        type: 'button', class: 'btn sched-step', 'aria-label': label,
        onClick: () => change(model.stepMinutes(draft, dayOfWeek, delta))
      }, sign);
      const from = field(t('admin.editor.from'), { type: 'time' });
      const until = field(t('admin.editor.until'), { type: 'time' });
      from.input.addEventListener('input', () => change(model.setDay(draft, dayOfWeek, { scheduleStart: from.input.value }), from.input));
      until.input.addEventListener('input', () => change(model.setDay(draft, dayOfWeek, { scheduleEnd: until.input.value }), until.input));

      const fields = el('div', { class: 'stack' },
        el('label', { class: 'sched-field' },
          el('span', { class: 'field-label' }, t('admin.editor.minutes')),
          el('span', { class: 'sched-stepper' },
            step(-15, '−', t('admin.editor.less')), minutes, step(15, '+', t('admin.editor.more')))),
        el('div', { class: 'sched-fields' }, from.node, until.node));

      const panel = el('div', { class: 'sched-day-panel', id: panelId },
        el('div', { class: 'sched-day-clip' },
          el('div', { class: 'sched-day-content' },
            el('div', { class: 'sched-switch-row' }, el('span', {}, t('admin.editor.custom_day')), toggle),
            fields)));
      const node = el('li', { class: 'sched-day' }, head, panel);
      return { dayOfWeek, node, head, panel, text, tag, overlap, toggle, fields, minutes, from: from.input, until: until.input };
    });
    const week = el('section', { class: 'card sched-week' },
      el('ul', { class: 'sched-list' }, rows.map(r => r.node)));

    // ── Exceptions ──
    let schedule = data;
    let listRequest = 0;
    const list = el('div', {});

    function renderExceptions() {
      const groups = model.groupExceptions(schedule.upcomingExceptions || []);
      list.replaceChildren(groups.length
        ? el('ul', { class: 'sched-list sched-exceptions' }, groups.map(group => exceptionItem(group,
          el('button', {
            type: 'button', class: 'btn btn-quiet btn-danger sched-remove', 'data-needs-pc': true,
            'aria-label': `${t('admin.editor.remove_exception')}: ${rangeLabel(group)}`,
            onClick: () => removeGroup(group)
          }, icon('close', 18)))))
        : el('p', { class: 'hint' }, t('admin.sched.no_exceptions')));
      applyOnline(list);
    }

    // Only the list: the unsaved week stays as it is.
    async function reloadExceptions() {
      const mine = ++listRequest;
      try {
        const answer = await loadSchedule(userId);
        if (dead || mine !== listRequest) return;
        schedule = answer;
        renderExceptions();
      } catch (e) {
        console.error(e); // The change is saved; only the list is stale.
      }
    }

    async function removeGroup(group) {
      const date = rangeLabel(group);
      const range = group.ids.length > 1;
      const confirmed = await confirmSheet({
        title: t('admin.editor.remove_exception'),
        body: t('admin.editor.remove_confirm', { date }),
        confirmLabel: t('admin.editor.remove'),
        danger: true,
        needsPc: true
      });
      if (!confirmed) return;
      const path = range
        ? `/api/admin/schedule-exception/range?userId=${encodeURIComponent(userId)}&from=${group.from}&to=${group.to}`
        : `/api/admin/schedule-exception?id=${encodeURIComponent(group.ids[0])}`;
      runAction({
        key: `schedule-exception:${group.ids[0]}`,
        run: async () => {
          await api(path, { method: 'DELETE' });
          await reloadExceptions();
        },
        failMessage: t('admin.fail.generic'),
        doneMessage: range
          ? t('admin.sched.range_removed', { from: dateLabel(group.from), to: dateLabel(group.to) })
          : t('admin.editor.exception_removed', { date })
      });
    }

    // What the sheet shows for a date: the saved schedule, not the unsaved draft.
    const lookup = date => {
      const { exceptionId, ...values } = model.effectiveFor(schedule, date);
      return { values, existingId: exceptionId };
    };
    const addException = () => openExceptionSheet({
      userId, date: todayIso(), ...lookup(todayIso()), lookup, onSaved: reloadExceptions
    });

    const exceptionSection = el('section', { class: 'card stack sched-exception-section' },
      el('h3', { class: 'sched-heading' }, t('admin.sched.exceptions')),
      list,
      el('button', { type: 'button', class: 'btn btn-block', 'data-needs-pc': true, onClick: addException },
        t('admin.sched.add_exception')));

    // ── Save bar ──
    const barText = el('span', { class: 'sched-savebar-text' });
    const cancel = el('button', { type: 'button', class: 'btn btn-raised', onClick: () => change(saved) }, t('common.cancel'));
    const bar = el('div', { class: 'sched-savebar', hidden: true },
      barText,
      cancel,
      el('button', { type: 'button', class: 'btn btn-primary', 'data-needs-pc': true, onClick: save }, t('common.save')));

    function save() {
      problem = model.validate(draft);
      if (problem) {
        open = problem.dayOfWeek ?? open;
        sync();
        const row = rows.find(r => r.dayOfWeek === problem.dayOfWeek);
        const target = problem.kind === 'minutes'
          ? row?.minutes ?? baseMinutes.input
          : row?.from ?? baseStart.input;
        target.focus({ preventScroll: true });
        target.scrollIntoView({ block: 'center' });
        return;
      }
      const sent = draft;
      runAction({
        key: `schedule:${userId}`,
        run: async () => {
          await api('/api/admin/schedule', { body: model.toPayload(userId, sent) });
          saved = sent;
          unset = false;
          sync();
        },
        failMessage: t('admin.fail.generic'),
        doneMessage: t('admin.editor.saved', { user: username })
      });
    }

    // Writes the draft into every control except the one being typed in.
    sync = source => {
      if (dead) return;
      const set = (input, value) => {
        const text = Number.isNaN(value) ? '' : String(value);
        if (input !== source && input.value !== text) input.value = text;
      };
      set(baseMinutes.input, draft.base.dailyMinutes);
      set(baseStart.input, draft.base.scheduleStart);
      set(baseEnd.input, draft.base.scheduleEnd);

      for (const row of rows) {
        const day = draft.days.find(d => d.dayOfWeek === row.dayOfWeek);
        const expanded = open === row.dayOfWeek;
        row.node.classList.toggle('is-open', expanded);
        row.node.classList.toggle('is-custom', day.isCustom);
        row.node.classList.toggle('is-invalid', problem?.dayOfWeek === row.dayOfWeek);
        row.head.setAttribute('aria-expanded', String(expanded));
        row.panel.inert = !expanded;
        row.text.textContent = summary({
          dailyMinutes: Number.isNaN(day.dailyMinutes) ? '–' : day.dailyMinutes,
          scheduleStart: day.scheduleStart || '–',
          scheduleEnd: day.scheduleEnd || '–'
        });
        row.tag.textContent = day.isCustom ? t('admin.editor.tag_custom') : t('admin.editor.tag_standard');
        const clashes = model.overlaps(day, siblings)
          .map(({ username: user, start, end }) => t('admin.editor.overlap', { user, start, end }));
        row.overlap.textContent = clashes.join('\n');
        row.overlap.hidden = !clashes.length;
        row.toggle.setAttribute('aria-checked', String(day.isCustom));
        row.fields.hidden = !day.isCustom;
        set(row.minutes, day.dailyMinutes);
        set(row.from, day.scheduleStart);
        set(row.until, day.scheduleEnd);
      }

      const changed = dirty();
      const showBar = changed || unset;
      unsetNote.hidden = !unset;
      bar.hidden = !showBar;
      cancel.hidden = !changed;
      const message = problem
        ? invalidMessage(problem.kind, problem.dayOfWeek === null ? t('admin.editor.standard_name') : dayName(problem.dayOfWeek))
        : changed ? t('admin.editor.dirty') : t('admin.home.no_limit');
      barText.textContent = message;
      barText.classList.toggle('sched-error', !!problem);
      if (problem) barText.setAttribute('role', 'alert');
      else barText.removeAttribute('role');

      // The toast sits above --nav-height, so it clears the save bar.
      if (showBar) document.body.style.setProperty('--nav-height', `${bar.offsetHeight}px`);
      else document.body.style.removeProperty('--nav-height');
      if (changed) window.addEventListener('beforeunload', beforeUnload);
      else window.removeEventListener('beforeunload', beforeUnload);
    };

    body.replaceChildren(unsetNote, standard, quickFill, week, exceptionSection);
    root.append(bar);
    renderExceptions();
    sync();
    applyOnline(root);

    if (intent.addException) {
      intent.addException = false;
      exceptionSection.scrollIntoView({ block: 'start' });
      addException();
    }
  }

  const unsubscribe = store.subscribe(start);
  start();

  return {
    canLeave: () => dirty()
      ? confirmSheet({
        title: t('admin.editor.discard_title'),
        body: t('admin.editor.discard_body'),
        confirmLabel: t('admin.editor.discard'),
        danger: true
      })
      : Promise.resolve(true),
    unmount() {
      dead = true;
      unsubscribe();
      window.removeEventListener('beforeunload', beforeUnload);
      document.body.style.removeProperty('--nav-height');
    }
  };
}
