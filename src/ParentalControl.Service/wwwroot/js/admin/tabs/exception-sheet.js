// Exception sheets, shared by the Jadwal tab and the editor page: one date, a date range
// (school holiday) and "today until". All of them save through runAction and then call onSaved.
import { t, tn } from '/assets/js/i18n.js';
import { el } from '/assets/js/components/dom.js';
import { openSheet } from '/assets/js/components/sheet.js';
import { dateLabel } from '/assets/js/components/date-label.js';
import { store } from '/assets/js/admin/store.js';
import { api } from '/assets/js/admin/api.js';
import { runAction, confirmSheet, applyOnline } from '/assets/js/admin/ui.js';
import * as model from '/assets/js/admin/schedule-model.js';
import { summary, loadSchedule } from '/assets/js/admin/tabs/schedule.js';

const MAX_RANGE_DAYS = 92;

const two = n => String(n).padStart(2, '0');

export function todayIso() {
  const d = new Date();
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`;
}

function clockNow() {
  const d = new Date();
  return `${two(d.getHours())}:${two(d.getMinutes())}`;
}

function field(label, attrs) {
  const input = el('input', { class: 'field', ...attrs });
  return { input, node: el('label', { class: 'sched-field' }, el('span', { class: 'field-label' }, label), input) };
}

function valueFields(values) {
  const minutes = field(t('admin.editor.minutes'),
    { type: 'number', inputmode: 'numeric', min: 1, max: 1440, step: 1, value: values.dailyMinutes });
  const start = field(t('admin.editor.from'), { type: 'time', value: values.scheduleStart });
  const end = field(t('admin.editor.until'), { type: 'time', value: values.scheduleEnd });
  return {
    node: el('div', { class: 'sched-fields' }, minutes.node, start.node, end.node),
    read: () => ({
      dailyMinutes: minutes.input.value.trim() === '' ? NaN : Number(minutes.input.value),
      scheduleStart: start.input.value,
      scheduleEnd: end.input.value
    }),
    write(next) {
      minutes.input.value = next.dailyMinutes;
      start.input.value = next.scheduleStart;
      end.input.value = next.scheduleEnd;
    }
  };
}

function valueProblem(values) {
  const invalid = model.validate({ base: values, days: [] });
  if (!invalid) return '';
  return invalid.kind === 'minutes' ? t('error.exception.bad_minutes') : t('error.exception.bad_window');
}

// A sheet holding a form. submit() returns the message to show, or nothing.
function formSheet({ title, nodes, extra, submit }) {
  const error = el('p', { class: 'sched-error', role: 'alert', hidden: true });
  const show = message => {
    error.textContent = message || '';
    error.hidden = !message;
  };
  const sheet = openSheet({
    title,
    content: el('form', {
      class: 'sheet-stack', novalidate: true,
      onInput: () => show(''),
      onSubmit: async e => {
        e.preventDefault();
        show(await submit());
      }
    },
      nodes,
      error,
      el('div', { class: 'sheet-actions' },
        el('button', { type: 'submit', class: 'btn btn-primary btn-block', 'data-needs-pc': true }, t('common.save')),
        extra || null))
  });
  applyOnline(sheet.root);
  return sheet;
}

async function save({ sheet, key, run, doneMessage }) {
  if (await runAction({ key, run, doneMessage, failMessage: t('admin.fail.generic') })) sheet.close();
}

// openExceptionSheet({ userId, date, values, existingId?, onSaved, lookup? })
// With lookup(date) -> { values, existingId } the date can be changed in the sheet.
export function openExceptionSheet({ userId, date, values, existingId = null, onSaved, lookup }) {
  let current = date;
  let id = existingId;
  let typed = false;

  const picker = lookup ? field(t('admin.editor.date'), { type: 'date', min: todayIso(), value: date }) : null;
  const fields = valueFields(values);
  fields.node.addEventListener('input', () => { typed = true; });

  const remove = el('button', {
    type: 'button', class: 'btn btn-quiet btn-danger btn-block', 'data-needs-pc': true, hidden: !id,
    onClick: removeException
  }, t('admin.editor.remove_exception'));

  picker?.input.addEventListener('input', () => {
    current = picker.input.value;
    if (!current) return;
    const found = lookup(current);
    id = found.existingId;
    remove.hidden = !id;
    if (!typed) fields.write(found.values);
  });

  const sheet = formSheet({
    title: lookup ? t('admin.sched.add_exception') : t('admin.sched.exception_for', { date: dateLabel(date) }),
    nodes: [picker?.node, fields.node],
    extra: remove,
    submit() {
      const next = fields.read();
      if (!current || current < todayIso()) return t('admin.exceptions.pick_date');
      const problem = valueProblem(next);
      if (problem) return problem;
      const day = current;
      save({
        sheet,
        key: `schedule-exception-add:${userId}`,
        run: async () => {
          await api('/api/admin/schedule-exception', { body: { userId, date: day, ...next } });
          await onSaved?.();
        },
        doneMessage: t('admin.editor.exception_added', { date: dateLabel(day) })
      });
    }
  });

  async function removeException() {
    const label = dateLabel(current);
    const target = id;
    const confirmed = await confirmSheet({
      title: t('admin.editor.remove_exception'),
      body: t('admin.editor.remove_confirm', { date: label }),
      confirmLabel: t('admin.editor.remove'),
      danger: true,
      needsPc: true
    });
    if (!confirmed) return;
    save({
      sheet,
      key: `schedule-exception:${target}`,
      run: async () => {
        await api(`/api/admin/schedule-exception?id=${encodeURIComponent(target)}`, { method: 'DELETE' });
        await onSaved?.();
      },
      doneMessage: t('admin.editor.exception_removed', { date: label })
    });
  }
}

// School holiday: the same values on every date of a range.
export function openRangeSheet({ userId, values, onSaved }) {
  const from = field(t('admin.sched.range_from'), { type: 'date', min: todayIso(), value: todayIso() });
  const to = field(t('admin.sched.range_to'), { type: 'date', min: todayIso() });
  const fields = valueFields(values);
  let asking = false;

  const sheet = formSheet({
    title: t('admin.sched.preset_range'),
    nodes: [el('div', { class: 'sched-fields sched-range-dates' }, from.node, to.node), fields.node],
    async submit() {
      const first = from.input.value;
      const last = to.input.value;
      if (!first || !last) return t('admin.exceptions.pick_date');
      if (first < todayIso() || last < first) return t('error.exception.bad_date');
      if (last > model.addDays(first, MAX_RANGE_DAYS - 1)) return t('error.exception.range');
      const next = fields.read();
      const problem = valueProblem(next);
      if (problem) return problem;
      if (asking) return;

      asking = true;
      try {
        const schedule = await loadSchedule(userId);
        const replaced = (schedule.upcomingExceptions || []).filter(e => e.date >= first && e.date <= last).length;
        if (replaced && !await confirmSheet({
          title: t('admin.sched.replace_title'),
          body: tn(replaced, 'admin.sched.replace_body_one', 'admin.sched.replace_body'),
          confirmLabel: t('admin.sched.replace'),
          needsPc: true
        })) return;
      } catch (e) {
        console.error(e);
        return t('admin.fail.generic');
      } finally {
        asking = false;
      }

      save({
        sheet,
        key: `schedule-range:${userId}`,
        run: async () => {
          await api('/api/admin/schedule-exception/range', { body: { userId, from: first, to: last, ...next } });
          await onSaved?.();
        },
        doneMessage: t('admin.sched.range_saved', { from: dateLabel(first), to: dateLabel(last) })
      });
    }
  });
}

// "Today until …": the end is picked, the allowance follows from it.
export function openUntilSheet({ userId, schedule, onSaved }) {
  const compute = (answer, end) => {
    const day = model.effectiveFor(answer, todayIso());
    const child = store.data?.children?.find(c => c.userId === userId);
    // Without a limit today there is no used-up allowance to make up for.
    const usage = {
      usedMinutes: child?.usedMinutes ?? 0,
      totalAllowed: child?.hasLimit ? child.totalAllowed : day.dailyMinutes
    };
    return { day, values: model.untilPreset(day, usage, clockNow(), end) };
  };

  const until = field(t('admin.sched.until_time'),
    { type: 'time', value: model.effectiveFor(schedule, todayIso()).scheduleEnd });
  const preview = el('p', { class: 'sheet-note', 'aria-live': 'polite' });
  const invalid = day => t('admin.sched.until_invalid', { start: day.scheduleStart });
  const paint = () => {
    const { day, values } = compute(schedule, until.input.value);
    preview.textContent = values ? t('admin.sched.until_result', { summary: summary(values) }) : invalid(day);
  };
  until.input.addEventListener('input', paint);
  paint();

  const sheet = formSheet({
    title: t('admin.sched.preset_until'),
    nodes: [until.node, preview],
    submit() {
      const end = until.input.value;
      const { day, values } = compute(schedule, end);
      if (!values) return invalid(day);
      const date = todayIso();
      save({
        sheet,
        key: `schedule-exception-add:${userId}`,
        run: async () => {
          // Fresh numbers: the sheet may have been open while the child kept playing.
          const [answer] = await Promise.all([loadSchedule(userId), store.refresh()]);
          const fresh = compute(answer, end).values;
          if (!fresh) throw new Error('the chosen time has passed');
          await api('/api/admin/schedule-exception', { body: { userId, date, ...fresh } });
          await onSaved?.();
        },
        doneMessage: t('admin.editor.exception_added', { date: dateLabel(date) })
      });
    }
  });
}
