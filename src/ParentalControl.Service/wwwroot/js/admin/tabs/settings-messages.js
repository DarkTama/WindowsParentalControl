// Settings tab: the eight messages shown on the child's PC, each edited in its own sheet.
import { t } from '/assets/js/i18n.js';
import { el } from '/assets/js/components/dom.js';
import { openSheet } from '/assets/js/components/sheet.js';
import { api } from '/assets/js/admin/api.js';
import { store } from '/assets/js/admin/store.js';
import { runAction, isBusy, toast, applyOnline } from '/assets/js/admin/ui.js';

const MAX_LENGTH = 500;

// name is the API name; vars are the placeholders the service fills in for that message.
const MESSAGES = [
  { name: 'limitWarn', key: 'admin.msg.limit_warn', vars: '{minutes}' },
  { name: 'curfewWarn', key: 'admin.msg.curfew_warn', vars: '{curfew_end}, {minutes}' },
  { name: 'limitReached', key: 'admin.msg.limit_reached' },
  { name: 'curfewReached', key: 'admin.msg.curfew_reached' },
  { name: 'loginDeniedLimit', key: 'admin.msg.login_denied_limit' },
  { name: 'loginDeniedCurfew', key: 'admin.msg.login_denied_curfew' },
  { name: 'remoteLock', key: 'admin.msg.remote_lock' },
  { name: 'bonusGranted', key: 'admin.msg.extra_granted', vars: '{minutes}' }
];

function saveMessage(name, text) {
  let rejected = false;
  return runAction({
    key: `set:message:${name}`,
    failMessage: t('admin.settings.save_failed'),
    doneMessage: () => (rejected ? null : t('admin.msg.saved')),
    run: async () => {
      rejected = false;
      try {
        await api('/api/admin/settings', { body: { messages: { [name]: text } } });
      } catch (e) {
        // A refusal carries the service's own reason; retrying the same text would not help.
        if (e?.status !== 400 || !e.serverMessage) throw e;
        rejected = true;
        toast(e.serverMessage, { kind: 'error' });
        return;
      }
      await store.loadSettings();
    }
  });
}

function openEditor(message) {
  const settings = store.settings;
  const id = `msg-${message.name}`;
  const field = el('textarea', {
    id, class: 'field', rows: 5, maxlength: MAX_LENGTH, 'aria-describedby': `${id}-hint`,
    value: settings.messages[message.name] ?? ''
  });
  let sheet = null;
  const reset = el('button', {
    type: 'button', class: 'btn btn-block',
    onClick: () => { field.value = settings.messageDefaults?.[message.name] ?? ''; }
  }, t('admin.msg.reset'));
  const save = el('button', {
    type: 'button', class: 'btn btn-primary btn-block', 'data-needs-pc': true,
    onClick: () => {
      const text = field.value;
      sheet.close();
      saveMessage(message.name, text);
    }
  }, t('common.save'));

  sheet = openSheet({
    title: t(message.key),
    content: el('div', { class: 'sheet-stack' },
      el('div', { class: 'sheet-group' },
        el('label', { class: 'field-label', for: id }, t('admin.msg.label')),
        field,
        el('div', { id: `${id}-hint` },
          message.vars ? el('p', { class: 'sheet-note' }, t('admin.msg.placeholders', { list: message.vars })) : null,
          el('p', { class: 'sheet-note' }, t('admin.msg.empty_hint')))),
      reset,
      save)
  });
  applyOnline(sheet.root);
}

// messagesSection() -> { root, sync() }. sync() follows store.settings and only changes row texts.
export function messagesSection() {
  let opening = false;

  // Reads the settings again first, so the sheet never offers a text from before a language change.
  async function edit(message) {
    if (opening || isBusy('set:languagePreset') || isBusy(`set:message:${message.name}`)) return;
    opening = true;
    const route = location.hash;
    try {
      await store.loadSettings();
      if (location.hash !== route) return;
      if (store.settings?.messages) openEditor(message);
      else toast(t('admin.fail.generic'), { kind: 'error' });
    } finally {
      opening = false;
    }
  }

  const rows = MESSAGES.map(message => {
    const nameId = `msg-${message.name}-name`;
    const text = el('p', { class: 'msg-text' });
    const row = el('li', { class: 'msg-row' },
      el('div', { class: 'msg-main' },
        el('p', { class: 'msg-name', id: nameId }, t(message.key)),
        text),
      el('button', {
        type: 'button', class: 'btn btn-small', 'data-needs-pc': true, 'aria-describedby': nameId,
        onClick: () => edit(message)
      }, t('admin.msg.edit')));
    return { message, text, row };
  });

  const root = el('section', { class: 'card stack', 'aria-labelledby': 'set-messages-title' },
    el('h3', { class: 'section-title', id: 'set-messages-title' }, t('admin.msg.title')),
    el('p', { class: 'hint' }, t('admin.msg.hint')),
    el('ul', { class: 'msg-list' }, rows.map(r => r.row)));

  function sync() {
    for (const { message, text } of rows) {
      const value = store.settings?.messages?.[message.name] ?? '…';
      if (text.textContent !== value) text.textContent = value;
    }
  }

  return { root, sync };
}
