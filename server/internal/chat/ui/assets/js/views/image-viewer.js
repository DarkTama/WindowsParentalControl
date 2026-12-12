import { el, iconButton } from '../dom.js';
import { t } from '../i18n.js';
import { imageUrl } from '../api.js';

// Full-size photo over the page. Esc, the backdrop and the close button leave.
export function openImage({ imageId, src, caption }) {
  const prev = document.activeElement;
  const img = el('img', { class: 'viewer-img', alt: t('chat.image.alt'), src: src || imageUrl(imageId, false) });
  const failed = el('p', { class: 'viewer-fail', hidden: true, text: t('chat.image.gone') });
  img.addEventListener('error', () => {
    img.hidden = true;
    failed.hidden = false;
  });
  const box = el('div', { class: 'viewer', role: 'dialog', 'aria-modal': 'true', 'aria-label': t('chat.image.alt') }, iconButton('close', t('chat.close'), () => close(), { class: 'icon-btn viewer-close' }), img, failed, caption ? el('p', { class: 'viewer-caption', text: caption }) : null);
  const onKey = (e) => {
    if (e.key === 'Escape') close();
  };
  box.addEventListener('pointerdown', (e) => {
    if (e.target === box) close();
  });
  document.addEventListener('keydown', onKey);
  document.body.append(box);
  box.querySelector('button').focus();
  function close() {
    document.removeEventListener('keydown', onKey);
    box.remove();
    if (prev && prev.focus) prev.focus();
  }
  return { close };
}
