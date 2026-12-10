// Bottom sheet on a modal <dialog>: bottom-anchored under 900 px, centred above.
//
// openSheet({ title, subtitle?, content, onClose? }) -> { close(), root }
//   root is the <dialog class="sheet">; its structure is
//   .sheet-panel > .sheet-grabber, .sheet-title, .sheet-subtitle?, content.
// Closes on Esc, backdrop tap and hashchange, and removes itself from the DOM.
// onClose runs once, as soon as closing starts. For an exit animation, style
// dialog.sheet.is-closing in CSS; the element is removed when its animations finish.
// Styles: css/components.css.
import { el } from '/assets/js/components/dom.js';

let sheetCount = 0;

export function openSheet({ title, subtitle, content, onClose }) {
  const titleId = `sheet-title-${++sheetCount}`;
  const root = el('dialog', { class: 'sheet', 'aria-labelledby': titleId },
    el('div', { class: 'sheet-panel' },
      el('div', { class: 'sheet-grabber', 'aria-hidden': 'true' }),
      el('h2', { class: 'sheet-title', id: titleId }, title),
      subtitle ? el('p', { class: 'sheet-subtitle' }, subtitle) : null,
      content));

  let closed = false;
  let pressedBackdrop = false;

  function remove() {
    // A toast parked inside the dialog (to stay clickable) survives it.
    root.querySelectorAll(':scope > .toast').forEach(node => document.body.append(node));
    if (root.open) root.close(); // Restores focus to the opener.
    root.remove();
  }

  function close() {
    if (closed) return;
    closed = true;
    window.removeEventListener('hashchange', close);
    root.classList.add('is-closing');
    const running = root.getAnimations ? root.getAnimations({ subtree: true }) : [];
    // A page that is not painting never finishes an animation, so a timer backs it up.
    if (running.length) {
      Promise.race([Promise.allSettled(running.map(a => a.finished)), new Promise(done => setTimeout(done, 400))]).then(remove);
    }
    else remove();
    onClose?.();
  }

  root.addEventListener('cancel', e => { e.preventDefault(); close(); });
  root.addEventListener('close', close);
  // Both ends of the press must be on the backdrop, so a text selection dragged outside does not close.
  root.addEventListener('pointerdown', e => { pressedBackdrop = e.target === root; });
  root.addEventListener('click', e => { if (pressedBackdrop && e.target === root) close(); });
  window.addEventListener('hashchange', close);

  document.body.append(root);
  root.showModal();
  return { close, root };
}
