// Offline outbox: the pure core, over an injected storage adapter. The browser
// adapter (idbStorage) wraps IndexedDB 'pcchat-outbox'; tests pass a Map-backed one.
//
// Every item is sent with its clientId, which the server de-duplicates, so a
// retry after a lost acknowledgement cannot create a second message or card.
//
// send(item) must resolve when the server has the item (a duplicate answer
// counts as success). It rejects with { network: true } when the request never
// got an answer, and with { code } for a permanent refusal.

export const OUTBOX_LIMITS = Object.freeze({
  items: 50,
  images: 10,
  imageBytes: 300 * 1024,
  askMs: 24 * 60 * 60 * 1000,
  messageMs: 7 * 24 * 60 * 60 * 1000,
});

export class OutboxError extends Error {
  constructor(code) {
    super(code);
    this.name = 'OutboxError';
    this.code = code;
  }
}

function randomId() {
  if (globalThis.crypto && typeof globalThis.crypto.randomUUID === 'function') {
    return globalThis.crypto.randomUUID();
  }
  const bytes = new Uint8Array(16);
  globalThis.crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}

// 'send' | 'expired' (asks older than 24 h) | 'needs-confirm' (messages older than 7 days)
export function shouldSend(item, now) {
  const age = now - item.createdAt;
  if (item.kind === 'ask') return age > OUTBOX_LIMITS.askMs ? 'expired' : 'send';
  return age > OUTBOX_LIMITS.messageMs ? 'needs-confirm' : 'send';
}

// storage: { getAll(), put(item), remove(clientId), clear() }, all returning promises.
export function createOutbox(storage, { now = () => Date.now(), makeId = randomId } = {}) {
  // Mutations run one at a time, so two concurrent enqueues cannot both pass a limit.
  let chain = Promise.resolve();
  const serial = (fn) => {
    const run = chain.then(fn, fn);
    chain = run.catch(() => {});
    return run;
  };

  const list = async () => {
    const items = await storage.getAll();
    return items.slice().sort((a, b) => a.seq - b.seq);
  };

  const patch = (clientId, change) =>
    serial(async () => {
      const found = (await storage.getAll()).find((i) => i.clientId === clientId);
      if (!found) return null;
      const next = { ...found, ...change(found) };
      await storage.put(next);
      return next;
    });

  const enqueue = (item) =>
    serial(async () => {
      const items = await storage.getAll();
      if (items.length >= OUTBOX_LIMITS.items) throw new OutboxError('outbox_full');
      const bytes = item.bytes ?? (item.blob ? item.blob.size : 0);
      if (item.kind === 'image') {
        const images = items.filter((i) => i.kind === 'image').length;
        if (images >= OUTBOX_LIMITS.images) throw new OutboxError('images_full');
        if (bytes > OUTBOX_LIMITS.imageBytes) throw new OutboxError('image_too_large');
      }
      const seq = items.reduce((max, i) => Math.max(max, i.seq), 0) + 1;
      const record = {
        clientId: makeId(),
        seq,
        conv: item.conv,
        kind: item.kind,
        body: item.body ?? '',
        payload: item.payload ?? null,
        replyTo: item.replyTo ?? null,
        blob: item.blob ?? null,
        bytes,
        createdAt: now(),
        state: 'pending',
        error: null,
      };
      await storage.put(record);
      return { ...record };
    });

  const markState = (clientId, state, error = null) => patch(clientId, () => ({ state, error }));

  const outbox = {
    list,
    enqueue,
    markSending: (clientId) => markState(clientId, 'sending'),
    markDone: (clientId) =>
      serial(() => storage.remove(clientId)),
    markFailed: (clientId, code) => markState(clientId, 'failed', code),
    // "Kirim ulang?" on an old message: the user confirmed, so it gets a fresh age.
    resend: (clientId) => patch(clientId, () => ({ state: 'pending', createdAt: now(), error: null })),
    // "Hapus" on a failed or waiting item.
    discard: (clientId) => serial(() => storage.remove(clientId)),
    clear: () => serial(() => storage.clear()),

    // Sends in order per conversation. A network error holds that conversation's
    // line; a permanent error marks the item failed and the line goes on. Two
    // calls while one is running share its result, so each item is sent once.
    flush(send) {
      if (inFlight) return inFlight;
      inFlight = runFlush(send).finally(() => {
        inFlight = null;
      });
      return inFlight;
    },
  };

  let inFlight = null;

  async function runFlush(send) {
    const summary = { sent: 0, failed: 0, stopped: false };
    const held = new Set();
    for (const item of await list()) {
      if (item.state === 'failed' || item.state === 'expired' || item.state === 'needs-confirm') continue;
      if (held.has(item.conv)) continue;

      const verdict = shouldSend(item, now());
      if (verdict === 'expired') {
        await markState(item.clientId, 'expired');
        continue;
      }
      if (verdict === 'needs-confirm') {
        await markState(item.clientId, 'needs-confirm');
        held.add(item.conv);
        continue;
      }

      await outbox.markSending(item.clientId);
      try {
        await send(item);
        await outbox.markDone(item.clientId);
        summary.sent += 1;
      } catch (err) {
        if (err && err.network) {
          await markState(item.clientId, 'pending');
          held.add(item.conv);
          summary.stopped = true;
        } else {
          await outbox.markFailed(item.clientId, (err && err.code) || 'failed');
          summary.failed += 1;
        }
      }
    }
    return summary;
  }

  return outbox;
}

// IndexedDB adapter for the browser. Pass the global indexedDB.
export function idbStorage(idb, name = 'pcchat-outbox') {
  const opened = new Promise((resolve, reject) => {
    const req = idb.open(name, 1);
    req.onupgradeneeded = () => req.result.createObjectStore('items', { keyPath: 'clientId' });
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => reject(req.error);
  });

  const run = async (mode, work) => {
    const db = await opened;
    return new Promise((resolve, reject) => {
      const tx = db.transaction('items', mode);
      const request = work(tx.objectStore('items'));
      tx.oncomplete = () => resolve(request ? request.result : undefined);
      tx.onerror = () => reject(tx.error);
      tx.onabort = () => reject(tx.error);
    });
  };

  return {
    getAll: () => run('readonly', (s) => s.getAll()),
    put: (item) => run('readwrite', (s) => s.put(item)),
    remove: (clientId) => run('readwrite', (s) => s.delete(clientId)),
    clear: () => run('readwrite', (s) => s.clear()),
  };
}
