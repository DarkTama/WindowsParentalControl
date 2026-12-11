// Screen view for one child (#/layar/<user>): the shown capture, capture now, watch mode, Telegram
// and the earlier captures. Opened from a child card.
//
// Watch mode belongs to this view. Leaving the view, the session locking or the PC going offline
// stops it, and the service is told to stop too. Timing as the old page: captures reload 2, 4.5 and
// 7 s after a request, every 10 s while watching, and the heartbeat is sent every 60 s.
//
// The view is built once per child. Store polls only update the status line and the gated buttons,
// so the picture and any open lightbox are never reset by a poll.
import { t } from '/assets/js/i18n.js';
import { el, icon } from '/assets/js/components/dom.js';
import { api } from '/assets/js/admin/api.js';
import { store } from '/assets/js/admin/store.js';
import { applyOnline, isBusy, runAction, skeleton, toast } from '/assets/js/admin/ui.js';

const CAPTURE_RELOAD_MS = [2000, 4500, 7000];
const WATCH_RELOAD_MS = 10000;
const HEARTBEAT_MS = 60000;
const RECENT_LIMIT = 10;

const isActive = child => Boolean(child.session) && !child.session.isLocked;

function statusText(child) {
  const s = child.session;
  if (s && !s.isLocked) return s.isAppLive ? t('admin.home.online_app', { app: s.currentApp }) : t('admin.home.online');
  if (s) return t('admin.home.locked');
  return child.lastSeen ? t('admin.home.offline_since', { time: child.lastSeen }) : t('admin.home.offline');
}

// The latest endpoint says "yyyy-MM-dd HH:mm:ss", the recent one "HH:mm:ss". Show the clock part.
function timeOf(capture) {
  const ts = String(capture.timestamp ?? '');
  return ts.length > 8 ? ts.slice(-8) : ts;
}

// Writes only on change, so a poll does not touch the DOM for nothing.
function setText(node, text) {
  if (node.textContent !== text) node.textContent = text;
}

// Sets the gate; applyOnline then disables the control while the PC is unreachable. Clearing
// pcOffline means a stale offline mark cannot re-enable a control that was gated off.
function gate(node, allowed) {
  node.disabled = !allowed;
  delete node.dataset.pcOffline;
}

