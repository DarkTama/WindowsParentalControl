// Admin shell: boot, hash router, header, nav and the offline banner.
//
// A view module exports mount(root, params) -> { unmount?(), canLeave?(): Promise<boolean> } | void.
// root is a fresh element per mount, so late async renders from an old view land off screen.
import { initTheme, setTheme, getTheme } from '/assets/js/theme.js';
import { initI18n, t, setLang, getLang, setAdminName } from '/assets/js/i18n.js';
import { el, icon } from '/assets/js/components/dom.js';
import { openSheet } from '/assets/js/components/sheet.js';
import { store } from '/assets/js/admin/store.js';
import { applyOnline, onChangeLanguage, skeleton } from '/assets/js/admin/ui.js';
import * as home from '/assets/js/admin/tabs/home.js';
import * as screen from '/assets/js/admin/tabs/screen.js';
import * as schedule from '/assets/js/admin/tabs/schedule.js';
import * as scheduleEditor from '/assets/js/admin/tabs/schedule-editor.js';
import * as activity from '/assets/js/admin/tabs/activity.js';
import * as settings from '/assets/js/admin/tabs/settings.js';

const VIEWS = { home, screen, schedule, 'schedule-editor': scheduleEditor, activity, settings };

// Fifth entry is Obrolan: opens /chat when served via VPS, or an explanatory sheet on LAN.
const NAV = [
  { hash: '#/beranda', key: 'admin.nav.home', icon: 'home', routes: ['home', 'screen'] },
  { hash: '#/jadwal', key: 'admin.nav.schedule', icon: 'calendar', routes: ['schedule', 'schedule-editor'] },
  { hash: '#/aktivitas', key: 'admin.nav.activity', icon: 'chart', routes: ['activity'] },
  { hash: '#/pengaturan', key: 'admin.nav.settings', icon: 'sliders', routes: ['settings'] },
  { hash: '#/obrolan', key: 'admin.nav.chat', icon: 'message', routes: ['chat'] }
];

const $ = id => document.getElementById(id);

function parseRoute(hash) {
  const [, head = '', raw = ''] = hash.split('/');
  let user = '';
  try {
    user = decodeURIComponent(raw);
  } catch (e) {
    // A malformed escape counts as no user.
  }
  if (head === 'jadwal') return user ? { name: 'schedule-editor', params: { user } } : { name: 'schedule', params: {} };
  if (head === 'layar' && user) return { name: 'screen', params: { user } };
  if (head === 'aktivitas') return { name: 'activity', params: {} };
  if (head === 'pengaturan') return { name: 'settings', params: {} };
  return { name: 'home', params: {} };
}

// ═══ ROUTER ═══

// Each history entry is numbered, so a refused navigation can step back to where it came from.
let position = 0;
let mounted = null;
let asking = false;

function stamp() {
  if (history.state?.pc === undefined) history.replaceState({ pc: mounted ? position + 1 : 0 }, '');
  position = history.state.pc;
}

async function canLeave() {
  if (!mounted.view.canLeave) return true;
  asking = true;
  try {
    return await mounted.view.canLeave();
  } catch (e) {
    console.error(e);
    return true;
  } finally {
    asking = false;
  }
}

// Puts the address back on the view that stayed.
function restore() {
  if (location.hash === mounted.hash) return;
  const delta = mounted.index - position;
  if (delta) history.go(delta);
  else history.replaceState(history.state, '', mounted.hash || location.pathname);
}

function show() {
  try {
    mounted?.view.unmount?.();
  } catch (e) {
    console.error(e);
  }
  const { name, params } = parseRoute(location.hash);
  const root = el('div', { class: 'view stack' });
  $('view').replaceChildren(root);
  document.body.dataset.route = name;
  for (const link of $('nav').children) {
    if (link.dataset.routes.split(' ').includes(name)) link.setAttribute('aria-current', 'page');
    else link.removeAttribute('aria-current');
  }
  mounted = { hash: location.hash, index: position, view: {} };
  window.scrollTo(0, 0);
  mounted.view = VIEWS[name].mount(root, params) || {};
  applyOnline(root);
}

