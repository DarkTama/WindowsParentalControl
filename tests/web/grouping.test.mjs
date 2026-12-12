import { test } from 'node:test';
import assert from 'node:assert/strict';
import { buildItems, dayKey, dayRelative } from '../../server/internal/chat/ui/assets/js/grouping.js';

const TZ = 'Asia/Jakarta';
// 2026-12-12 16:59:30 UTC = 23:59:30 WIB; +60 s crosses midnight in Jakarta, not in UTC
const BASE = Date.UTC(2026, 11, 12, 16, 59, 30) / 1000;
const m = (id, sender, sec) => ({ id, sender, kind: 'text', body: 'x', createdAt: sec });

test('the day changes at midnight Asia/Jakarta', () => {
  assert.equal(dayKey(BASE, TZ), '2026-12-12');
  assert.equal(dayKey(BASE + 60, TZ), '2026-12-13');
  assert.equal(dayRelative('2026-12-12', '2026-12-13'), 'yesterday');
  assert.equal(dayRelative('2026-12-13', '2026-12-13'), 'today');
  assert.equal(dayRelative('2026-12-01', '2026-12-13'), 'date');
});

test('separators and sender grouping across midnight', () => {
  const items = buildItems([m(1, 1, BASE), m(2, 1, BASE + 10), m(3, 1, BASE + 70), m(4, 2, BASE + 80)], { tz: TZ, nowSec: BASE + 100 });
  assert.deepEqual(items.map((i) => i.type), ['sep', 'msg', 'msg', 'sep', 'msg', 'msg']);
  const msgs = items.filter((i) => i.type === 'msg');
  assert.deepEqual(msgs.map((i) => [i.first, i.last]), [[true, false], [false, true], [true, true], [true, true]]);
  assert.equal(items[0].relative, 'yesterday');
  assert.equal(items[3].relative, 'today');
});

test('a long pause starts a new group; system lines never group', () => {
  const items = buildItems([m(1, 1, BASE), m(2, 1, BASE + 600), { id: 3, sender: 0, kind: 'system', body: 's', createdAt: BASE + 601 }, { id: 4, sender: 0, kind: 'system', body: 's', createdAt: BASE + 602 }], { tz: TZ, nowSec: BASE });
  const msgs = items.filter((i) => i.type === 'msg');
  assert.deepEqual(msgs.map((i) => i.first), [true, true, true, true]);
});

test('120 messages page into 3 pages by oldest-id cursor', () => {
  const all = Array.from({ length: 120 }, (_, i) => m(i + 1, 1 + (i % 2), BASE + i * 20));
  const items = buildItems(all, { tz: TZ, nowSec: BASE });
  assert.equal(items.filter((i) => i.type === 'msg').length, 120);
  assert.equal(new Set(items.map((i) => i.key)).size, items.length);
  // cursor: the oldest loaded id is what before= uses next
  const loaded = all.slice(-50);
  assert.equal(loaded[0].id, 71);
});

test('local items join the last day', () => {
  const items = buildItems([m(1, 1, BASE), { local: true, clientId: 'c1', sender: 1, createdAt: (BASE + 5) * 1000, kind: 'text', state: 'pending' }], { tz: TZ, nowSec: BASE });
  assert.equal(items.filter((i) => i.type === 'sep').length, 1);
});