export function mount(root, params) {
  const name = params.user;
  let alive = true;
  let child = null;
  let view = null;
  let wasOnline = store.online;

  let latest = null;
  let recent = [];
  let pinnedId = null; // An earlier capture the parent picked; cleared when a new latest arrives.
  let seenLatestId = null;
  let thumbsKey = '';
  let loadSeq = 0;
  let loadFailed = false; // The last load failed: say so, not "no captures yet".

  let watching = false;
  let watchUser = '';
  let watchTimer = null;
  let heartbeatTimer = null;
  const captureTimers = [];

  // Created here, not in build(), so the click handlers can reach it.
  const lightboxImg = el('img', { class: 'screen-lightbox-img', alt: t('admin.capture.alt') });
  const lightbox = el('dialog', { class: 'screen-lightbox', onClick: () => lightbox.close() },
    lightboxImg,
    el('button', {
      type: 'button', class: 'btn screen-lightbox-close', 'aria-label': t('admin.close'),
      onClick: () => lightbox.close()
    }, icon('close', 20)));

  root.replaceChildren(skeleton(1));
  const unsubscribe = store.subscribe(sync);
  sync();

  // Picture shown: the pinned pick if any, else the latest capture.
  function current() {
    const pinned = pinnedId === null ? null : recent.find(c => c.id === pinnedId);
    return pinned || latest;
  }

  function sync() {
    if (!alive) return;
    const found = store.child(name);
    if (!found) {
      // Only once the list has loaded: before that the user may simply not be known yet.
      if (store.data) location.replace('#/beranda');
      return;
    }
    child = found;
    if (!view) {
      build();
      loadCaptures();
    }
    if (store.online && !wasOnline) loadCaptures();
    wasOnline = store.online;
    if (watching && (!isActive(child) || !store.online)) stopWatch();
    render();
  }

  function build() {
    view = {
      title: el('h2', { class: 'view-title' }),
      status: el('p', { class: 'hint screen-status' }),
      offline: el('p', { class: 'banner banner-warning' }, t('admin.screen.offline', { user: child.username })),
      img: el('img', { class: 'screen-img', alt: t('admin.capture.alt'), hidden: true }),
      placeholder: el('span', { class: 'screen-empty muted' }, icon('screen', 32), t('admin.screen.none')),
      frame: el('button', { type: 'button', class: 'screen-frame', 'aria-label': t('admin.capture.alt'), disabled: true, onClick: openLightbox }),
      caption: el('p', { class: 'hint screen-caption' }),
      loadError: el('div', { class: 'card stack', role: 'alert', hidden: true },
        el('p', { class: 'hint' }, t('admin.screen.load_failed')),
        el('button', { type: 'button', class: 'btn btn-small', 'data-needs-pc': true, onClick: () => loadCaptures() }, t('common.retry'))),
      capture: el('button', { type: 'button', class: 'btn btn-primary', 'data-needs-pc': true, onClick: captureNow }, t('admin.screen.capture')),
      watch: el('button', { type: 'button', class: 'btn', 'data-needs-pc': true, 'aria-pressed': 'false', onClick: toggleWatch }, t('admin.screen.watch')),
      telegram: el('button', { type: 'button', class: 'btn btn-block', 'data-needs-pc': true, onClick: sendTelegram }, t('admin.screen.telegram')),
      thumbs: el('div', { class: 'screen-thumbs' }),
      history: el('section', { class: 'card stack', hidden: true }, el('h3', { class: 'screen-history-title' }, t('admin.screen.earlier')))
    };
    view.frame.append(view.img, view.placeholder);
    view.history.append(view.thumbs);
    root.replaceChildren(
      el('div', { class: 'screen-view stack' },
        el('a', { class: 'back-link', href: '#/beranda' }, icon('back', 18), t('admin.screen.back')),
        view.title,
        view.status,
        view.offline,
        el('figure', { class: 'screen-viewer' }, view.frame, view.caption),
        view.loadError,
        el('div', { class: 'screen-actions' }, view.capture, view.watch),
        view.telegram,
        view.history),
      lightbox);
  }

  // Gates, labels and the offline line. Runs on every poll, so it only writes what changed.
  function render() {
    if (!alive || !view) return;
    const active = isActive(child);
    setText(view.title, child.username);
    setText(view.status, statusText(child));
    view.offline.hidden = active;
    gate(view.capture, active && !isBusy('capture'));
    gate(view.watch, active && !isBusy('watch'));
    gate(view.telegram, Boolean(current()) && !isBusy('telegram'));
    view.watch.setAttribute('aria-pressed', String(watching));
    setText(view.watch, watching ? t('admin.screen.watching') : t('admin.screen.watch'));
    applyOnline(root);
  }

  function renderPictures() {
    const cur = current();
    const curId = cur ? String(cur.id) : '';
    if ((view.img.dataset.id || '') !== curId) {
      view.img.dataset.id = curId;
      if (cur) view.img.src = cur.url;
      else view.img.removeAttribute('src');
    }
    view.img.hidden = !cur;
    view.placeholder.hidden = Boolean(cur) || loadFailed;
    view.loadError.hidden = !loadFailed;
    view.frame.disabled = !cur;
    if (!cur) setText(view.caption, '');
    else if (pinnedId === null) setText(view.caption, t('admin.screen.latest', { time: timeOf(cur) }));
    else setText(view.caption, timeOf(cur));

    const key = recent.map(c => c.id).join(',');
    if (key !== thumbsKey) {
      thumbsKey = key;
      view.thumbs.replaceChildren(...recent.map(thumb));
    }
    view.history.hidden = recent.length === 0;
    for (const button of view.thumbs.children) {
      button.setAttribute('aria-pressed', String(Number(button.dataset.id) === cur?.id));
    }
    render();
  }

  function thumb(capture) {
    return el('button', {
      type: 'button', class: 'screen-thumb', 'data-id': capture.id, 'aria-label': timeOf(capture),
      onClick: () => pick(capture)
    },
    el('img', { src: capture.url, alt: '', loading: 'lazy' }),
    el('span', { class: 'screen-thumb-time' }, timeOf(capture)));
  }

  function pick(capture) {
    pinnedId = latest && capture.id === latest.id ? null : capture.id;
    renderPictures();
  }

  // A failed or stale load keeps what is on screen. A newer load discards an older answer.
  async function loadCaptures() {
    if (!child) return;
    const seq = ++loadSeq;
    const who = encodeURIComponent(child.username);
    let fresh;
    try {
      const [latestAnswer, recentAnswer] = await Promise.all([
        api(`/api/admin/captures/latest?user=${who}`),
        api(`/api/admin/captures/recent?user=${who}&limit=${RECENT_LIMIT}`)
      ]);
      fresh = { latest: latestAnswer?.capture ?? null, recent: recentAnswer?.captures ?? [] };
    } catch (e) {
      console.error('Loading captures failed:', e);
      if (alive && seq === loadSeq) {
        loadFailed = true;
        renderPictures();
      }
      return;
    }
    if (!alive || seq !== loadSeq) return;
    loadFailed = false;
    latest = fresh.latest;
    recent = fresh.recent;
    if (latest && latest.id !== seenLatestId) {
      seenLatestId = latest.id;
      pinnedId = null;
    }
    renderPictures();
  }

  async function captureNow() {
    if (!child) return;
    const who = child.username;
    const ok = await runAction({
      key: 'capture',
      run: () => api('/api/admin/capture/request', { body: { username: who, mode: 'single' } }),
      failMessage: t('admin.fail.generic')
    });
    if (!ok || !alive) return;
    // The agent answers in a few seconds; reload at the times the old page used.
    captureTimers.splice(0).forEach(clearTimeout);
    for (const ms of CAPTURE_RELOAD_MS) captureTimers.push(setTimeout(loadCaptures, ms));
  }

  function toggleWatch() {
    if (watching) stopWatch();
    else startWatch();
  }

  async function startWatch() {
    if (!child) return;
    const who = child.username;
    const ok = await runAction({
      key: 'watch',
      run: () => api('/api/admin/capture/request', { body: { username: who, mode: 'watch', enableWatch: true } }),
      failMessage: t('admin.fail.generic')
    });
    if (!ok) return;
    // The session may have ended while the request was in flight: undo it at once.
    if (!alive || !isActive(child) || !store.online) {
      sendWatch(who, false);
      return;
    }
    watching = true;
    watchUser = who;
    watchTimer = setInterval(loadCaptures, WATCH_RELOAD_MS);
    heartbeatTimer = setInterval(heartbeat, HEARTBEAT_MS);
    loadCaptures();
    render();
  }

  function stopWatch() {
    if (!watching) return;
    watching = false;
    clearInterval(watchTimer);
    clearInterval(heartbeatTimer);
    watchTimer = null;
    heartbeatTimer = null;
    sendWatch(watchUser, false);
    render();
  }

  function heartbeat() {
    api(`/api/admin/capture/heartbeat?user=${encodeURIComponent(watchUser)}`, { method: 'POST' })
      .catch(e => console.error('Watch heartbeat failed:', e));
  }

  // Fire and forget: when the PC is gone the request fails, and the server's watch timeout ends it anyway.
  function sendWatch(who, enable) {
    api('/api/admin/capture/request', { body: { username: who, mode: 'watch', enableWatch: enable } })
      .catch(() => {});
  }

  function sendTelegram() {
    const cur = current();
    if (!cur) return;
    runAction({
      key: 'telegram',
      run: async () => {
        let answer;
        try {
          answer = await api(`/api/admin/capture/telegram?id=${cur.id}`, { method: 'POST' });
        } catch (e) {
          // 400 carries the reason in English, such as "no chat ID configured": show it as is.
          if (e.status !== 400 || !e.serverMessage) throw e;
          toast(e.serverMessage, { kind: 'error' });
          return null;
        }
        if (!answer?.success) {
          toast(t('admin.capture.telegram_failed'), { kind: 'error' });
          return null;
        }
        return answer;
      },
      failMessage: t('admin.fail.generic'),
      doneMessage: answer => (answer ? t('admin.screen.telegram_done') : null)
    });
  }

  function openLightbox() {
    const cur = current();
    if (!cur) return;
    lightboxImg.src = cur.url;
    if (!lightbox.open) lightbox.showModal();
  }

  function unmount() {
    stopWatch();
    alive = false;
    unsubscribe();
    captureTimers.splice(0).forEach(clearTimeout);
    if (lightbox.open) lightbox.close();
  }

  return { unmount };
}
