// openLockSheet({ username, sessionId }): lock a session after an optional warning, or force sign-out.
import { t } from '/assets/js/i18n.js';
import { el } from '/assets/js/components/dom.js';
import { openSheet } from '/assets/js/components/sheet.js';
import { api } from '/assets/js/admin/api.js';
import { applyOnline, confirmSheet, runAction } from '/assets/js/admin/ui.js';

const DELAYS = [
  { seconds: 0, key: 'admin.lock.delay_0' },
  { seconds: 15, key: 'admin.lock.delay_15' },
  { seconds: 30, key: 'admin.lock.delay_30' },
  { seconds: 60, key: 'admin.lock.delay_60' }
];

function lock(username, sessionId, seconds) {
  runAction({
    key: `lock:${sessionId}`,
    run: () => api('/api/admin/lock-session', { body: { sessionId, seconds } }),
    failMessage: t('admin.fail.generic'),
    doneMessage: t('admin.lock.locked_done', { user: username })
  });
}

async function forceLogoff(username, sessionId) {
  const confirmed = await confirmSheet({
    title: t('admin.lock.logoff_action'),
    body: t('admin.lock.logoff_confirm', { user: username }),
    confirmLabel: t('admin.lock.logoff_action'),
    danger: true,
    needsPc: true
  });
  if (!confirmed) return;
  runAction({
    key: `logoff:${sessionId}`,
    run: () => api('/api/admin/force-logoff', { body: { sessionId } }),
    failMessage: t('admin.fail.generic'),
    doneMessage: t('admin.event.forced_logout', { user: username })
  });
}

export function openLockSheet({ username, sessionId }) {
  let seconds = 15;
  let sheet = null;

  const confirm = el('button', {
    type: 'button', class: 'btn btn-primary btn-block', 'data-needs-pc': true,
    onClick: () => { sheet.close(); lock(username, sessionId, seconds); }
  });

  const options = DELAYS.map(delay => el('button', {
    type: 'button', class: 'chip lock-delay',
    onClick: () => select(delay.seconds)
  }, t(delay.key)));

  function select(value) {
    seconds = value;
    options.forEach((option, i) => option.setAttribute('aria-pressed', String(DELAYS[i].seconds === value)));
    confirm.textContent = value === 0 ? t('admin.lock.confirm_now') : t('admin.lock.confirm_in', { seconds: value });
  }
  select(seconds);

  const logoff = el('button', {
    type: 'button', class: 'btn btn-quiet btn-danger btn-block', 'data-needs-pc': true,
    onClick: () => { sheet.close(); forceLogoff(username, sessionId); }
  }, t('admin.lock.logoff'));

  sheet = openSheet({
    title: t('admin.lock.title', { user: username }),
    subtitle: t('admin.lock.intro', { user: username }),
    content: el('div', { class: 'sheet-actions' },
      el('div', { class: 'field-label', id: 'lockDelayLabel' }, t('admin.lock.delay_label')),
      el('div', { class: 'lock-delays', role: 'group', 'aria-labelledby': 'lockDelayLabel' }, options),
      confirm,
      logoff)
  });
  applyOnline(sheet.root);
}
