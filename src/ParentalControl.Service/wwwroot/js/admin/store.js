// One polled dashboard shared by every view.
//
// store.data        last dashboard answer, or null. Kept while offline.
// store.settings    last settings answer, or null.
// store.online      false after a network error, timeout or status >= 500 on the dashboard poll.
// store.updatedAt   Date of the last successful poll, or null.
// store.subscribe(fn) -> unsubscribe. fn() runs after every poll, settings load and busy change,
//                   whether or not anything changed: compare before re-rendering.
// store.refresh()   fetches the dashboard; never rejects. Requests never overlap: called while one
//                   is in flight, it runs one more afterwards, so the answer is newer than the call.
// store.loadSettings(), store.start(), store.child(username), store.notify()
import { api } from '/assets/js/admin/api.js';

const POLL_MS = 10000;
const listeners = new Set();
let inFlight = null;
let queued = null;
let timer = null;

async function poll() {
  try {
    store.data = await api('/api/admin/dashboard');
    store.online = true;
    store.updatedAt = new Date();
    if (!store.settings) store.loadSettings();
  } catch (e) {
    if (e.status === 0 || e.status >= 500) store.online = false;
  }
  store.notify();
}

export const store = {
  data: null,
  settings: null,
  online: true,
  updatedAt: null,

  subscribe(fn) {
    listeners.add(fn);
    return () => { listeners.delete(fn); };
  },

  notify() {
    for (const fn of [...listeners]) {
      try {
        fn();
      } catch (e) {
        console.error(e);
      }
    }
  },

  refresh() {
    if (!inFlight) {
      inFlight = poll().finally(() => { inFlight = null; });
      return inFlight;
    }
    queued ??= inFlight.then(() => {
      queued = null;
      return store.refresh();
    });
    return queued;
  },

  async loadSettings() {
    try {
      store.settings = await api('/api/admin/settings');
      store.notify();
    } catch (e) {
      // Keep the previous settings; the next successful poll tries again while there are none.
    }
  },

  start() {
    if (timer) return;
    const tick = () => { if (!inFlight) store.refresh(); };
    timer = setInterval(tick, POLL_MS);
    document.addEventListener('visibilitychange', () => { if (!document.hidden) tick(); });
    tick();
  },

  child(username) {
    const wanted = String(username ?? '').toLowerCase();
    return store.data?.children?.find(c => c.username.toLowerCase() === wanted) ?? null;
  }
};
