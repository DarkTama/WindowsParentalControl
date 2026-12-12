import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createOutbox, OUTBOX_LIMITS, shouldSend } from '../../server/internal/chat/ui/assets/js/outbox.js';

const DAY = 24 * 60 * 60 * 1000;

// Map-backed storage with the same async shape as the IndexedDB adapter.
function memStorage() {
  const m = new Map();
  return {
    m,
    async getAll() {
      return [...m.values()].map((v) => ({ ...v }));
    },
    async put(item) {
      m.set(item.clientId, { ...item });
    },
    async remove(id) {
      m.delete(id);
    },
    async clear() {
      m.clear();
    },
  };
}

function setup(start = 1_000_000) {
  const clock = { t: start };
  let n = 0;
  const storage = memStorage();
  const outbox = createOutbox(storage, { now: () => clock.t, makeId: () => `id-${++n}` });
  return { clock, storage, outbox };
}

const text = (conv, body) => ({ conv, kind: 'text', body });
const ask = (conv, body) => ({ conv, kind: 'ask', body });
const image = (conv, bytes = 1000) => ({ conv, kind: 'image', body: '', bytes });

test('items keep their order per conversation', async () => {
  const { outbox } = setup();
  await outbox.enqueue(text('a', 'a1'));
  await outbox.enqueue(text('b', 'b1'));
  await outbox.enqueue(text('a', 'a2'));
  const sent = [];
  await outbox.flush(async (item) => {
    sent.push(item.body);
  });
  assert.deepEqual(sent, ['a1', 'b1', 'a2']);
});

test('a lost acknowledgement then a retry sends the same clientId, and the second answer counts as success', async () => {
  const { outbox, storage } = setup();
  const first = await outbox.enqueue(text('a', 'hello'));
  const server = new Set();
  const seenIds = [];
  let calls = 0;
  const send = async (item) => {
    seenIds.push(item.clientId);
    server.add(item.clientId); // the server stores it either way
    calls += 1;
    if (calls === 1) throw { network: true }; // the answer never arrives
  };

  const firstRun = await outbox.flush(send);
  assert.equal(firstRun.stopped, true);
  assert.equal((await storage.getAll())[0].state, 'pending');

  const second = await outbox.flush(send);
  assert.equal(second.sent, 1);
  assert.deepEqual(seenIds, [first.clientId, first.clientId]);
  assert.equal(server.size, 1, 'the server holds one message');
  assert.equal((await storage.getAll()).length, 0, 'acknowledged items leave the outbox');
});

test('a permanent error marks the item failed and the next item still goes', async () => {
  const { outbox, storage } = setup();
  await outbox.enqueue(text('a', 'refused'));
  await outbox.enqueue(text('a', 'fine'));
  const sent = [];
  const summary = await outbox.flush(async (item) => {
    if (item.body === 'refused') throw { code: 'request.pending' };
    sent.push(item.body);
  });
  assert.deepEqual(sent, ['fine']);
  assert.equal(summary.failed, 1);
  const left = await storage.getAll();
  assert.equal(left.length, 1);
  assert.equal(left[0].state, 'failed');
  assert.equal(left[0].error, 'request.pending');
});

test('a network error stops that conversation and leaves the item pending', async () => {
  const { outbox, storage } = setup();
  await outbox.enqueue(text('a', 'one'));
  await outbox.enqueue(text('a', 'two'));
  const attempts = [];
  const summary = await outbox.flush(async (item) => {
    attempts.push(item.body);
    throw { network: true };
  });
  assert.deepEqual(attempts, ['one'], 'the second item waits behind the first');
  assert.equal(summary.stopped, true);
  assert.deepEqual(
    (await storage.getAll()).map((i) => i.state),
    ['pending', 'pending'],
  );
});

test('the 51st item and the 11th image are refused with a clear code', async () => {
  const { outbox } = setup();
  for (let i = 0; i < OUTBOX_LIMITS.images; i++) await outbox.enqueue(image('a'));
  await assert.rejects(outbox.enqueue(image('a')), (err) => err.code === 'images_full');
  for (let i = OUTBOX_LIMITS.images; i < OUTBOX_LIMITS.items; i++) await outbox.enqueue(text('a', 'x'));
  await assert.rejects(outbox.enqueue(text('a', 'x')), (err) => err.code === 'outbox_full');
});

test('an image above 300 KB is refused', async () => {
  const { outbox } = setup();
  await assert.rejects(
    outbox.enqueue(image('a', OUTBOX_LIMITS.imageBytes + 1)),
    (err) => err.code === 'image_too_large',
  );
});

test('an ask older than 24 hours expires without being sent', async () => {
  const { outbox, clock, storage } = setup();
  await outbox.enqueue(ask('a', 'pinjam'));
  clock.t += OUTBOX_LIMITS.askMs + 1;
  let sent = 0;
  await outbox.flush(async () => {
    sent += 1;
  });
  assert.equal(sent, 0);
  assert.equal((await storage.getAll())[0].state, 'expired');
});

test('a message older than 7 days needs confirmation, and resend gives it a fresh age', async () => {
  const { outbox, clock, storage } = setup();
  const item = await outbox.enqueue(text('a', 'lama'));
  clock.t += OUTBOX_LIMITS.messageMs + 1;
  assert.equal(shouldSend(item, clock.t), 'needs-confirm');
  let sent = 0;
  await outbox.flush(async () => {
    sent += 1;
  });
  assert.equal(sent, 0);
  assert.equal((await storage.getAll())[0].state, 'needs-confirm');

  await outbox.resend(item.clientId);
  await outbox.flush(async () => {
    sent += 1;
  });
  assert.equal(sent, 1);
});

test('clear empties the outbox', async () => {
  const { outbox, storage } = setup();
  await outbox.enqueue(text('a', 'x'));
  await outbox.enqueue(image('a'));
  await outbox.clear();
  assert.equal((await storage.getAll()).length, 0);
});

test('two flushes at once send each item once', async () => {
  const { outbox } = setup();
  await outbox.enqueue(text('a', 'one'));
  await outbox.enqueue(text('b', 'two'));
  const sent = [];
  const send = async (item) => {
    await new Promise((r) => setTimeout(r, 5));
    sent.push(item.body);
  };
  await Promise.all([outbox.flush(send), outbox.flush(send)]);
  assert.deepEqual(sent.sort(), ['one', 'two']);
});

test('concurrent enqueues cannot both pass the item limit', async () => {
  const { outbox } = setup();
  for (let i = 0; i < OUTBOX_LIMITS.items - 1; i++) await outbox.enqueue(text('a', 'x'));
  const results = await Promise.allSettled([
    outbox.enqueue(text('a', 'last')),
    outbox.enqueue(text('a', 'too many')),
  ]);
  assert.equal(results.filter((r) => r.status === 'fulfilled').length, 1);
});
