// Family layer entry point. The chat shell (chat/ui/assets/js/app.js) imports this
// module dynamically and calls init(ctx) with its kindCtx before any view draws.
// Here the family screens from screens.js are plugged into the shell's registry:
// card and system renderers, the PC online state from socket frames,
// the bottom tab "Waktu" (child) or "Anak-anak" (admin), and the admin settings.

import { loadI18n, setVars, t } from './i18n.js';
import { makeApi } from './api.js';
import { makeAskSender, directConvId } from './asks.js';
import { renderCard, renderSystem, mountChildTime, mountAdminChildren, mountAdminSettings, h } from './screens.js';
import { pollDue } from './requests.js';

const STYLE = '/v/assets/fam/css/family.css';
const POLL_MS = 30000;

// payloadOf reads a message payload that may arrive as an object or a JSON string.
export function payloadOf(msg) {
  const p = msg && msg.payload;
  if (!p) return {};
  if (typeof p === 'object') return p;
  try {
    const v = JSON.parse(p);
    return v && typeof v === 'object' ? v : {};
  } catch {
    return {};
  }
}

export async function init(ctx) {
  if (globalThis.document && !document.querySelector(`link[href="${STYLE}"]`)) {
    const link = document.createElement('link');
    link.rel = 'stylesheet';
    link.href = STYLE;
    document.head.append(link);
  }
  await loadI18n();
  // The admin's name comes from the server once the page is signed in (ready frame or /api/chat/me).
  let seenAdmin = '';
  const applyAdmin = () => {
    const name = ((ctx.meta && ctx.meta()) || {}).adminName;
    if (typeof name !== 'string' || !name || name === seenAdmin) return;
    seenAdmin = name;
    setVars({ admin: name });
    if (ctx.setVars) ctx.setVars({ admin: name });
  };
  applyAdmin();
  if (ctx.store && ctx.store.subscribe) ctx.store.subscribe(applyAdmin);
  const api = makeApi();
  const reg = ctx.registry;
  const role = () => ((ctx.me && ctx.me()) || {}).role;

  let pcOnline = false;
  const m = ctx.meta && ctx.meta();
  if (m && typeof m.pcOnline === 'boolean') pcOnline = m.pcOnline;
  reg.registerFrameHook('ready', (f) => {
    if (typeof f.pcOnline === 'boolean') pcOnline = f.pcOnline;
  });
  reg.registerFrameHook('snapshot', (f) => {
    pcOnline = Boolean(f.pcOnline);
  });

  // The admin's name carries a small badge wherever the chat shows it.
  reg.registerNameBadge((p) => (p.role === 'admin' ? t('fam.adminBadge') : null));

  reg.registerKindRenderer('card', (k) =>
    renderCard({ payload: payloadOf(k.msg), message: k.msg, role: role(), pcOnline, api }),
  );
  reg.registerKindRenderer('system', (k) => renderSystem({ payload: payloadOf(k.msg), message: k.msg }));

  // Asks go through the shell's outbox: offline one pending card shows in the child's chat.
  reg.registerSender('ask', makeAskSender(api));
  const askConv = () => (ctx.store && ctx.store.convList ? directConvId(ctx.store.convList()) : 0);

  // The family tab: "Waktu" for a child (time left, schedule, asks, request history), the admin's
  // children and waiting requests for the admin. "#/fam" and "#/ask" select it.
  const ROLE_KEY = 'pc.role';
  const knownRole = () => {
    const r = role();
    if (r === 'admin' || r === 'child') {
      try {
        localStorage.setItem(ROLE_KEY, r);
      } catch { /* the label just waits for /api/chat/me next time */ }
      return r;
    }
    try {
      const c = localStorage.getItem(ROLE_KEY);
      return c === 'admin' || c === 'child' ? c : '';
    } catch {
      return '';
    }
  };
  let handle = null;
  let host = null;
  let lastAt = 0;
  const refreshTab = (auto = true) => {
    if (!handle) return;
    lastAt = Date.now();
    handle.refresh(auto);
  };
  const shown = () => Boolean(host) && !host.hidden;
  // With the chat off there is no socket, so nothing pushes snapshots: poll while the tab is shown.
  const poll = () => {
    if (pollDue({ shown: shown(), visible: document.visibilityState === 'visible', lastAt, now: Date.now(), everyMs: POLL_MS })) refreshTab(true);
  };
  if (globalThis.document && typeof setInterval === 'function') {
    setInterval(poll, POLL_MS / 3);
    document.addEventListener('visibilitychange', () => {
      if (document.visibilityState === 'visible' && shown()) refreshTab(true);
    });
  }
  const kick = () => {
    if (shown() && Date.now() - lastAt > 1500) refreshTab(true);
  };
  reg.registerFrameHook('snapshot', kick);
  reg.registerFrameHook('ready', kick);
  reg.registerFrameHook('card', kick);

  reg.registerTab({
    id: 'fam',
    default: true,
    routes: ['ask'],
    visible: () => knownRole() !== '',
    label: () => t(knownRole() === 'admin' ? 'fam.kids.title' : 'fam.tab.time'),
    icon: () => (knownRole() === 'admin' ? 'home' : 'clock'),
    mount(root, k) {
      host = root;
      const box = h('div', { className: 'fam-panel' });
      root.append(box);
      const opening = knownRole() === 'admin'
        ? mountAdminChildren(box, { api })
        : mountChildTime(box, { api, send: k.send, convId: askConv });
      opening.then((hd) => {
        handle = hd;
        lastAt = Date.now();
      });
    },
    show() {
      if (handle && Date.now() - lastAt > 5000) refreshTab(true);
    },
  });
  reg.registerSettingsSection(() => {
    if (role() !== 'admin') return null;
    const root = h('section', { className: 'fam-settings' });
    mountAdminSettings(root, { api });
    return root;
  });
}
