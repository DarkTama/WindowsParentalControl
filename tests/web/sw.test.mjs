import { test } from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { dirname, resolve } from 'node:path';
import { decide } from '../../server/internal/chat/ui/assets/js/swrules.js';

const here = dirname(fileURLToPath(import.meta.url));
const SW_PATH = resolve(here, '../../server/internal/chat/ui/assets/sw.js');
const ORIGIN = 'https://app.test';
const SHELL = '/v/assets/chat/js/outbox.js';
const OFFLINE = '/v/assets/chat/offline.html';

// A request-like object; header names are matched case-insensitively.
function req(method, url, { mode = 'cors', headers = {} } = {}) {
  const lower = Object.fromEntries(Object.entries(headers).map(([k, v]) => [k.toLowerCase(), v]));
  return { method, url, mode, headers: { get: (k) => lower[k.toLowerCase()] ?? null } };
}

// A fake ServiceWorkerGlobalScope: records listeners, caches and notifications.
function loadWorker({ pages = new Map(), cacheNames = [], fetchImpl } = {}) {
  const listeners = {};
  const shown = [];
  const log = { skipWaiting: 0, put: 0, deleted: [] };
  const cacheApi = {
    open: async () => ({
      addAll: async () => {},
      put: async () => {
        log.put += 1;
      },
    }),
    match: async (url) => pages.get(url),
    keys: async () => [...cacheNames],
    delete: async (name) => {
      log.deleted.push(name);
      return true;
    },
  };
  const fake = {
    location: { origin: ORIGIN },
    listeners,
    shown,
    log,
    caches: cacheApi,
    clients: {
      claim: async () => {},
      matchAll: async () => [],
      openWindow: async () => null,
    },
    registration: {
      showNotification: async (title, options) => {
        shown.push({ title, options });
      },
    },
    skipWaiting: () => {
      log.skipWaiting += 1;
    },
    addEventListener(type, fn) {
      (listeners[type] ??= []).push(fn);
    },
  };
  globalThis.self = fake;
  if (fetchImpl) globalThis.fetch = fetchImpl;
  return fake;
}

let loadCount = 0;
async function importWorker(opts) {
  const fake = loadWorker(opts);
  loadCount += 1;
  await import(`${pathToFileURL(SW_PATH).href}?case=${loadCount}`);
  return fake;
}

function fire(sw, type, event = {}) {
  const waits = [];
  let responded = null;
  const full = {
    ...event,
    waitUntil(p) {
      waits.push(p);
    },
    respondWith(p) {
      responded = p;
    },
  };
  for (const fn of sw.listeners[type] ?? []) fn(full);
  return { waits, responded, settled: () => Promise.all(waits) };
}

test('API, auth, ws, images, admin pages and non-GET are never cached', () => {
  const precache = [SHELL];
  const cases = [
    req('GET', '/api/chat/msgs?conv=1'),
    req('GET', '/api/chat/img/ab'),
    req('GET', '/auth/session'),
    req('GET', '/ws/chat'),
    req('GET', '/admin'),
    req('GET', '/v/login.html', { mode: 'navigate' }),
    req('POST', '/api/chat/msgs'),
    req('GET', SHELL, { headers: { authorization: 'Bearer x' } }),
  ];
  for (const r of cases) {
    assert.equal(decide(r, { origin: ORIGIN, precache }), 'network', `${r.method} ${r.url}`);
  }
});

test('only precached same-origin GETs come from cache', () => {
  const precache = [SHELL];
  assert.equal(decide(req('GET', SHELL), { origin: ORIGIN, precache }), 'cache');
  assert.equal(decide(req('GET', `${SHELL}?v=1`), { origin: ORIGIN, precache }), 'network');
  assert.equal(decide(req('POST', SHELL), { origin: ORIGIN, precache }), 'network');
  assert.equal(decide(req('GET', '/v/assets/chat/js/other.js'), { origin: ORIGIN, precache }), 'network');
  // The family layer is precached the same way.
  const FAM = '/v/assets/fam/js/main.js';
  const both = [SHELL, FAM];
  assert.equal(decide(req('GET', FAM), { origin: ORIGIN, precache: both }), 'cache');
  assert.equal(decide(req('GET', FAM), { origin: ORIGIN, precache }), 'network');
  assert.equal(decide(req('GET', `${FAM}?v=1`), { origin: ORIGIN, precache: both }), 'network');
  assert.equal(decide(req('GET', '/v/assets/fam/js/other.js'), { origin: ORIGIN, precache: both }), 'network');
  assert.equal(
    decide(req('GET', 'https://other.test' + SHELL), { origin: ORIGIN, precache }),
    'network',
  );
});

test('a failed navigation falls back to the offline page', async () => {
  const pages = new Map([[OFFLINE, new Response('offline page')]]);
  const sw = await importWorker({
    pages,
    fetchImpl: async () => {
      throw new TypeError('offline');
    },
  });
  const nav = fire(sw, 'fetch', {
    request: req('GET', `${ORIGIN}/chat`, { mode: 'navigate' }),
  });
  assert.ok(nav.responded, 'navigation is answered by the worker');
  const response = await nav.responded;
  assert.equal(await response.text(), 'offline page');
});

test('activate deletes older cache names and keeps the current one', async () => {
  const sw = await importWorker({
    cacheNames: ['pcchat-old', 'pcchat-dev', 'other-app-cache'],
  });
  const act = fire(sw, 'activate');
  await act.settled();
  assert.deepEqual(sw.log.deleted, ['pcchat-old']);
});

test('push event shows exactly one notification with tag and url', async () => {
  const sw = await importWorker();
  const push = fire(sw, 'push', {
    data: {
      json: () => ({ title: 'Pesan baru', body: 'Halo', tag: 'msg-7', url: '/chat#/c/3' }),
    },
  });
  await push.settled();
  assert.equal(sw.shown.length, 1);
  assert.equal(sw.shown[0].title, 'Pesan baru');
  assert.equal(sw.shown[0].options.tag, 'msg-7');
  assert.equal(sw.shown[0].options.data.url, '/chat#/c/3');
});

test('a push without a usable payload still shows one notification with the app name', async () => {
  const sw = await importWorker();
  const push = fire(sw, 'push', {
    data: {
      json: () => {
        throw new SyntaxError('not json');
      },
    },
  });
  await push.settled();
  assert.equal(sw.shown.length, 1);
  assert.equal(sw.shown[0].title, 'Keluarga');
  assert.equal(sw.shown[0].options.data.url, '/');
});

test('a new worker waits until the page asks for it', async () => {
  const sw = await importWorker();
  const install = fire(sw, 'install');
  await install.settled();
  assert.equal(sw.log.skipWaiting, 0, 'install does not skip waiting by itself');
  for (const fn of sw.listeners.message ?? []) fn({ data: { type: 'SKIP_WAITING' } });
  assert.equal(sw.log.skipWaiting, 1);
});

test('network answers never reach the cache', async () => {
  const sw = await importWorker({
    fetchImpl: async () => new Response('{}'),
  });
  for (const url of ['/api/chat/msgs', '/auth/session', '/ws/chat', '/admin']) {
    const ev = fire(sw, 'fetch', {
      request: req('GET', `${ORIGIN}${url}`),
    });
    assert.equal(ev.responded, null, `${url} is left to the browser`);
  }
  assert.equal(sw.log.put, 0);
});
