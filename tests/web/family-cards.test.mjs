// Run: node --test tests/web/family-cards.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  cardButtons, stateChip, cardDetail, partialError, reasonError, decideBody, cardTitleKey, CARD_STATES,
} from '../../server/internal/family/ui/assets/js/cards.js';

const ADMIN = { role: 'admin', pcOnline: true };
const card = (kind, state, payload = {}) => ({ kind, state, payload });

test('every card state has a chip key and a tone', () => {
  for (const s of CARD_STATES) {
    const c = stateChip(s);
    assert.equal(c.key, 'fam.state.' + s);
    assert.ok(['neutral', 'pending', 'ok', 'bad'].includes(c.tone), s);
  }
  assert.equal(stateChip('weird').key, 'fam.state.unknown');
});

test('a pending extension shows approve, partly and decline for the admin', () => {
  const labels = cardButtons(card('extra_time', 'pending'), ADMIN).map((b) => b.action);
  assert.deepEqual(labels, ['approve', 'partial', 'decline']);
});

test('a turn card has no partial button', () => {
  const labels = cardButtons(card('turn', 'pending'), ADMIN).map((b) => b.action);
  assert.deepEqual(labels, ['approve', 'decline']);
});

test('a schedule card has partial too', () => {
  const labels = cardButtons(card('schedule', 'pending'), ADMIN).map((b) => b.action);
  assert.ok(labels.includes('partial'));
});

test('with the PC off the PC-bound buttons are disabled with the PC-off reason', () => {
  const buttons = cardButtons(card('extra_time', 'pending'), { role: 'admin', pcOnline: false });
  assert.equal(buttons.length, 3);
  for (const b of buttons) {
    assert.equal(b.enabled, false);
    assert.equal(b.reason, 'fam.card.pcOff');
  }
});

test('a link card is decided on the VPS, so it stays enabled with the PC off', () => {
  const buttons = cardButtons(card('link', 'pending', { replacesOld: true }), { role: 'admin', pcOnline: false });
  assert.deepEqual(buttons.map((b) => b.enabled), [true, true]);
  assert.equal(buttons[0].key, 'fam.card.replace');
});

test('children and final states get no buttons', () => {
  assert.deepEqual(cardButtons(card('extra_time', 'pending'), { role: 'child', pcOnline: true }), []);
  assert.deepEqual(cardButtons(card('extra_time', 'approved'), ADMIN), []);
  assert.deepEqual(cardButtons(card('extra_time', 'queued'), ADMIN), []);
});

test('card titles and detail are read from the payload', () => {
  assert.equal(cardTitleKey('schedule'), 'fam.card.kind.schedule');
  assert.equal(cardTitleKey('nope'), 'fam.card.kind.unknown');
  const d = cardDetail(card('schedule', 'pending', { minutes: 90, start: '09:00', end: '18:00', reason: 'ujian', start2: 'x' }));
  assert.equal(d.minutes, 90);
  assert.equal(d.start, '09:00');
  assert.equal(d.end, '18:00');
  assert.equal(d.reason, 'ujian');
  assert.equal(cardDetail(card('turn', 'pending', { start: '9:00' })).start, null);
});

test('partial extension: 1 to asked minutes only', () => {
  assert.equal(partialError('extra_time', { minutes: 15, asked: 30 }), null);
  assert.equal(partialError('extra_time', { minutes: 31, asked: 30 }), 'fam.err.minutesRange');
  assert.equal(partialError('extra_time', { minutes: 0, asked: 30 }), 'fam.err.minutesRange');
  assert.equal(partialError('extra_time', { minutes: 2.5, asked: 30 }), 'fam.err.minutesRange');
});

test('partial schedule: 1 to 480 minutes and start before end', () => {
  assert.equal(partialError('schedule', { minutes: 90, start: '09:00', end: '18:00' }), null);
  assert.equal(partialError('schedule', { minutes: 481, start: '09:00', end: '18:00' }), 'fam.err.minutesRange');
  assert.equal(partialError('schedule', { minutes: 90, start: '18:00', end: '09:00' }), 'fam.err.timeWindow');
  assert.equal(partialError('schedule', { minutes: 90, start: '9:00', end: '18:00' }), 'fam.err.timeWindow');
  assert.equal(partialError('day_off', { minutes: 90 }), 'fam.err.unsupported');
});

test('decline reason is free text of at most 200 characters after trimming', () => {
  assert.equal(reasonError('  ok  '), null);
  assert.equal(reasonError('a'.repeat(200)), null);
  assert.equal(reasonError('a'.repeat(201)), 'fam.err.reasonLong');
});

test('decideBody sends only the fields the action uses', () => {
  assert.deepEqual(decideBody('approve', { minutes: 5 }), { action: 'approve' });
  assert.deepEqual(decideBody('decline', { reason: ' sudah tidur ' }), { action: 'decline', reason: 'sudah tidur' });
  assert.deepEqual(decideBody('decline', {}), { action: 'decline' });
  assert.deepEqual(decideBody('partial', { kind: 'extra_time', minutes: '15', start: '09:00', end: '10:00' }),
    { action: 'partial', minutes: 15 });
  assert.deepEqual(decideBody('partial', { kind: 'schedule', minutes: '90', start: '09:00', end: '18:00' }),
    { action: 'partial', minutes: 90, start: '09:00', end: '18:00' });
  assert.equal(decideBody('explode', {}), null);
});

test('a superseded link card is final: a neutral chip and no buttons', async () => {
  const { stateChip: chip, cardButtons: buttons, CARD_STATES: states } = await import('../../server/internal/family/ui/assets/js/cards.js');
  assert.ok(states.includes('superseded'));
  assert.deepEqual(chip('superseded'), { key: 'fam.state.superseded', tone: 'neutral' });
  assert.deepEqual(buttons({ kind: 'link', state: 'superseded', payload: {} }, { role: 'admin', pcOnline: true }), []);
});

test('a link card shows when the phone was scanned', async () => {
  const { cardDetail: detail, formatLinkedAt: fmt } = await import('../../server/internal/family/ui/assets/js/cards.js');
  assert.equal(detail({ payload: { linkedAt: 1797069600 } }).linkedAt, 1797069600);
  assert.equal(detail({ payload: {} }).linkedAt, null);
  assert.equal(detail({ payload: { linkedAt: 'x' } }).linkedAt, null);
  assert.equal(fmt(null, 'en'), '');
  assert.match(fmt(1797069600, 'en'), /2026/);
  // two scans a minute apart read differently
  assert.notEqual(fmt(1797069600, 'en'), fmt(1797069600 + 3600, 'en'));
});
