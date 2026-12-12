// Run: node --test tests/web/family-timeleft.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  remainingView, countdownParts, weekRows, FRESH_SECONDS, localDate,
} from '../../server/internal/family/ui/assets/js/timeleft.js';

const now = 1796000000;
const base = { remainingMin: 95, asOf: now, nowSec: now, pcOnline: true, snapshotDate: '2026-12-12', currentDate: '2026-12-12' };

test('a fresh snapshot with the PC on counts down', () => {
  assert.deepEqual(remainingView(base), { mode: 'countdown', seconds: 95 * 60 });
  assert.deepEqual(remainingView({ ...base, nowSec: now + 30 }), { mode: 'countdown', seconds: 95 * 60 - 30 });
});

test('the countdown is never negative', () => {
  const v = remainingView({ ...base, remainingMin: 0, nowSec: now + 5 });
  assert.equal(v.mode, 'countdown');
  assert.equal(v.seconds, 0);
  const past = remainingView({ ...base, remainingMin: 1, nowSec: now + 100 });
  assert.equal(past.seconds, 0);
});

test('a snapshot older than two minutes is printed with its time, not counted', () => {
  assert.equal(FRESH_SECONDS, 120);
  const v = remainingView({ ...base, nowSec: now + 120 });
  assert.equal(v.mode, 'static');
  assert.match(v.asOfHM, /^\d{2}:\d{2}$/);
});

test('the PC off is static even with a fresh snapshot', () => {
  assert.equal(remainingView({ ...base, pcOnline: false }).mode, 'static');
  assert.equal(remainingView({ ...base, asOf: 0 }).mode, 'static');
});

test('a day rollover switches to static, the old number belongs to yesterday', () => {
  const v = remainingView({ ...base, snapshotDate: '2026-12-12', currentDate: '2026-12-13' });
  assert.equal(v.mode, 'static');
});

test('a non-number remaining value shows nothing', () => {
  assert.equal(remainingView({ ...base, remainingMin: 'abc' }).mode, 'none');
});

test('countdown text uses hours only when there are hours, and never shows 0 m with seconds left', () => {
  assert.deepEqual(countdownParts(95 * 60), { key: 'fam.time.hm', vars: { h: '1', m: '35' } });
  assert.deepEqual(countdownParts(20 * 60), { key: 'fam.time.m', vars: { m: '20' } });
  assert.deepEqual(countdownParts(20), { key: 'fam.time.m', vars: { m: '1' } });
  assert.deepEqual(countdownParts(0), { key: 'fam.time.m', vars: { m: '0' } });
  assert.deepEqual(countdownParts(-5), { key: 'fam.time.m', vars: { m: '0' } });
});

test('week rows are sorted, mark today and keep exceptions', () => {
  const rows = weekRows([
    { date: '2026-12-13', minutes: 180, start: '07:00', end: '21:00', isException: true },
    { date: '2026-12-12', minutes: 120, start: '07:00', end: '21:00', isException: false },
    null,
  ], '2026-12-12');
  assert.deepEqual(rows.map((r) => r.date), ['2026-12-12', '2026-12-13']);
  assert.equal(rows[0].isToday, true);
  assert.equal(rows[1].isException, true);
  assert.deepEqual(weekRows(undefined, '2026-12-12'), []);
});

test('localDate gives YYYY-MM-DD', () => {
  assert.match(localDate(new Date(2026, 11, 2, 10)), /^2026-12-02$/);
});
