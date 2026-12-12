// Boot and wiring for chat.html. One page for every role.
//
// The family layer is optional: if /v/assets/fam/js/main.js exists it is
// imported and its init(ctx) may call the register* functions of registry.js
// (card and system renderers, '#/ask', snapshot frame hooks, header actions,
// settings sections, the ask sender). The chat works without it.

import { createApi, imageUrl } from './api.js';
import { createSocket } from './socket.js';
import { createStore, syncAfter } from './store.js';
import { createOutbox, idbStorage } from './outbox.js';
import { el, clear } from './dom.js';
import { t, addStrings, setVars, loadStrings, pickLang, errorText } from './i18n.js';
import { CHAT } from './config.js';
import { BRAND } from './brand.js';
import { captureInstallPrompt, isStandalone, isIOSDevice } from './install.js';
import { fireFrameHooks, routeHandler, senderFor } from './registry.js';
import { createList } from './views/list.js';
import { createThread } from './views/thread.js';
import { openSettings } from './views/settings.js';
import { createInstallUi } from './views/banner.js';
import { showLock } from './views/lock.js';
import { openSheet, askSheet, toast } from './views/sheet.js';
import * as registry from './registry.js';

const CHAT_I18N = '/v/assets/chat/i18n';
const FAM_I18N = '/v/assets/fam/i18n';
const FAM_MODULE = '/v/assets/fam/js/main.js';

const lang = pickLang(localStorage, document);
document.documentElement.lang = lang;
await loadStrings(lang, (...a) => fetch(...a), [CHAT_I18N, FAM_I18N]);
document.title = BRAND.appName;
applyTheme(readPref('pc.theme', 'system'));

function readPref(key, dflt) {
  try {
    return localStorage.getItem(key) || dflt;
  } catch {
    return dflt;
  }
}
function applyTheme(v) {
  if (v === 'dark' || v === 'light') document.documentElement.dataset.theme = v;
  else delete document.documentElement.dataset.theme;
}

// ---- core objects ----

const outbox = createOutbox(idbStorage(indexedDB));
const store = createStore({ outbox });
let socket = null;
let locked = false;
let sessionDismissed = false;
let redirected = false;

const api = createApi({
  hooks: {
    onRevoked: () => lockDown('revoked'),
    onPinRequired: () => lockDown('pin'),
    onUnauthorized: () => {
      const me = store.me();
      if (redirected) return;
      redirected = true;
      location.assign(me && me.role === 'admin' ? '/v/login.html?next=' + encodeURIComponent('/chat') : '/v/unlinked.html');
    },
  },
});

// Logout, device revoked and PIN lock: nothing unsent stays on the phone.
async function lockDown(reason) {
  if (locked) return;
  locked = true;
  await store.clearOutbox().catch(() => {});
  if (socket) socket.close();
  if (reason === 'pin') {
    showLock({ api }, { onUnlocked: () => location.reload() });
  } else {
    clear(document.body);
    document.body.append(el('main', { class: 'page' }, el('section', { class: 'panel' }, el('h1', { text: t('chat.revoked.title') }), el('p', { class: 'muted', text: t('chat.revoked.lead') }), el('a', { class: 'btn btn-primary', href: '/v/unlinked.html', text: t('chat.revoked.link') }))));
  }
}

const prompt = captureInstallPrompt(window, { onInstalled: () => renderInstall() });
const installEnv = { standalone: isStandalone(window), isIOS: isIOSDevice(navigator), prompt, linked: true };
const installUi = createInstallUi(installEnv, { dismissed: () => sessionDismissed, dismiss: () => { sessionDismissed = true; }, rerender: () => renderInstall() });

// ---- context shared with the views and the family layer ----

const ctx = {
  store,
  api,
  tz: CHAT.tz,
  navigate: (hash) => {
    if (location.hash === hash) route();
    else location.hash = hash;
  },
  hasFinePointer: () => window.matchMedia('(pointer: fine)').matches,
  lang: () => lang,
  theme: () => readPref('pc.theme', 'system'),
  setLang(v) {
    try {
      localStorage.setItem('pc.lang', v);
    } catch { /* the page still reloads in the browser language */ }
    location.reload();
  },
  setTheme(v) {
    try {
      localStorage.setItem('pc.theme', v);
    } catch { /* applies for this visit only */ }
    applyTheme(v);
  },
  installNode: (inSettings) => (inSettings ? installUi.settingsNode() : installUi.headerButton()),
  send: (item) => store.send(item).then((i) => {
    flush();
    return i;
  }),
  retryLocal: async (id) => {
    await store.retry(id);
    flush();
  },
  discardLocal: (id) => store.discard(id),
};
// What renderers and hooks of the layer above receive.
ctx.kindCtx = {
  store,
  api,
  t,
  el,
  tz: CHAT.tz,
  imageUrl,
  toast,
  openSheet,
  askSheet,
  errorText,
  navigate: ctx.navigate,
  send: ctx.send,
  addStrings,
  setVars,
  socket: () => socket,
  registry,
  meta: () => store.meta(),
  me: () => store.me(),
};
ctx.registry = registry;

