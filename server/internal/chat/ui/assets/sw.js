// Service worker for the chat PWA. A module worker: register it with
// { type: 'module' } and serve it from the origin root, next to js/swrules.js
// and js/brand.js (the imports below are relative to this file).
//
// Contract: only the exact precached shell files are answered from cache.
// Everything else is network-only and never stored (see swrules.js).

import { decide } from './js/swrules.js';
import { BRAND } from './js/brand.js';

// Replaced by the build step (serve.go / Task 17) with the shell file list.
// The worker works with an empty list: every request then goes to the network.
const PRECACHE = [];
const VERSION = 'dev';
const CACHE_PREFIX = 'pcchat-';
const CACHE_NAME = CACHE_PREFIX + VERSION;
const OFFLINE_PAGE = '/v/assets/chat/offline.html';

const sw = self;

sw.addEventListener('install', (event) => {
  // A new worker takes over at once (the page reloads itself once): asking first left phones on
  // broken code for as long as nobody pressed the button.
  event.waitUntil(
    sw.caches
      .open(CACHE_NAME)
      .then((cache) => (PRECACHE.length ? cache.addAll(PRECACHE) : undefined))
      .then(() => sw.skipWaiting()),
  );
});

sw.addEventListener('activate', (event) => {
  event.waitUntil(
    sw.caches
      .keys()
      .then((names) =>
        Promise.all(
          names
            .filter((name) => name.startsWith(CACHE_PREFIX) && name !== CACHE_NAME)
            .map((name) => sw.caches.delete(name)),
        ),
      )
      .then(() => sw.clients.claim()),
  );
});

sw.addEventListener('message', (event) => {
  if (event.data && event.data.type === 'SKIP_WAITING') sw.skipWaiting();
});

sw.addEventListener('fetch', (event) => {
  const request = event.request;
  const verdict = decide(
    { method: request.method, url: request.url, mode: request.mode, headers: request.headers },
    { origin: sw.location.origin, precache: PRECACHE },
  );

  if (verdict === 'cache') {
    event.respondWith(
      sw.caches.match(request.url).then((hit) => hit || fetch(request)),
    );
    return;
  }

  if (verdict === 'offline-fallback') {
    event.respondWith(
      fetch(request).catch(async () => {
        const page = await sw.caches.match(OFFLINE_PAGE);
        return page || new Response(null, { status: 503 });
      }),
    );
  }
  // 'network': no respondWith, so the browser goes to the network as usual.
});

sw.addEventListener('push', (event) => {
  let data = {};
  try {
    data = event.data ? event.data.json() : {};
  } catch {
    data = {};
  }
  const title = typeof data.title === 'string' && data.title ? data.title : BRAND.appName;
  const options = {
    body: typeof data.body === 'string' ? data.body : '',
    tag: typeof data.tag === 'string' && data.tag ? data.tag : 'pcchat',
    icon: BRAND.icon192,
    badge: BRAND.icon192,
    data: { url: typeof data.url === 'string' && data.url ? data.url : '/' },
  };
  event.waitUntil(sw.registration.showNotification(title, options));
});

sw.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const target = (event.notification.data && event.notification.data.url) || '/';
  event.waitUntil(
    sw.clients.matchAll({ type: 'window', includeUncontrolled: true }).then(async (windows) => {
      const open = windows.find((w) => w.url.startsWith(sw.location.origin));
      if (open) {
        // Focus without reloading: the page routes itself, so typing is not lost.
        open.postMessage({ type: 'NAVIGATE', url: target });
        return open.focus();
      }
      return sw.clients.openWindow(target);
    }),
  );
});
