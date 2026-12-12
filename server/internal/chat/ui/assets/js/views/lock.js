import { el } from '../dom.js';
import { t } from '../i18n.js';

// The PIN gate. It covers the page; the outbox is already cleared by the caller.
export function showLock(ctx, { onUnlocked }) {
  if (document.querySelector('.lock')) return;
  const input = el('input', { class: 'field pin-field', type: 'password', inputmode: 'numeric', autocomplete: 'off', maxlength: 6, 'aria-label': t('chat.lock.pin') });
  const msg = el('p', { class: 'status', role: 'alert' });
  const go = el('button', { type: 'button', class: 'btn btn-primary btn-block', text: t('chat.lock.unlock') });
  const box = el('div', { class: 'lock', role: 'dialog', 'aria-modal': 'true', 'aria-label': t('chat.lock.title') }, el('div', { class: 'panel' }, el('h1', { text: t('chat.lock.title') }), el('p', { class: 'muted', text: t('chat.lock.lead') }), input, msg, go));
  document.body.append(box);
  input.focus();
  async function submit() {
    const pin = input.value.trim();
    if (!/^\d{4,6}$/.test(pin)) {
      msg.dataset.kind = 'error';
      msg.textContent = t('chat.lock.format');
      return;
    }
    go.disabled = true;
    try {
      await ctx.api.pinUnlock(pin);
      box.remove();
      onUnlocked();
    } catch (e) {
      msg.dataset.kind = 'error';
      if (e.code === 'pin_locked') {
        const until = e.data && e.data.lockedUntil ? new Date(e.data.lockedUntil * 1000) : null;
        msg.textContent = until ? t('chat.lock.locked_until', { time: until.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' }) }) : t('chat.lock.locked');
      } else if (e.code === 'wrong_pin') {
        const n = e.data && e.data.attemptsLeft;
        msg.textContent = n !== undefined ? t('chat.lock.wrong_left', { n }) : t('chat.lock.wrong');
      } else {
        msg.textContent = t('chat.error.generic');
      }
      input.value = '';
      input.focus();
    } finally {
      go.disabled = false;
    }
  }
  go.addEventListener('click', submit);
  input.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') submit();
  });
}
