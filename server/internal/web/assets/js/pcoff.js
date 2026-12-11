import { loadI18n, t } from '/v/assets/js/i18n.js';
import { postJSON } from '/v/assets/js/webauthn.js';

const status = document.getElementById('status');
const list = document.getElementById('queue');

function say(kind, key) {
  status.dataset.kind = kind;
  status.textContent = key ? t(key) : '';
}

function kindLabel(it) {
  return it.kind === 'schedule_change' ? t('offline.kind_schedule') : t('offline.kind_time', { n: it.minutes || 0 });
}

function statusLabel(it) {
  if (it.status === 'queued') return t('offline.st_queued');
  if (it.status === 'applied') return t('offline.st_applied');
  return t('offline.st_dropped') + (it.code ? ' (' + it.code + ')' : '');
}

async function load() {
  const res = await fetch('/api/request/state', { credentials: 'same-origin' });
  if (!res.ok) { say('error', 'offline.error'); return; }
  const data = await res.json();
  list.replaceChildren();
  for (const it of data.queued || []) {
    const li = document.createElement('li');
    const a = document.createElement('span');
    a.textContent = kindLabel(it);
    const b = document.createElement('span');
    b.className = 'muted';
    b.textContent = statusLabel(it);
    li.append(a, b);
    list.append(li);
  }
}

document.getElementById('ask').addEventListener('submit', async (e) => {
  e.preventDefault();
  const send = document.getElementById('send');
  send.disabled = true;
  say('', '');
  const body = {
    requestType: 'extension',
    minutes: Number(document.getElementById('minutes').value),
    reason: document.getElementById('reason').value,
  };
  const res = await postJSON('/api/request', body);
  if (res.status === 202) say('ok', 'offline.saved');
  else if (res.data && res.data.code === 'queue.pending') say('error', 'offline.pending');
  else if (res.data && res.data.code === 'queue.full') say('error', 'offline.full');
  else say('error', 'offline.error');
  send.disabled = false;
  await load();
});

await loadI18n();
await load();
