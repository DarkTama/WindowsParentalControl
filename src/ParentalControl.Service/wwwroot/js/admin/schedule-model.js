// Weekly schedule draft. Pure: imports nothing and never mutates its input.
//
// draft = { base: { dailyMinutes, scheduleStart, scheduleEnd },
//           days: [{ dayOfWeek, isCustom, dailyMinutes, scheduleStart, scheduleEnd }] }
// days keep the server's Monday-first order. A day that is not custom always mirrors base.
// dailyMinutes is NaN while its field is blank; times are "HH:mm" or "".

const MAX_MINUTES = 1440;
const PRESETS = {
  school: { days: [1, 2, 3, 4, 5], values: { dailyMinutes: 90, scheduleStart: '15:00', scheduleEnd: '20:00' } },
  weekend: { days: [6, 0], values: { dailyMinutes: 240, scheduleStart: '08:00', scheduleEnd: '22:00' } }
};

const values = ({ dailyMinutes, scheduleStart, scheduleEnd }) => ({ dailyMinutes, scheduleStart, scheduleEnd });

function mapDays(draft, fn) {
  return { base: draft.base, days: draft.days.map(fn) };
}

export function fromResponse(data) {
  return {
    base: {
      dailyMinutes: data.baseDailyMinutes,
      scheduleStart: data.baseScheduleStart,
      scheduleEnd: data.baseScheduleEnd
    },
    days: data.days.map(d => ({ dayOfWeek: d.dayOfWeek, isCustom: !!d.isCustom, ...values(d) }))
  };
}

export function setBase(draft, patch) {
  const base = { ...draft.base, ...patch };
  return { base, days: draft.days.map(d => d.isCustom ? d : { ...d, ...base }) };
}

export function setDay(draft, dayOfWeek, patch) {
  return mapDays(draft, d => d.dayOfWeek === dayOfWeek ? { ...d, ...patch } : d);
}

export function setCustom(draft, dayOfWeek, on) {
  return setDay(draft, dayOfWeek, on ? { isCustom: true } : { isCustom: false, ...draft.base });
}

export function stepMinutes(draft, dayOfWeek, delta) {
  return mapDays(draft, d => {
    if (d.dayOfWeek !== dayOfWeek) return d;
    const from = Number.isFinite(d.dailyMinutes) ? d.dailyMinutes : 0;
    return { ...d, dailyMinutes: Math.min(MAX_MINUTES, Math.max(1, Math.round(from + delta))) };
  });
}

export function applyPreset(draft, name) {
  if (name === 'reset') return mapDays(draft, d => ({ ...d, isCustom: false, ...draft.base }));
  const preset = PRESETS[name];
  if (!preset) return draft;
  return mapDays(draft, d => preset.days.includes(d.dayOfWeek) ? { ...d, isCustom: true, ...preset.values } : d);
}

function problem({ dailyMinutes, scheduleStart, scheduleEnd }) {
  if (!Number.isInteger(dailyMinutes) || dailyMinutes < 1 || dailyMinutes > MAX_MINUTES) return 'minutes';
  if (!scheduleStart || !scheduleEnd || scheduleStart >= scheduleEnd) return 'window';
  return null;
}

// The server silently skips an invalid custom day, so this must catch every one.
export function validate(draft) {
  const baseKind = problem(draft.base);
  if (baseKind) return { kind: baseKind, dayOfWeek: null };
  for (const day of draft.days) {
    const kind = day.isCustom && problem(day);
    if (kind) return { kind, dayOfWeek: day.dayOfWeek };
  }
  return null;
}

export function isDirty(a, b) {
  const key = d => JSON.stringify([values(d.base), d.days.map(x => [x.dayOfWeek, x.isCustom, values(x)])]);
  return key(a) !== key(b);
}

export function toPayload(userId, draft) {
  return {
    userId,
    baseDailyMinutes: draft.base.dailyMinutes,
    baseScheduleStart: draft.base.scheduleStart,
    baseScheduleEnd: draft.base.scheduleEnd,
    days: draft.days.map(d => ({ ...d }))
  };
}
