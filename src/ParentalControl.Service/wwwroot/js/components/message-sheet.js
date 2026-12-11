// Message sheet: a text to the child's PC, optional answer options, target screen, urgent switch.
//
// openMessageSheet({ username, onSubmit({ message, urgency, targetDisplay, customOptions }) }) -> { close() }
//   message: required, trimmed; Send stays disabled while blank.
//   urgency: 'NORMAL' | 'URGENT'. targetDisplay: -1 automatic, 0 monitor 1, 1 monitor 2.
//   customOptions: answer chips with "|" removed and blanks ignored, joined with "|"; null when none.
//   A non-empty answer typed in the new-answer field but not yet added counts as one more chip.
//   The sheet closes first, then onSubmit runs once. Send carries data-needs-pc.
// Depends on dom, icon, sheet and i18n only.
import { el, icon } from '/assets/js/components/dom.js';
import { openSheet } from '/assets/js/components/sheet.js';
import { t } from '/assets/js/i18n.js';

let switchCount = 0;

export function openMessageSheet({ username, onSubmit }) {
  const options = [];
  let urgent = false;
  let submitted = false;

  const textarea = el('textarea', {
    class: 'field', rows: 3, 'aria-label': t('component.message.label'), onInput: refreshSend
  });

  const chipList = el('div', { class: 'option-chips' });

  function renderOptions() {
    chipList.replaceChildren(...options.map((option, index) => el('span', { class: 'chip chip-removable' },
      option,
      el('button', {
        type: 'button', class: 'chip-remove',
        'aria-label': t('component.message.option_remove', { option }),
        onClick: () => { options.splice(index, 1); renderOptions(); }
      }, icon('close', 16)))));
  }

  const addInput = el('input', {
    type: 'text', class: 'field', maxlength: 60, autocomplete: 'off',
    placeholder: t('component.message.option_new'), 'aria-label': t('component.message.option_new'),
    onKeydown: e => { if (e.key === 'Enter') { e.preventDefault(); addOption(); } }
  });

  function addOption() {
    const clean = addInput.value.replace(/\|/g, '').trim();
    addInput.value = '';
    if (!clean) return;
    options.push(clean);
    renderOptions();
  }

  const monitor = el('select', { class: 'field', value: '-1' },
    el('option', { value: '-1' }, t('component.message.monitor_auto')),
    el('option', { value: '0' }, t('component.message.monitor_1')),
    el('option', { value: '1' }, t('component.message.monitor_2')));

  const urgentLabelId = `message-urgent-${++switchCount}`;
  const urgentSwitch = el('button', {
    type: 'button', role: 'switch', class: 'switch', 'aria-checked': 'false',
    'aria-labelledby': urgentLabelId,
    onClick: () => {
      urgent = !urgent;
      urgentSwitch.setAttribute('aria-checked', urgent ? 'true' : 'false');
    }
  });

  function refreshSend() {
    send.disabled = !textarea.value.trim();
  }

  function submitMessage() {
    const message = textarea.value.trim();
    if (!message || submitted) return;
    submitted = true;
    const pending = addInput.value.replace(/\|/g, '').trim();
    const answers = pending ? [...options, pending] : options;
    sheet.close();
    onSubmit({
      message,
      urgency: urgent ? 'URGENT' : 'NORMAL',
      targetDisplay: parseInt(monitor.value, 10),
      customOptions: answers.length ? answers.join('|') : null
    });
  }

  const send = el('button', {
    type: 'button', class: 'btn btn-primary btn-block', 'data-needs-pc': true, disabled: true,
    onClick: submitMessage
  }, t('component.message.send'));

  const sheet = openSheet({
    title: t('component.message.title', { user: username }),
    content: el('div', { class: 'sheet-stack' },
      textarea,
      el('div', { class: 'sheet-group' },
        el('span', { class: 'field-label' }, t('component.message.options')),
        chipList,
        el('p', { class: 'sheet-note' }, t('component.message.options_hint')),
        el('div', { class: 'option-add' }, addInput,
          el('button', { type: 'button', class: 'btn btn-raised btn-small', onClick: addOption },
            t('component.message.option_add')))),
      el('label', { class: 'setting-row' },
        el('span', { class: 'setting-label' }, t('component.message.monitor')), monitor),
      el('div', { class: 'setting-row' },
        el('span', { class: 'setting-label', id: urgentLabelId }, t('component.message.urgent')), urgentSwitch),
      send,
      el('p', { class: 'sheet-note' }, t('component.message.note', { user: username })))
  });

  renderOptions();
  return { close: () => sheet.close() };
}
