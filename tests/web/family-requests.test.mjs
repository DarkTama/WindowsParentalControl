// Run: node --test tests/web/family-requests.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { historyItems, pendingCount, pollDue } from '../../server/internal/family/ui/assets/js/requests.js';
import { makeApi } from '../../server/internal/family/ui/assets/js/api.js';

const lines = [
  { cardId: 1, kind: 'extra_time', state: 'approved', payload: { minutes: 15 }, createdAt: 100, updatedAt: 150 },
  { cardId: 2, kind: 'day_off', state: 'queued', payload: { reason: 'sakit' }, createdAt: 300, updatedAt: 300 },
  { cardId: 3, kind: 'extra_time', state: 'declined', payload: { declineReason: 'no' }, createdAt: 200, updatedAt: 250 },
  { cardId: 4, kind: 'link', state: 'pending', payload: {}, createdAt: 400, updatedAt: 400 },
  { cardId: 0, kind: 'turn', state: 'pending', payload: {}, createdAt: 500, updatedAt: 500 },
];

test('history: newest first, link cards and junk left out', () => {
  const items = historyItems(lines);
  assert.deepEqual(items.map((x) => x.payload.cardId), [2, 3, 1]);
  assert.deepEqual(historyItems(null), []);
});

test('an ask queued while the PC was off shows as pending and says why', () => {
  const [first] = historyItems(lines);
  assert.equal(first.payload.state, 'pending');
  assert.equal(first.queued, true);
  assert.equal(historyItems(lines)[1].queued, false);
  assert.equal(pendingCount(lines), 1);
});

test('the card payload keeps the ask details renderCard reads', () => {
  const item = historyItems(lines).find((x) => x.payload.cardId === 1);
  assert.equal(item.payload.minutes, 15);
  assert.equal(item.payload.kind, 'extra_time');
  assert.equal(item.when, 150);
});

test('the request list is one GET to /api/fam/requests', async () => {
  const calls = [];
  const api = makeApi(async (url, init) => {
    calls.push([url, init.method]);
    return { status: 200, json: async () => ({ requests: lines }) };
  });
  const res = await api.requests();
  assert.deepEqual(calls, [['/api/fam/requests', 'GET']]);
  assert.equal(res.body.requests.length, lines.length);
});

test('polling without a socket: only while the tab is shown, the page visible and the data old enough', () => {
  const base = { shown: true, visible: true, lastAt: 0, now: 30000, everyMs: 30000 };
  assert.equal(pollDue(base), true);
  assert.equal(pollDue({ ...base, now: 29999 }), false);
  assert.equal(pollDue({ ...base, shown: false }), false);
  assert.equal(pollDue({ ...base, visible: false }), false);
});
