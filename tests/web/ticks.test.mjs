import { test } from 'node:test';
import assert from 'node:assert/strict';
import { receipt } from '../../server/internal/chat/ui/assets/js/ticks.js';

const mem = (id, mode = 'participant') => ({ personId: id, mode });

test('direct chat: Dibaca when the other person read it', () => {
  const members = [mem(1), mem(2)];
  assert.equal(receipt({ msg: { id: 5, sender: 1 }, members, reads: {}, meId: 1 }).state, 'sent');
  assert.deepEqual(receipt({ msg: { id: 5, sender: 1 }, members, reads: { 2: 4 }, meId: 1 }).state, 'sent');
  const r = receipt({ msg: { id: 5, sender: 1 }, members, reads: { 2: 5 }, meId: 1 });
  assert.equal(r.state, 'read');
  assert.equal(r.key, 'chat.read');
});

test('group: Dibaca n/m for 0..N readers', () => {
  const members = [mem(1), mem(2), mem(3), mem(4)];
  const msg = { id: 9, sender: 1 };
  assert.equal(receipt({ msg, members, reads: {}, meId: 1 }).state, 'sent');
  const one = receipt({ msg, members, reads: { 2: 9 }, meId: 1 });
  assert.deepEqual([one.key, one.n, one.m], ['chat.read_n', 1, 3]);
  const two = receipt({ msg, members, reads: { 2: 12, 3: 9 }, meId: 1 });
  assert.deepEqual([two.key, two.n, two.m], ['chat.read_n', 2, 3]);
  const all = receipt({ msg, members, reads: { 2: 9, 3: 9, 4: 10 }, meId: 1 });
  assert.equal(all.key, 'chat.read');
});

test('observers are excluded from the count', () => {
  const members = [mem(1), mem(2), mem(9, 'observer')];
  const r = receipt({ msg: { id: 3, sender: 1 }, members, reads: { 9: 99 }, meId: 1 });
  assert.equal(r.state, 'sent');
  assert.equal(r.m, 1);
  assert.equal(receipt({ msg: { id: 3, sender: 1 }, members, reads: { 2: 3 }, meId: 1 }).key, 'chat.read');
});

test('nobody else in the conversation: just sent', () => {
  assert.equal(receipt({ msg: { id: 1, sender: 1 }, members: [mem(1)], reads: {}, meId: 1 }).state, 'sent');
});
