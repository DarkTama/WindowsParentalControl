// The tab model of the shell: which tabs exist, which one a hash selects, what a push click opens,
// and the gate that decides whether the chat socket may run. Pure functions and no DOM, so
// node tests cover them; app.js does the drawing.
//
// A tab contributed through registry.registerTab(spec) looks like
//   { id, label, icon, mount(root, k), default, routes, show(), hide() }
// where label and icon may be functions (evaluated at draw time, the role is known late).
// The built-in Chat tab (id 'chat') is added last, and only while the chat is enabled.

export const CHAT_TAB = 'chat';

function value(v) {
  return typeof v === 'function' ? v() : v;
}

// visibleTabs: the extension tabs that want to show, then Chat when the chat is on.
// With no extension tab there is nothing to switch between, so the list is empty (no tab bar).
export function visibleTabs(specs, chatEnabled) {
  const out = [];
  for (const s of specs) {
    if (s.visible && !s.visible()) continue;
    out.push({ id: s.id, label: value(s.label) || s.id, icon: value(s.icon) || '', kind: 'ext', routes: [s.id, ...(s.routes || [])], spec: s });
  }
  if (out.length === 0) return [];
  if (chatEnabled) out.push({ id: CHAT_TAB, label: '', icon: 'chat', kind: 'chat', routes: [CHAT_TAB], spec: null });
  return out;
}

// defaultTab: the extension tab marked default, else the first one, else Chat.
export function defaultTab(tabs) {
  const ext = tabs.filter((x) => x.kind === 'ext');
  const d = ext.find((x) => x.spec && x.spec.default) || ext[0];
  return d ? d.id : CHAT_TAB;
}

// tabForHash: which tab a hash selects. `current` keeps the tab for hashes that do not name one
// (#/settings). Chat routes fall back to the default tab when the chat is off.
export function tabForHash(hash, tabs, current) {
  const fallback = defaultTab(tabs);
  const has = (id) => tabs.some((x) => x.id === id);
  const h = hash || '#/';
  if (/^#\/c\/\d+$/.test(h)) return has(CHAT_TAB) || tabs.length === 0 ? CHAT_TAB : fallback;
  const name = h.slice(2).split('/')[0];
  if (!name) return tabs.length === 0 ? CHAT_TAB : fallback;
  if (name === 'settings') return current && (has(current) || current === CHAT_TAB) ? current : fallback;
  for (const x of tabs) if (x.routes.includes(name)) return x.id;
  return current && has(current) ? current : fallback;
}

// pushTarget: the hash a push click or a service worker NAVIGATE message opens.
// ?conv=<id> opens the thread, ?tab=<name> opens that tab (#/<name>), a #/ hash is kept.
export function pushTarget(url, base = 'http://localhost') {
  try {
    const u = new URL(url, base);
    const conv = Number(u.searchParams.get('conv'));
    if (conv > 0) return '#/c/' + conv;
    const tab = u.searchParams.get('tab');
    if (tab && /^[a-z][\w-]*$/.test(tab)) return '#/' + tab;
    if (u.hash && u.hash.startsWith('#/')) return u.hash;
  } catch {
    /* fall through */
  }
  return '';
}

// badgeText: the unread count on the Chat tab ('' when none).
export function badgeText(n) {
  const v = Number(n) || 0;
  return v <= 0 ? '' : v > 99 ? '99+' : String(v);
}

// createChatGate: the one place that decides whether the socket runs. While the chat is off it never
// starts, and a start that was asked for earlier is stopped. onChange(enabled) fires on every flip.
export function createChatGate({ start, stop, onChange = () => {} }) {
  let enabled = true;
  let running = false;
  return {
    enabled: () => enabled,
    running: () => running,
    ensureStarted() {
      if (!enabled || running) return false;
      running = true;
      start();
      return true;
    },
    set(next) {
      const v = next !== false;
      if (v === enabled) return false;
      enabled = v;
      if (!v && running) {
        running = false;
        stop();
      }
      onChange(v);
      return true;
    },
    // A 403 { code: 'chat_disabled' } from any chat route.
    refused: (err) => Boolean(err && err.status === 403 && err.code === 'chat_disabled'),
  };
}
