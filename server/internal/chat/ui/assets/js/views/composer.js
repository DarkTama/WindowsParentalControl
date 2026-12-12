import { el, icon, iconButton } from '../dom.js';
import { t, errorText } from '../i18n.js';
import { CHAT } from '../config.js';
import { pack } from '../imagepack.js';
import { toast } from './sheet.js';

// The message box. Drafts are kept per conversation while the page is open.
export function createComposer(ctx) {
  const drafts = new Map();
  let convId = 0;
  let reply = null;
  let busy = false;

  const area = el('textarea', {
    class: 'field composer-input',
    rows: 1,
    maxlength: CHAT.messageChars,
    placeholder: t('chat.placeholder'),
    'aria-label': t('chat.placeholder'),
    enterkeyhint: 'send',
  });
  const counter = el('span', { class: 'composer-count muted', hidden: true });
  const replyBar = el('div', { class: 'reply-bar', hidden: true });
  const fileInput = el('input', { type: 'file', accept: 'image/*', hidden: true, 'aria-hidden': 'true', tabindex: '-1' });
  const status = el('div', { class: 'composer-status muted', role: 'status', hidden: true });
  const attachBtn = iconButton('attach', t('chat.attach'), () => fileInput.click(), { class: 'icon-btn composer-attach' });
  const sendBtn = el('button', { type: 'button', class: 'btn btn-primary composer-send', 'aria-label': t('chat.send') }, icon('send'));
  const root = el('div', { class: 'composer' }, replyBar, status, el('div', { class: 'composer-row' }, attachBtn, el('div', { class: 'composer-field' }, area, counter), sendBtn), fileInput);

  function grow() {
    area.style.height = 'auto';
    area.style.height = Math.min(area.scrollHeight, 160) + 'px';
    const left = CHAT.messageChars - area.value.length;
    counter.hidden = left > 200;
    counter.textContent = String(left);
  }

  function renderReply() {
    while (replyBar.firstChild) replyBar.removeChild(replyBar.firstChild);
    replyBar.hidden = !reply;
    if (!reply) return;
    replyBar.append(
      el('div', { class: 'reply-text' }, el('strong', { text: reply.name }), el('span', { text: reply.preview })),
      iconButton('close', t('chat.reply_cancel'), () => composer.setReply(null)),
    );
  }

  async function sendText() {
    const body = area.value.trim();
    if (!body || !convId || busy) return;
    area.value = '';
    drafts.delete(convId);
    grow();
    const replyTo = reply ? reply.id : 0;
    composer.setReply(null);
    try {
      await ctx.send({ conv: convId, kind: 'text', body, replyTo });
    } catch (e) {
      area.value = body; // keep what was typed
      grow();
      toast(e && e.code && ['outbox_full', 'images_full', 'image_too_large'].includes(e.code) ? t('chat.outbox.' + e.code) : errorText(e && e.code), { kind: 'error' });
    }
  }

  async function sendImage(file) {
    if (!file || !convId) return;
    busy = true;
    status.hidden = false;
    status.textContent = t('chat.image.preparing');
    try {
      const packed = await pack(file);
      const caption = area.value.trim();
      const replyTo = reply ? reply.id : 0;
      await ctx.send({ conv: convId, kind: 'image', body: caption, replyTo, blob: packed.file, payload: { thumb: packed.thumb, w: packed.w, h: packed.h, mime: packed.mime } });
      area.value = '';
      drafts.delete(convId);
      composer.setReply(null);
      grow();
    } catch (e) {
      toast(e && e.code && ['outbox_full', 'images_full', 'image_too_large'].includes(e.code) ? t('chat.outbox.' + e.code) : t('chat.image.failed'), { kind: 'error' });
    } finally {
      busy = false;
      status.hidden = true;
      fileInput.value = '';
    }
  }

  sendBtn.addEventListener('click', sendText);
  area.addEventListener('input', () => {
    if (convId) drafts.set(convId, area.value);
    grow();
  });
  area.addEventListener('keydown', (e) => {
    // Enter sends with a hardware keyboard; on a phone the key makes a new line.
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && ctx.hasFinePointer()) {
      e.preventDefault();
      sendText();
    }
  });
  fileInput.addEventListener('change', () => sendImage(fileInput.files && fileInput.files[0]));

  const composer = {
    root,
    open(id, { canPost }) {
      if (convId) drafts.set(convId, area.value);
      convId = id;
      area.value = drafts.get(id) || '';
      reply = null;
      renderReply();
      root.hidden = !canPost;
      grow();
    },
    setReply(r) {
      reply = r;
      renderReply();
      if (r) area.focus();
    },
    focus: () => area.focus(),
  };
  return composer;
}
