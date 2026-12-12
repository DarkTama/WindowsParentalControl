// Decline sheet: one reason from five rows, or the parent's own text.
//
// openDeclineSheet({ username, requestedMinutes, quote, childLang: 'id'|'en', onSubmit(reason) }) -> { close() }
//   quote: the child's own words, shown under the title. requestedMinutes is accepted for the
//   caller's convenience and not shown (the title key has no count).
//   Non-blank custom text wins over the selected row. The reason sent is the sentence below in
//   childLang (the server's language_preset, which the child reads), never the button label.
//   The sheet closes first, then onSubmit runs once. Submit carries data-needs-pc.
// Sentences are Telegram's, verbatim (PopupText.DeclineReason in Core). Depends on dom, sheet and i18n only.
import { el } from '/assets/js/components/dom.js';
import { openSheet } from '/assets/js/components/sheet.js';
import { t, fillAdmin } from '/assets/js/i18n.js';

const REASONS = {
  id: { homework: 'Selesaikan tugas sekolah terlebih dahulu.', bedtime: 'Sudah waktunya tidur/istirahat.', meal: 'Waktunya makan bersama keluarga.', rules: 'Waktu bermain dibatasi karena melanggar aturan.', none: 'Permintaan ditolak oleh {admin}.' },
  en: { homework: 'Finish your schoolwork first.', bedtime: 'It is time to sleep and rest.', meal: 'It is time for a family meal.', rules: 'Play time is limited because a rule was broken.', none: '{admin} declined the request.' }
};

const CHOICES = [
  ['homework', 'component.decline.homework'],
  ['bedtime', 'component.decline.bedtime'],
  ['meal', 'component.decline.meal'],
  ['rules', 'component.decline.rules'],
  ['none', 'component.decline.none']
];

export function openDeclineSheet({ username, quote, childLang, onSubmit }) {
  const lang = REASONS[childLang] ? childLang : 'id';
  let selected = 'none';
  let submitted = false;

  const rows = CHOICES.map(([id, key]) => el('button', {
    type: 'button', role: 'radio', class: 'choice', 'data-choice': id,
    'aria-checked': id === selected ? 'true' : 'false', tabindex: id === selected ? 0 : -1,
    onClick: () => select(id)
  }, t(key)));

  function select(id) {
    selected = id;
    CHOICES.forEach(([choice], i) => {
      const on = choice === id;
      rows[i].setAttribute('aria-checked', on ? 'true' : 'false');
      rows[i].tabIndex = on ? 0 : -1;
    });
  }

  // Arrow keys move and select within the group, as for native radios.
  function onGroupKey(e) {
    const step = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1 }[e.key];
    if (!step) return;
    e.preventDefault();
    const index = (CHOICES.findIndex(([id]) => id === selected) + step + CHOICES.length) % CHOICES.length;
    select(CHOICES[index][0]);
    rows[index].focus();
  }

  const group = el('div', {
    class: 'choice-group', role: 'radiogroup', 'aria-label': t('component.decline.reason_label', { user: username }),
    onKeydown: onGroupKey
  }, rows);

  const custom = el('input', {
    type: 'text', class: 'field', maxlength: 200, autocomplete: 'off',
    placeholder: t('component.decline.custom'), 'aria-label': t('component.decline.custom')
  });

  function send() {
    if (submitted) return;
    submitted = true;
    const typed = custom.value.trim();
    const reason = typed || fillAdmin(REASONS[lang][selected]);
    sheet.close();
    onSubmit(reason);
  }

  const submit = el('button', {
    type: 'button', class: 'btn btn-danger-solid btn-block', 'data-needs-pc': true, onClick: send
  }, t('component.decline.submit'));

  const sheet = openSheet({
    title: t('component.decline.title', { user: username }),
    subtitle: quote ? `“${quote}”` : undefined,
    content: el('div', { class: 'sheet-stack' },
      el('span', { class: 'field-label' }, t('component.decline.reason_label', { user: username })),
      group,
      custom,
      submit)
  });

  sheet.root.classList.add('sheet-quote');
  // The dialog focuses its first focusable row, which can be an unchecked one (tabindex -1).
  rows.find(row => row.getAttribute('aria-checked') === 'true')?.focus();
  return { close: () => sheet.close() };
}
