// Quiet hours per child (admin Settings) and the check whether a time is inside them.
// Pure, so node tests load it. Children default to 21:30–06:30 on the server.

const HM_RE = /^([01]\d|2[0-3]):[0-5]\d$/;

export const DEFAULT_QUIET = Object.freeze({ from: '21:30', to: '06:30' });

function toMin(hm) {
  return Number(hm.slice(0, 2)) * 60 + Number(hm.slice(3, 5));
}

// inQuietHours is true when the minute of day falls inside [from, to). A window that
// crosses midnight (21:30–06:30) is handled. from === to means the window is off.
export function inQuietHours(hm, from, to) {
  if (!HM_RE.test(hm || '') || !HM_RE.test(from || '') || !HM_RE.test(to || '')) return false;
  const now = toMin(hm);
  const a = toMin(from);
  const b = toMin(to);
  if (a === b) return false;
  return a < b ? now >= a && now < b : now >= a || now < b;
}

// quietEntry validates one child's row from the admin form. An empty pair is passed
// through unchanged (the server skips it and keeps what it has). Returns { ok, value } or { ok: false, key }.
export function quietEntry(personId, from, to) {
  const id = Number(personId);
  if (!Number.isInteger(id) || id <= 0) return { ok: false, key: 'error.bad_person' };
  const f = String(from ?? '').trim();
  const t = String(to ?? '').trim();
  if (f === '' && t === '') return { ok: true, value: { personId: id, from: '', to: '' } };
  if (!HM_RE.test(f) || !HM_RE.test(t)) return { ok: false, key: 'fam.err.timeFormat' };
  if (f === t) return { ok: false, key: 'fam.err.timeWindow' };
  return { ok: true, value: { personId: id, from: f, to: t } };
}

// quietPayload validates every row and returns the quietDefaults array for the settings POST.
export function quietPayload(rows) {
  const out = [];
  for (const r of rows || []) {
    const res = quietEntry(r.personId, r.from, r.to);
    if (!res.ok) return res;
    out.push(res.value);
  }
  return { ok: true, value: out };
}
