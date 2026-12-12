import { el, iconButton } from '../dom.js';
import { t } from '../i18n.js';

let toastHost = null;
let toastTimer = null;

// A short status line at the bottom. Never a blocking dialog.
export function toast(text, { kind = 'info', action = null, ms = 4000 } = {}) {
  if (!toastHost) {
    toastHost = el('div', { class: 'toast-host', role: 'status', 'aria-live': 'polite' });
    document.body.append(toastHost);
  }
  while (toastHost.firstChild) toastHost.removeChild(toastHost.firstChild);
  const box = el('div', { class: 'toast', 'data-kind': kind }, el('span', { text }));
  if (action) {
    box.append(
      el('button', {
        type: 'button',
        class: 'toast-action',
        text: action.label,
        onclick: () => {
          toastHost.removeChild(box);
          action.run();
        },
      }),
    );
  }
  toastHost.append(box);
  clearTimeout(toastTimer);
  if (ms > 0) toastTimer = setTimeout(() => box.remove(), ms);
}

// A bottom sheet (centered card on wide screens). Returns { close, body }.
// Esc and the backdrop close it. This is the replacement for confirm()/alert().
export function openSheet({ title, body, actions = [], onClose, wide = false }) {
  const prev = document.activeElement;
  const backdrop = el('div', { class: 'sheet-backdrop' });
  const head = el('div', { class: 'sheet-head' }, el('h2', { class: 'sheet-title', text: title || '' }), iconButton('close', t('chat.close'), () => close()));
  const foot = actions.length
    ? el(
        'div',
        { class: 'sheet-actions' },
        actions.map((a) =>
          el('button', {
            type: 'button',
            class: 'btn' + (a.primary ? ' btn-primary' : '') + (a.danger ? ' btn-danger' : ''),
            text: a.label,
            onclick: async () => {
              const keep = a.run ? await a.run() : undefined;
              if (keep !== false) close();
            },
          }),
        ),
      )
    : null;
  const sheet = el('div', { class: 'sheet' + (wide ? ' sheet-wide' : ''), role: 'dialog', 'aria-modal': 'true', 'aria-label': title || '' }, head, el('div', { class: 'sheet-body' }, body), foot);
  backdrop.append(sheet);
  const onKey = (e) => {
    if (e.key === 'Escape') close();
  };
  backdrop.addEventListener('pointerdown', (e) => {
    if (e.target === backdrop) close();
  });
  document.addEventListener('keydown', onKey);
  document.body.append(backdrop);
  const first = sheet.querySelector('input, textarea, select, .sheet-actions .btn, .icon-btn');
  if (first) first.focus();
  let closed = false;
  function close() {
    if (closed) return;
    closed = true;
    document.removeEventListener('keydown', onKey);
    backdrop.remove();
    if (prev && prev.focus) prev.focus();
    if (onClose) onClose();
  }
  return { close, body: sheet };
}

// "Are you sure" as a sheet with two buttons.
export function askSheet({ title, text, yes, no, danger = false }) {
  return new Promise((resolve) => {
    let answered = false;
    const done = (v) => {
      answered = true;
      resolve(v);
    };
    openSheet({
      title,
      body: el('p', { class: 'sheet-text', text }),
      actions: [
        { label: no || t('chat.cancel'), run: () => done(false) },
        { label: yes, primary: !danger, danger, run: () => done(true) },
      ],
      onClose: () => {
        if (!answered) resolve(false);
      },
    });
  });
}