// The family layer registers its renderers, hooks and routes before any view draws.
try {
  const fam = await import(FAM_MODULE);
  if (fam && typeof fam.init === 'function') await fam.init(ctx.kindCtx);
} catch {
  /* no family layer on this build */
}

const list = createList(ctx);
const thread = createThread(ctx);
const bannerSlot = el('div', { class: 'banner-slot' });
const shell = el('div', { class: 'shell', 'data-view': 'list' }, el('div', { class: 'pane-list' }, bannerSlot, list.root), el('main', { class: 'pane-thread' }, thread.root, el('div', { class: 'thread-placeholder muted', text: t('chat.pick') })));
document.getElementById('app').replaceWith(shell);
shell.id = 'app';

function renderInstall() {
  clear(bannerSlot);
  const b = installUi.banner();
  if (b) bannerSlot.append(b);
  list.renderActions();
}

// ---- sending: socket when open, else REST; both are idempotent on clientId ----

async function deliver(item) {
  if (item.kind === 'text' || item.kind === 'image') return deliverMessage(item);
  const sender = senderFor(item.kind);
  if (!sender) throw { code: 'unsupported' };
  return wrapSend(() => sender(item, ctx.kindCtx));
}

// Network trouble and "slow down" hold the line; anything else is final for that item.
async function wrapSend(fn) {
  try {
    return await fn();
  } catch (e) {
    if (e && (e.network || e.status === 429 || e.status >= 500 || e.status === 408)) throw { network: true, code: e.code };
    throw { code: (e && e.code) || 'failed' };
  }
}

async function deliverMessage(item) {
  return wrapSend(async () => {
    let imageId = '';
    if (item.kind === 'image') {
      const up = await api.uploadImage(item.conv, item.clientId, item.blob, item.payload && item.payload.thumb);
      imageId = up.imageId;
    }
    const frame = { conv: item.conv, clientId: item.clientId, kind: item.kind, body: item.body, replyTo: item.replyTo || undefined, imageId: imageId || undefined };
    if (socket && socket.state() === 'open') {
      try {
        const ack = await socket.sendForAck({ t: 'send', ...frame }, CHAT.ackTimeoutMs);
        store.acked(item.clientId, item.conv, ack);
        return { acked: true };
      } catch (e) {
        if (!e || !e.network) throw e;
        // the socket died mid-send: the REST call below returns the stored message if it got through
      }
    }
    const res = await api.sendMsg(frame);
    store.delivered(item.clientId, item.conv, res && res.msg);
    return { msg: res && res.msg };
  });
}

async function flush() {
  if (locked) return;
  try {
    await outbox.flush(async (item) => {
      store.setLocalState(item.clientId, 'sending');
      const res = await deliver(item);
      if (!res || !res.acked) store.delivered(item.clientId, item.conv, res && res.msg);
    });
  } finally {
    await store.refreshLocals();
  }
}

// ---- socket and sync ----

async function syncAll() {
  for (const c of store.convList()) {
    try {
      if (c.loaded || c.id === thread.current()) await syncAfter(api, store, c.id);
    } catch {
      /* the next trigger tries again */
    }
  }
  markRead();
}

function markRead() {
  const id = thread.current();
  if (!id || document.visibilityState !== 'visible') return;
  const upTo = store.markRead(id);
  if (upTo) {
    if (!(socket && socket.send({ t: 'read', conv: id, upTo }))) api.read(id, upTo).catch(() => {});
  }
}

function sendFocus() {
  if (socket) socket.send({ t: 'focus', visible: document.visibilityState === 'visible' });
}

async function refreshMe() {
  try {
    store.applyMe(await api.me());
  } catch {
    /* the api hooks already reacted to 401/423 */
  }
}

function onFrame(f) {
  switch (f.t) {
    case 'ready':
      store.applyReady(f);
      sendFocus();
      fireFrameHooks('ready', f, ctx.kindCtx);
      syncAll().then(flush);
      route();
      break;
    case 'msg':
      store.applyMsg(f.conv, f.m);
      markRead();
      break;
    case 'read':
      store.applyRead(f);
      break;
    case 'card':
      store.applyCard(f);
      break;
    case 'person':
      store.applyPerson(f);
      break;
    case 'ack':
    case 'ping':
    case 'pong':
      break;
    default:
      break;
  }
  if (f.t !== 'ready') fireFrameHooks(f.t, f, ctx.kindCtx);
}

