import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createStore, syncAfter, loadOlder } from '../../server/internal/chat/ui/assets/js/store.js';
import { createOutbox } from '../../server/internal/chat/ui/assets/js/outbox.js';

function mem() {
  const m = new Map();
  return {
    async getAll() { return [...m.values()].map((v) => ({ ...v })); },
    async put(i) { m.set(i.clientId, { ...i }); },
    async remove(id) { m.delete(id); },
    async clear() { m.clear(); },
  };
}
function setup() {
  let n = 0;
  const outbox = createOutbox(mem(), { makeId: () => 'cid-' + String(++n).padStart(8, '0') });
  const store = createStore({ outbox });
  store.applyReady({ t: 'ready', me: { personId: 1, role: 'child', name: 'A' }, convs: [{ id: 7, kind: 'direct', title: 'x', unread: 0, lastMsgId: 0, members: [{ personId: 1, mode: 'participant' }, { personId: 2, mode: 'participant' }] }], pcOnline: true });
  return { store, outbox };
}
const msg = (id, extra = {}) => ({ id, conv: 7, sender: 2, kind: 'text', body: 'm' + id, createdAt: 1000 + id, ...extra });

test('ready keeps unknown fields as meta for hooks', () => {
  const { store } = setup();
  assert.equal(store.meta().pcOnline, true);
});

test('optimistic send appears once and is replaced by the ack (same clientId)', async () => {
  const { store } = setup();
  const item = await store.send({ conv: 7, kind: 'text', body: 'halo' });
  assert.equal(store.thread(7).length, 1);
  assert.equal(store.thread(7)[0].state, 'pending');
  store.delivered(item.clientId, 7, msg(10, { sender: 1, body: 'halo' }));
  const t = store.thread(7);
  assert.equal(t.length, 1);
  assert.equal(t[0].id, 10);
  assert.ok(!t[0].local);
});

test('a msg frame carrying the clientId also replaces the local row', async () => {
  const { store } = setup();
  const item = await store.send({ conv: 7, kind: 'text', body: 'halo' });
  store.acked(item.clientId, 7, { id: 10 });
  assert.equal(store.thread(7)[0].state, 'acked');
  store.applyMsg(7, msg(10, { sender: 1, body: 'halo', clientId: item.clientId }));
  assert.equal(store.thread(7).length, 1);
  assert.equal(store.thread(7)[0].id, 10);
});

test('a failed send stays with a retry state', async () => {
  const { store, outbox } = setup();
  const item = await store.send({ conv: 7, kind: 'text', body: 'halo' });
  await outbox.flush(async () => { throw { code: 'forbidden' }; });
  await store.refreshLocals();
  const l = store.thread(7)[0];
  assert.equal(l.state, 'failed');
  assert.equal(l.error, 'forbidden');
  await store.retry(item.clientId);
  assert.equal(store.thread(7)[0].state, 'pending');
  await store.discard(item.clientId);
  assert.equal(store.thread(7).length, 0);
});

test('duplicate msg frames do not double and count unread once', () => {
  const { store } = setup();
  store.applyMsg(7, msg(5));
  store.applyMsg(7, msg(5));
  assert.equal(store.thread(7).length, 1);
  assert.equal(store.conv(7).unread, 1);
});

test('my own message never counts as unread; a tombstone replaces the text', () => {
  const { store } = setup();
  store.applyMsg(7, msg(5, { sender: 1 }));
  assert.equal(store.conv(7).unread, 0);
  store.applyMsg(7, { id: 5, conv: 7, sender: 1, kind: 'text', createdAt: 1005, deleted: true });
  assert.equal(store.thread(7)[0].deleted, true);
  store.applyMsg(7, msg(5, { sender: 1 })); // an older copy cannot bring the text back as not deleted
  assert.equal(store.thread(7)[0].deleted, true);
});

test('reconnect after= merges in order and pages', async () => {
  const { store } = setup();
  store.applyMsgs(7, [msg(1), msg(2)], { more: false });
  const pages = [
    { msgs: [msg(5), msg(6)], more: true },
    { msgs: [msg(7)], more: false },
  ];
  const calls = [];
  const api = { async msgs(conv, q) { calls.push(q); return pages.shift(); } };
  store.applyMsg(7, msg(4)); // a live frame got there first
  await syncAfter(api, store, 7);
  assert.deepEqual(store.thread(7).map((m) => m.id), [1, 2, 4, 5, 6, 7]);
  assert.deepEqual(calls.map((q) => q.after), [4, 6]); // paged on from the newest known id
});

test('first open loads the newest page; older pages keep order', async () => {
  const { store } = setup();
  const api = {
    async msgs(conv, q) {
      if (q.before) return { msgs: [msg(1), msg(2)], more: false };
      return { msgs: [msg(3), msg(4)], more: true };
    },
  };
  await syncAfter(api, store, 7);
  assert.equal(store.conv(7).more, true);
  await loadOlder(api, store, 7);
  assert.deepEqual(store.thread(7).map((m) => m.id), [1, 2, 3, 4]);
  assert.equal(store.conv(7).more, false);
});

test('read marks never move back, and my own mark clears unread', () => {
  const { store } = setup();
  store.applyMsg(7, msg(5));
  store.applyRead({ conv: 7, by: 2, upTo: 5 });
  store.applyRead({ conv: 7, by: 2, upTo: 3 });
  assert.equal(store.conv(7).reads[2], 5);
  assert.equal(store.markRead(7), 5);
  assert.equal(store.conv(7).unread, 0);
  assert.equal(store.markRead(7), 0);
});

test('observers never produce a read mark or unread', () => {
  const { store } = setup();
  store.applyReady({ t: 'ready', me: { personId: 9, role: 'admin' }, convs: [{ id: 8, kind: 'direct', unread: 0, lastMsgId: 0, members: [{ personId: 9, mode: 'observer' }] }] });
  store.applyMsg(8, { id: 1, conv: 8, sender: 2, kind: 'text', body: 'x', createdAt: 1 });
  assert.equal(store.conv(8).unread, 0);
  assert.equal(store.markRead(8), 0);
});

test('card frame updates the card state on the message', () => {
  const { store } = setup();
  store.applyMsg(7, msg(6, { kind: 'card' }));
  store.applyCard({ conv: 7, msgId: 6, card: { kind: 'extra_time', state: 'approved', payload: {} } });
  assert.equal(store.find(7, 6).card.state, 'approved');
});
