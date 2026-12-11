// Run: node tests/web/schedule-model.test.mjs
import { readFile } from 'node:fs/promises';
import assert from 'node:assert/strict';

// The model imports nothing, so it loads through a data URL without a bundler or package.json.
const source = await readFile(new URL('../../src/ParentalControl.Service/wwwroot/js/admin/schedule-model.js', import.meta.url), 'utf8');
const model = await import('data:text/javascript,' + encodeURIComponent(source));

const day = { dailyMinutes: 120, scheduleStart: '08:00', scheduleEnd: '17:00' };
assert.equal(model.untilPreset(day, { usedMinutes: 100, totalAllowed: 120 }, '16:00', '21:00').dailyMinutes, 400);
assert.equal(model.untilPreset(day, { usedMinutes: 0, totalAllowed: 120 }, '16:00', '16:30').dailyMinutes, 120);
assert.equal(model.untilPreset(day, { usedMinutes: 100, totalAllowed: 150 }, '16:00', '21:00').dailyMinutes, 370);
assert.equal(model.untilPreset(day, { usedMinutes: 0, totalAllowed: 120 }, '07:00', '10:00').dailyMinutes, 120);
assert.equal(model.untilPreset(day, { usedMinutes: 0, totalAllowed: 120 }, '16:00', '16:00'), null);
assert.equal(model.untilPreset(day, { usedMinutes: 0, totalAllowed: 120 }, '06:00', '08:00'), null);
assert.deepEqual(model.untilPreset(day, { usedMinutes: 100, totalAllowed: 120 }, '16:00', '21:00'),
  { dailyMinutes: 400, scheduleStart: '08:00', scheduleEnd: '21:00' });

const siblings = [{ username: 'B', days: [{ dayOfWeek: 1, scheduleStart: '15:00', scheduleEnd: '20:00' }] }];
assert.deepEqual(model.overlaps({ dayOfWeek: 1, ...day }, siblings), [{ username: 'B', start: '15:00', end: '17:00' }]);
assert.deepEqual(model.overlaps({ dayOfWeek: 1, ...day, scheduleEnd: '15:00' }, siblings), []);
assert.deepEqual(model.overlaps({ dayOfWeek: 2, ...day }, siblings), []);
assert.deepEqual(model.overlaps({ dayOfWeek: 1, ...day, scheduleEnd: '' }, siblings), []);

const v = { dailyMinutes: 240, scheduleStart: '08:00', scheduleEnd: '22:00' };
const groups = model.groupExceptions([
  { id: 1, date: '2026-12-31', ...v }, { id: 2, date: '2027-01-01', ...v }, { id: 3, date: '2027-01-03', ...v }]);
assert.deepEqual(groups.map(g => [g.from, g.to, g.ids]), [['2026-12-31', '2027-01-01', [1, 2]], ['2027-01-03', '2027-01-03', [3]]]);
assert.equal(model.groupExceptions([{ id: 1, date: '2026-12-31', ...v }, { id: 2, date: '2027-01-01', ...v, dailyMinutes: 60 }]).length, 2);

const schedule = {
  hasLimit: true, days: [{ dayOfWeek: 4, ...day }, { dayOfWeek: 6, ...v }],
  upcomingExceptions: [{ id: 9, date: '2026-12-31', dailyMinutes: 60, scheduleStart: '09:00', scheduleEnd: '10:00' }]
};
assert.equal(model.effectiveFor(schedule, '2026-12-31').exceptionId, 9);   // a Thursday
assert.equal(model.effectiveFor(schedule, '2026-12-24').dailyMinutes, 120);
assert.equal(model.effectiveFor(schedule, '2026-12-24').exceptionId, null);
assert.equal(model.holidayValues(schedule).dailyMinutes, 240);
assert.deepEqual(model.holidayValues({ hasLimit: false, days: [{ dayOfWeek: 6, isCustom: false, ...day }] }), v);

assert.equal(model.addDays('2026-12-31', 1), '2027-01-01');
assert.equal(model.addDays('2027-01-01', -1), '2026-12-31');
