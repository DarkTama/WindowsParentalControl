import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createStore } from '../../server/internal/chat/ui/assets/js/store.js';
import { createOutbox, idbStorage } from '../../server/internal/chat/ui/assets/js/outbox.js';

function mem() {
  const m = new Map();
  return {
    async getAll() { return [...m.values()].map((v) => ({ ...v })); },
    async put(i) { m.set(i.clientId, { ...i }); },
    async remove(id) { m.delete(id); },
    async clear() { m.clear(); },
  };
}
function make(storage = mem(), start = 0) {
  let n = start;
  const clock = { t: 1_700_000_000_000 };
  const outbox = createOutbox(storage, { now: () => clock.t, makeId: () => 'cid-' + String(++n).padStart(8, '0') });
  const store = createStore({ outbox });
  store.applyReady({ t: 'ready', me: { personId: 1, role: 'child' }, convs: [{ id: 7, kind: 'direct', members: [] }, { id: 8, kind: 'group', members: [] }] });
  return { store, outbox, clock };
}
// the page's sender, minus the network
async function flush(store, outbox, send) {
  await outbox.flush(async (item) => {
    store.setLocalState(item.clientId, 'sending');
    const res = await send(item);
    store.delivered(item.clientId, item.conv, res && res.msg);
  });
  await store.refreshLocals();
}

test('offline send shows a clock item at the right place', async () => {
  const { store } = make();
  store.applyMsgs(7, [{ id: 1, conv: 7, sender: 2, kind: 'text', body: 'hi', createdAt: 1 }]);
  await store.send({ conv: 7, kind: 'text', body: 'a' });
  const t = store.thread(7);
  assert.deepEqual(t.map((m) => m.local || false), [false, true]);
  assert.equal(t[1].state, 'pending');
});

test('reconnect flushes in order and the ack replaces the item without a second bubble', async () => {
  const { store, outbox } = make();
  await store.send({ conv: 7, kind: 'text', body: 'one' });
  await store.send({ conv: 7, kind: 'text', body: 'two' });
  const order = [];
  let id = 100;
  await flush(store, outbox, async (item) => {
    order.push(item.body);
    return { msg: { id: ++id, conv: 7, sender: 1, kind: 'text', body: item.body, createdAt: 5 } };
  });
  assert.deepEqual(order, ['one', 'two']);
  const t = store.thread(7);
  assert.equal(t.length, 2);
  assert.ok(t.every((m) => !m.local));
  assert.deepEqual(await outbox.list(), []);
});

test('a network error holds the line; nothing is doubled on the next try', async () => {
  const { store, outbox } = make();
  await store.send({ conv: 7, kind: 'text', body: 'one' });
  await flush(store, outbox, async () => { throw { network: true }; });
  assert.equal(store.thread(7)[0].state, 'pending');
  await flush(store, outbox, async (item) => ({ msg: { id: 1, conv: 7, sender: 1, kind: 'text', body: item.body, createdAt: 1 } }));
  assert.equal(store.thread(7).length, 1);
});

test('an offline ask shows one pending card that becomes the real card', async () => {
  const { store, outbox } = make();
  await store.send({ conv: 7, kind: 'ask', payload: { kind: 'extension', minutes: 15 } });
  assert.equal(store.thread(7).length, 1);
  assert.equal(store.thread(7)[0].kind, 'ask');
  await flush(store, outbox, async () => ({ msg: { id: 40, conv: 7, sender: 0, kind: 'card', body: '', createdAt: 9 } }));
  const t = store.thread(7);
  assert.equal(t.length, 1);
  assert.equal(t[0].kind, 'card');
});

test('a failed item offers retry and delete', async () => {
  const { store, outbox } = make();
  const it = await store.send({ conv: 7, kind: 'text', body: 'x' });
  await flush(store, outbox, async () => { throw { code: 'request.pending' }; });
  assert.equal(store.thread(7)[0].state, 'failed');
  await store.retry(it.clientId);
  assert.equal(store.thread(7)[0].state, 'pending');
  await flush(store, outbox, async () => { throw { code: 'request.pending' }; });
  await store.discard(it.clientId);
  assert.equal(store.thread(7).length, 0);
  assert.deepEqual(await outbox.list(), []);
});

test('an ask older than 24 h is dropped with a notice', async () => {
  const { store, outbox, clock } = make();
  await store.send({ conv: 7, kind: 'ask', payload: {} });
  clock.t += 25 * 3600 * 1000;
  const notes = [];
  store.onNotice((n) => notes.push(n.type));
  await flush(store, outbox, async () => ({}));
  assert.deepEqual(notes, ['ask_expired']);
  assert.equal(store.thread(7).length, 0);
});

test('logout, revoke and PIN lock clear the outbox and the pending rows', async () => {
  const { store, outbox } = make();
  await store.send({ conv: 7, kind: 'text', body: 'x' });
  await store.send({ conv: 8, kind: 'text', body: 'y' });
  await store.clearOutbox();
  assert.deepEqual(await outbox.list(), []);
  assert.equal(store.thread(7).length + store.thread(8).length, 0);
});

test('items survive a reload (fake IndexedDB)', async () => {
  const db = fakeIdb();
  const a = make(idbStorage(db));
  await a.store.send({ conv: 7, kind: 'text', body: 'kept' });
  const b = make(idbStorage(db), 50); // a new page over the same database
  b.store.hydrate(await b.outbox.list());
  assert.equal(b.store.thread(7).length, 1);
  assert.equal(b.store.thread(7)[0].body, 'kept');
});

// Just enough IndexedDB for idbStorage: one store, keyPath clientId.
function fakeIdb() {
  const data = new Map();
  return {
    open() {
      const req = {};
      queueMicrotask(() => {
        req.result = {
          createObjectStore() {},
          transaction() {
            const tx = {};
            const finish = () => queueMicrotask(() => tx.oncomplete && tx.oncomplete());
            tx.objectStore = () => ({
              getAll() { const r = { result: [...data.values()].map((v) => structuredClone(v)) }; finish(); return r; },
              put(v) { data.set(v.clientId, structuredClone(v)); finish(); return { result: undefined }; },
              delete(k) { data.delete(k); finish(); return { result: undefined }; },
              clear() { data.clear(); finish(); return { result: undefined }; },
            });
            return tx;
          },
        };
        req.onupgradeneeded && req.onupgradeneeded();
        req.onsuccess && req.onsuccess();
      });
      return req;
    },
  };
}
