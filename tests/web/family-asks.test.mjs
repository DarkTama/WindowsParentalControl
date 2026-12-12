// Run: node --test tests/web/family-asks.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  buildAsk, errorKey, newClientId, queuedAnswer, isDate, ASK_KINDS, ERROR_KEYS,
} from '../../server/internal/family/ui/assets/js/asks.js';

const CID = 'a'.repeat(32);

test('every ask kind is one of the four the server accepts', () => {
  assert.deepEqual([...ASK_KINDS], ['extra_time', 'schedule', 'day_off', 'turn']);
});

test('an extension ask carries the client id, kind and minutes', () => {
  const r = buildAsk('extra_time', { minutes: '30', reason: '  PR  ' }, CID);
  assert.deepEqual(r, { ok: true, body: { clientId: CID, kind: 'extra_time', minutes: 30, reason: 'PR' } });
});

test('a schedule ask needs minutes and a start before the end', () => {
  const ok = buildAsk('schedule', { minutes: 120, start: '09:00', end: '17:00' }, CID);
  assert.equal(ok.ok, true);
  assert.equal(ok.body.start, '09:00');
  assert.equal(buildAsk('schedule', { minutes: 120, start: '17:00', end: '09:00' }, CID).key, 'fam.err.timeWindow');
  assert.equal(buildAsk('schedule', { minutes: 0, start: '08:00', end: '09:00' }, CID).key, 'fam.err.minutesRange');
});

test('a day off ask needs a real date', () => {
  assert.equal(buildAsk('day_off', { targetDate: '2026-12-24' }, CID).body.targetDate, '2026-12-24');
  assert.equal(buildAsk('day_off', { targetDate: '2026-02-30' }, CID).key, 'fam.err.date');
  assert.equal(buildAsk('day_off', { targetDate: 'besok' }, CID).key, 'fam.err.date');
  assert.equal(isDate('2026-12-24'), true);
});

test('a turn ask sends only the kind and the client id', () => {
  assert.deepEqual(buildAsk('turn', {}, CID).body, { clientId: CID, kind: 'turn' });
});

test('a missing or short client id is refused before anything is sent', () => {
  assert.equal(buildAsk('turn', {}, undefined).key, 'error.bad_client_id');
  assert.equal(buildAsk('turn', {}, 'short').key, 'error.bad_client_id');
  assert.equal(buildAsk('nope', {}, CID).key, 'error.bad_kind');
});

test('reasons longer than 200 characters are refused', () => {
  assert.equal(buildAsk('turn', { reason: 'x'.repeat(201) }, CID).key, 'fam.err.reasonLong');
});

test('extra minutes above the family limit are refused on the phone too', () => {
  assert.equal(buildAsk('extra_time', { minutes: 481 }, CID).key, 'fam.err.minutesRange');
});

test('newClientId makes 32 hex characters from getRandomValues', () => {
  const fake = { getRandomValues: (a) => { for (let i = 0; i < a.length; i++) a[i] = i * 17; return a; } };
  const id = newClientId(fake);
  assert.match(id, /^[0-9a-f]{32}$/);
  assert.equal(id.length, 32);
});

test('server codes map to i18n keys; unknown codes never show raw', () => {
  assert.equal(errorKey('request.pending'), 'error.request_pending');
  assert.equal(errorKey('turn.pc_off'), 'error.turn_pc_off');
  assert.equal(errorKey('pc_offline'), 'error.pc_offline');
  assert.equal(errorKey('something.secret'), 'error.generic');
  assert.equal(errorKey(undefined), 'error.generic');
});

test('a queued answer is recognised', () => {
  assert.equal(queuedAnswer({ queued: true, seq: 3 }), true);
  assert.equal(queuedAnswer({ code: 'pc_offline' }), false);
  assert.equal(queuedAnswer(null), false);
});

test('every error key the page can show is listed', () => {
  assert.ok(ERROR_KEYS.includes('error.generic'));
  assert.ok(ERROR_KEYS.includes('error.turn_pc_off'));
});