async function onHashChange() {
  stamp();
  if (asking) return; // The pending question settles it.
  if (location.hash === mounted.hash) {
    mounted.index = position;
    return;
  }
  if (await canLeave()) show();
  else restore();
}

async function switchLanguage(lang) {
  if (asking) return false;
  if (!await canLeave()) {
    restore();
    return false;
  }
  await setLang(lang);
  renderShell();
  show();
  return true;
}

// ═══ SHELL ═══

function hhmm(date) {
  return `${String(date.getHours()).padStart(2, '0')}:${String(date.getMinutes()).padStart(2, '0')}`;
}

function renderClock() {
  const now = new Date();
  const date = now.toLocaleDateString(getLang() === 'en' ? 'en-US' : 'id-ID', { weekday: 'short', day: 'numeric', month: 'short' });
  $('clock').textContent = `${date} · ${hhmm(now)}`;
}

function renderOffline() {
  const offline = !store.online;
  document.body.classList.toggle('is-offline', offline);
  $('offlineBanner').hidden = !offline;
  if (!offline) return;
  const body = store.updatedAt ? t('admin.offline.body', { time: hhmm(store.updatedAt) }) : t('admin.offline.never');
  // Only on change, so the live region is not announced again every poll.
  if ($('offlineBody').textContent !== body) $('offlineBody').textContent = body;
}

// Text that applyI18n cannot fill.
function renderShell() {
  $('btnLang').textContent = getLang() === 'en' ? 'ID' : 'EN';
  renderClock();
  renderOffline();
}

// The phone's status bar takes the colour of the header, whichever theme is in effect.
function followThemeColor() {
  const meta = el('meta', { name: 'theme-color' });
  const paint = () => { meta.content = getComputedStyle(document.documentElement).getPropertyValue('--surface').trim(); };
  document.head.append(meta);
  paint();
  new MutationObserver(paint).observe(document.documentElement, { attributeFilter: ['data-theme'] });
  matchMedia('(prefers-color-scheme: light)').addEventListener('change', paint);
}

function openChatOrExplain(e) {
  if (store.settings?.viaVps) {
    e?.preventDefault();
    location.assign('/chat');
    return;
  }
  e?.preventDefault();
  openSheet({
    title: t('admin.nav.chat'),
    subtitle: t('admin.chat.lan_title'),
    content: el('p', { class: 'hint' }, t('admin.chat.lan_body'))
  });
}

function buildNav() {
  $('nav').replaceChildren(...NAV.map(item => el('a', {
    href: item.hash,
    class: 'nav-item',
    'data-routes': item.routes.join(' '),
    onClick: item.hash === '#/obrolan' ? openChatOrExplain : null
  },
    icon(item.icon, 22),
    el('span', { 'data-i18n': item.key }))));
}

function wireHeader() {
  $('btnLang').addEventListener('click', () => switchLanguage(getLang() === 'en' ? 'id' : 'en'));
  // Both icons are present; admin.css shows the one that matches the theme in effect.
  $('btnTheme').replaceChildren(icon('sun', 18), icon('moon', 18));
  $('btnTheme').addEventListener('click', () => {
    const mode = getTheme();
    const dark = mode === 'system' ? !matchMedia('(prefers-color-scheme: light)').matches : mode === 'dark';
    setTheme(dark ? 'light' : 'dark');
  });
  $('btnRetry').addEventListener('click', () => store.refresh());
}

async function boot() {
  initTheme();
  followThemeColor();
  buildNav();
  wireHeader();
  $('view').replaceChildren(skeleton());
  await store.loadSettings(); // The server preset is the default language of a new device.
  setAdminName(store.settings?.adminName);
  await initI18n(store.settings?.languagePreset);
  renderShell();
  setInterval(renderClock, 15000);

  store.subscribe(() => {
    renderOffline();
    queueMicrotask(() => applyOnline()); // After the views have re-rendered.
  });
  onChangeLanguage(switchLanguage);
  stamp();
  show();
  window.addEventListener('hashchange', onHashChange);
  store.start();
}

boot();
