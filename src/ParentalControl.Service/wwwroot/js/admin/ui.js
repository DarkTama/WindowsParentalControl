// Shared admin UI: toast, guarded actions, confirm sheet, offline gating and small renderers.
import { t } from '/assets/js/i18n.js';
import { el, icon } from '/assets/js/components/dom.js';
import { openSheet } from '/assets/js/components/sheet.js';
import { store } from '/assets/js/admin/store.js';

const INFO_MS = 2600;
let current = null;
let toastTimer = null;

function dismissToast() {
  clearTimeout(toastTimer);
  current?.remove();
  current = null;
}

// One toast at a time. Info hides itself; an error stays until dismissed or replaced.
export function toast(message, { kind = 'info', actionLabel, onAction } = {}) {
  dismissToast();
  const isError = kind === 'error';
  current = el('div', { class: `toast toast-${kind}`, role: isError ? 'alert' : 'status' },
    el('span', { class: 'toast-message' }, message),
    actionLabel ? el('button', {
      type: 'button', class: 'toast-action',
      onClick: () => { dismissToast(); onAction?.(); }
    }, actionLabel) : null,
    isError ? el('button', {
      type: 'button', class: 'toast-close', 'aria-label': t('admin.close'), onClick: dismissToast
    }, icon('close', 18)) : null);

  // Inside the open sheet when there is one: everything outside a modal dialog is inert.
  const dialogs = document.querySelectorAll('dialog[open]:not(.is-closing)');
  (dialogs[dialogs.length - 1] || document.body).append(current);
  if (!isError) toastTimer = setTimeout(dismissToast, INFO_MS);
}

// The translated text of a coded refusal, or null when the error has no code or no text for it.
export function errorText(e) {
  if (!e?.code) return null;
  const key = `error.${e.code}`;
  const text = t(key, e.args);
  return text === key ? null : text;
}

const busy = new Set();

export function isBusy(key) {
  return busy.has(key);
}

// runAction({ key, run, failMessage, doneMessage? }) -> true when run() succeeded.
// doneMessage may be a string or a function of run()'s result. While key is in flight a second
// call returns false without running. Subscribers are notified when the key starts and ends.
export async function runAction(args) {
  const { key, run, failMessage, doneMessage } = args;
  if (busy.has(key)) return false;
  busy.add(key);
  store.notify();
  try {
    const result = await run();
    const done = typeof doneMessage === 'function' ? doneMessage(result) : doneMessage;
    if (done) toast(done);
    return true;
  } catch (e) {
    console.error(e);
    const refusal = errorText(e);
    if (refusal) {
      // The service said no for a reason; sending the same thing again would not change it.
      toast(refusal, { kind: 'error' });
    } else if (e?.status === 409) {
      toast(t('component.request.already'), { kind: 'error' });
    } else {
      toast(failMessage, { kind: 'error', actionLabel: t('common.retry_action'), onAction: () => runAction(args) });
    }
    return false;
  } finally {
    busy.delete(key);
    store.notify();
    store.refresh();
  }
}

// confirmSheet({ title, body, confirmLabel, danger?, needsPc? }) -> Promise<boolean>
// needsPc marks the confirm button when confirming calls the service.
export function confirmSheet({ title, body, confirmLabel, danger = false, needsPc = false }) {
  return new Promise(resolve => {
    let answer = false;
    const confirm = el('button', {
      type: 'button',
      class: `btn btn-block ${danger ? 'btn-danger-solid' : 'btn-primary'}`,
      'data-needs-pc': needsPc,
      onClick: () => { answer = true; sheet.close(); }
    }, confirmLabel);
    const cancel = el('button', { type: 'button', class: 'btn btn-block', onClick: () => sheet.close() }, t('common.cancel'));
    const sheet = openSheet({
      title,
      subtitle: body,
      content: el('div', { class: 'sheet-actions' }, confirm, cancel),
      onClose: () => resolve(answer)
    });
    applyOnline(sheet.root);
  });
}

// Disables [data-needs-pc] while offline and re-enables only what it disabled itself.
// To keep a control disabled for your own reason after it was gated, set disabled and
// delete node.dataset.pcOffline.
export function applyOnline(root = document) {
  const nodes = [...root.querySelectorAll('[data-needs-pc]')];
  if (root.matches?.('[data-needs-pc]')) nodes.push(root);
  for (const node of nodes) {
    const formControl = 'disabled' in node;
    if (!store.online) {
      if (formControl ? node.disabled : node.getAttribute('aria-disabled') === 'true') continue;
      if (formControl) node.disabled = true;
      else node.setAttribute('aria-disabled', 'true');
      node.dataset.pcOffline = '1';
    } else if (node.dataset.pcOffline) {
      if (formControl) node.disabled = false;
      else node.removeAttribute('aria-disabled');
      delete node.dataset.pcOffline;
    }
  }
}

// Links have no disabled state, so a gated link is stopped here.
document.addEventListener('click', e => {
  if (e.target.closest?.('a[data-needs-pc][aria-disabled="true"]')) e.preventDefault();
}, true);

let languageHandler = null;

// The router registers itself here, so views need not import main.js.
export function onChangeLanguage(handler) {
  languageHandler = handler;
}

// changeLanguage(lang) -> Promise<boolean>. Asks the current view's canLeave(), then switches the
// language and remounts the view. Use this instead of setLang inside the admin app.
export function changeLanguage(lang) {
  return languageHandler ? languageHandler(lang) : Promise.resolve(false);
}

export function formatDuration(minutes) {
  const total = Math.max(0, Math.round(Number(minutes) || 0));
  const h = Math.floor(total / 60);
  const m = total % 60;
  return h > 0 ? t('admin.unit.hour_min', { h, m }) : t('admin.unit.min', { m });
}

// Static placeholder cards shown before the first answer.
export function skeleton(cards = 2) {
  return el('div', { class: 'stack', 'aria-busy': 'true' },
    Array.from({ length: cards }, () => el('div', { class: 'card skeleton', 'aria-hidden': 'true' },
      el('div', { class: 'skeleton-head' },
        el('div', { class: 'skeleton-avatar' }),
        el('div', { class: 'skeleton-lines' }, el('div', { class: 'skeleton-line' }), el('div', { class: 'skeleton-line' }))),
      el('div', { class: 'skeleton-bar' }),
      el('div', { class: 'skeleton-block' }))));
}

export function noChildren() {
  return el('div', { class: 'empty-state' },
    el('div', { class: 'empty-icon' }, icon('user', 28)),
    el('h2', {}, t('admin.empty.title')),
    el('p', {}, t('admin.empty.body')),
    el('div', { class: 'empty-hint' }, t('admin.empty.hint')));
}
