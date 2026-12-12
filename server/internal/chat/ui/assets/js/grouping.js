// Date separators and sender grouping, pure. Times are unix seconds from the
// server; day boundaries are taken in the configured zone (Asia/Jakarta), not
// the phone's, so the family sees the same "Hari ini" on every device.

export function dayKey(sec, tz) {
  const parts = new Intl.DateTimeFormat('en-CA', { timeZone: tz, year: 'numeric', month: '2-digit', day: '2-digit' }).formatToParts(new Date(sec * 1000));
  const g = (t) => parts.find((p) => p.type === t).value;
  return `${g('year')}-${g('month')}-${g('day')}`;
}

function dayNumber(key) {
  const [y, m, d] = key.split('-').map(Number);
  return Math.round(Date.UTC(y, m - 1, d) / 86400000);
}

// 'today' | 'yesterday' | 'date'
export function dayRelative(key, nowKey) {
  const diff = dayNumber(nowKey) - dayNumber(key);
  if (diff === 0) return 'today';
  if (diff === 1) return 'yesterday';
  return 'date';
}

// messages: thread items (server messages in id order, then local items).
// Local items carry createdAt in ms; they join the last day.
export function buildItems(messages, { tz = 'Asia/Jakarta', gapSec = 300, nowSec = Date.now() / 1000 } = {}) {
  const nowKey = dayKey(nowSec, tz);
  const out = [];
  let lastDay = null;
  let prev = null; // previous message entry
  for (const m of messages) {
    const sec = m.local ? Math.floor(m.createdAt / 1000) : m.createdAt;
    const key = dayKey(sec, tz);
    if (key !== lastDay) {
      out.push({ type: 'sep', key: 'sep-' + key, day: key, relative: dayRelative(key, nowKey), sec });
      lastDay = key;
      prev = null;
    }
    const system = m.sender === 0 && !m.local;
    const same = prev && !system && !prev.system && prev.msg.sender === m.sender && prev.msg.local === m.local && sec - prev.sec <= gapSec;
    const entry = { type: 'msg', key: m.local ? 'l-' + m.clientId : 'm-' + m.id, msg: m, sec, first: !same, last: true, system };
    if (same) prev.last = false;
    out.push(entry);
    prev = entry;
  }
  return out;
}
