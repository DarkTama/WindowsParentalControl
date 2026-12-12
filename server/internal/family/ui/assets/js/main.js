// Family layer entry point. The chat shell (chat/ui/assets/js/app.js) imports this
// module dynamically and calls init(ctx) with its kindCtx before any view draws.
// Here the family screens from screens.js are plugged into the shell's registry:
// card and system renderers, the PC online state from socket frames, a header button
// that opens "Waktu & jadwal" (child) or "Anak-anak" (admin), and the admin settings.

import { loadI18n, setVars, t } from './i18n.js';
import { makeApi } from './api.js';
import { makeAskSender, directConvId } from './asks.js';
import { renderCard, renderSystem, mountChildTime, mountAdminChildren, mountAdminSettings, h } from './screens.js';

const STYLE = '/v/assets/fam/css/family.css';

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

  // "#/fam" opens the family panel: the child's time and asks, or the admin's children.
  const openPanel = (k) => {
    const root = h('div', { className: 'fam-panel' });
    const admin = role() === 'admin';
    k.openSheet({ title: t(admin ? 'fam.kids.title' : 'fam.time.title'), body: root, wide: true });
    if (admin) mountAdminChildren(root, { api });
    else mountChildTime(root, { api, send: k.send, convId: askConv });
  };
  reg.registerRoute('fam', ({ ctx: k }) => openPanel(k));
  reg.registerRoute('ask', ({ ctx: k }) => openPanel(k));
  reg.registerHeaderAction((k) => {
    const r = role();
    if (r !== 'admin' && r !== 'child') return null;
    return h('button', {
      className: 'btn fam-open',
      attrs: { type: 'button' },
      text: t(r === 'admin' ? 'fam.kids.title' : 'fam.time.title'),
      on: { click: () => k.navigate('#/fam') },
    });
  });
  reg.registerSettingsSection(() => {
    if (role() !== 'admin') return null;
    const root = h('section', { className: 'fam-settings' });
    mountAdminSettings(root, { api });
    return root;
  });
}
