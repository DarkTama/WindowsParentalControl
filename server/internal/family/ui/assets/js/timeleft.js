// What the child sees about time: the remaining minutes counting down on the phone,
// or "per HH:mm" when the number is old or the PC is off. Pure, so node tests load it.

// A snapshot younger than this may count down locally; older ones are printed with their time.
export const FRESH_SECONDS = 120;

const pad2 = (n) => String(n).padStart(2, '0');

// hhmm formats a unix time (seconds) as HH:mm in the viewer's local time.
export function hhmm(unixSec) {
  const d = new Date(Number(unixSec) * 1000);
  return pad2(d.getHours()) + ':' + pad2(d.getMinutes());
}

// localDate gives YYYY-MM-DD for a Date (default now) in the viewer's time zone.
export function localDate(date = new Date()) {
  return date.getFullYear() + '-' + pad2(date.getMonth() + 1) + '-' + pad2(date.getDate());
}

// remainingView decides how to show the remaining time.
//   pcOnline false, no asOf, or snapshot older than FRESH_SECONDS → static "per HH:mm".
//   the day changed since the snapshot's date → static (the number belongs to yesterday).
//   otherwise → countdown from remainingMin, minus the seconds since asOf, never below 0.
// nowSec is unix seconds; snapshotDate/currentDate are YYYY-MM-DD for the same day.
export function remainingView({ remainingMin, asOf, nowSec, pcOnline, snapshotDate, currentDate }) {
  const min = Number(remainingMin);
  if (!Number.isFinite(min)) return { mode: 'none' };
  if (!pcOnline || !asOf) return { mode: 'static', asOfHM: asOf ? hhmm(asOf) : null };
  const age = Math.max(0, Number(nowSec) - Number(asOf));
  if (age >= FRESH_SECONDS) return { mode: 'static', asOfHM: hhmm(asOf) };
  if (snapshotDate && currentDate && snapshotDate !== currentDate) {
    return { mode: 'static', asOfHM: hhmm(asOf) };
  }
  const seconds = Math.max(0, Math.floor(min * 60 - age));
  return { mode: 'countdown', seconds };
}

// countdownParts turns seconds into the parts for "{h} j {m} m" style text.
// The i18n key is fam.time.hm when there are hours, else fam.time.m.
export function countdownParts(seconds) {
  const s = Math.max(0, Math.floor(Number(seconds) || 0));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (h > 0) return { key: 'fam.time.hm', vars: { h: String(h), m: pad2(m) } };
  // a child with 20 seconds left still sees "1 m", never "0 m"
  return { key: 'fam.time.m', vars: { m: String(Math.max(m, s > 0 ? 1 : 0)) } };
}

// weekRows prepares the week list for display, oldest first, marking today.
export function weekRows(week, todayDate) {
  if (!Array.isArray(week)) return [];
  return week
    .filter((d) => d && typeof d.date === 'string')
    .slice()
    .sort((a, b) => (a.date < b.date ? -1 : a.date > b.date ? 1 : 0))
    .map((d) => ({
      date: d.date,
      isToday: d.date === todayDate,
      minutes: Number(d.minutes) || 0,
      start: d.start || '',
      end: d.end || '',
      isException: Boolean(d.isException),
    }));
}