function startSocket() {
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  socket = createSocket({
    url: `${proto}//${location.host}/ws/chat`,
    WebSocketCtor: WebSocket,
    onFrame,
    onState: (s) => {
      list.setNet(s === 'open' ? '' : navigator.onLine ? t('chat.net.connecting') : t('chat.net.offline'));
    },
    onPoll: () => {
      if (document.visibilityState === 'visible') refreshMe().then(syncAll).then(flush);
    },
    pollMs: CHAT.pollMs,
    deadAfterMs: CHAT.deadAfterMs,
    failuresBeforePolling: CHAT.failedUpgradesBeforePolling,
    backoff: { base: CHAT.backoffBaseMs, max: CHAT.backoffMaxMs },
  });
  socket.start();
}

// ---- routing: #/ , #/c/<id>, #/settings, #/<hook>; ?conv=<id> from a push ----

function parseTarget(url) {
  try {
    const u = new URL(url, location.origin);
    const conv = Number(u.searchParams.get('conv'));
    if (conv > 0) return '#/c/' + conv;
    if (u.hash && u.hash.startsWith('#/')) return u.hash;
  } catch { /* fall through */ }
  return '';
}

function route() {
  const hash = location.hash || '#/';
  const m = /^#\/c\/(\d+)$/.exec(hash);
  if (m) {
    const id = Number(m[1]);
    if (!store.conv(id)) {
      if (!store.me()) return; // ready has not arrived; it calls route() again
      toast(t('chat.unavailable'), { kind: 'error' });
      location.hash = '#/';
      return;
    }
    shell.dataset.view = 'thread';
    list.setActive(id);
    if (thread.current() !== id) {
      thread.open(id);
      syncAfter(api, store, id).then(markRead).catch(() => {});
    }
    markRead();
    return;
  }
  thread.close();
  list.setActive(0);
  shell.dataset.view = 'list';
  // route() runs again at start-up and on every ready frame. A sheet this hash already
  // opened stays the only one: stacked copies kept showing a stale state underneath
  // (the notification button still said "turn on" after it worked).
  if (hash !== '#/' && [...document.querySelectorAll('.sheet-backdrop')].some((b) => b.dataset.route === hash)) return;
  const before = new Set(document.querySelectorAll('.sheet-backdrop'));
  if (hash === '#/settings') {
    openSettings(ctx);
  } else {
    const name = hash.slice(2).split('/')[0];
    const handler = name && routeHandler(name);
    if (handler) handler({ args: hash.slice(2).split('/').slice(1), ctx: ctx.kindCtx });
  }
  for (const b of document.querySelectorAll('.sheet-backdrop')) if (!before.has(b)) b.dataset.route = hash;
}

window.addEventListener('hashchange', route);
navigator.serviceWorker && navigator.serviceWorker.addEventListener('message', (e) => {
  if (e.data && e.data.type === 'NAVIGATE') {
    const target = parseTarget(e.data.url);
    if (target) ctx.navigate(target);
  }
});

// A push opens /?conv=<id> (T17 serves this page for "/"): move it into the hash.
{
  const target = parseTarget(location.href);
  if (target && !location.hash.startsWith('#/c/')) {
    history.replaceState(null, '', '/chat' + target);
  } else if (new URLSearchParams(location.search).has('conv')) {
    history.replaceState(null, '', '/chat' + location.hash);
  }
}

// ---- badge, visibility, connectivity ----

store.subscribe(() => {
  const n = store.totalUnread();
  if (navigator.setAppBadge) {
    (n > 0 ? navigator.setAppBadge(n) : navigator.clearAppBadge()).catch(() => {});
  }
  document.title = n > 0 ? `(${n}) ${BRAND.appName}` : BRAND.appName;
});

document.addEventListener('visibilitychange', () => {
  sendFocus();
  if (document.visibilityState === 'visible') {
    if (workerReg) workerReg.update().catch(() => {});
    if (socket) socket.reconnectNow();
    syncAll().then(flush);
  }
});
window.addEventListener('online', () => {
  if (socket) socket.reconnectNow();
  flush();
});
setInterval(() => {
  if (document.visibilityState === 'visible') flush();
}, CHAT.flushMs);

// ---- service worker ----

let workerReg = null;

async function startWorker() {
  if (!('serviceWorker' in navigator)) return;
  try {
    // Only a page that already had a worker reloads when a new one takes over; the first install
    // (clients.claim) must not reload a page the user just opened.
    const hadController = Boolean(navigator.serviceWorker.controller);
    let reloading = false;
    navigator.serviceWorker.addEventListener('controllerchange', () => {
      if (!hadController || reloading) return;
      reloading = true;
      location.reload();
    });
    workerReg = await navigator.serviceWorker.register('/sw.js', { type: 'module', scope: '/', updateViaCache: 'none' });
  } catch {
    /* no worker: the chat works, just without the offline page and push */
  }
}

// ---- go ----

renderInstall();
route();
await refreshMe(); // conversations are visible before the socket is up
route();
await store.refreshLocals();
startSocket();
startWorker();
flush();
