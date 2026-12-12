import { loadI18n, t } from '/v/assets/js/i18n.js';
import { mountPrefs } from '/v/assets/js/prefs.js';
import { postJSON } from '/v/assets/js/webauthn.js';

const status = document.getElementById('status');

function say(kind, key) {
  status.dataset.kind = kind;
  status.textContent = key ? t(key) : '';
}

function fill(ul, rows, emptyKey) {
  ul.replaceChildren();
  if (!rows.length) {
    const li = document.createElement('li');
    li.className = 'empty';
    li.textContent = t(emptyKey);
    ul.append(li);
    return;
  }
  for (const r of rows) ul.append(r);
}

function line(text, button) {
  const li = document.createElement('li');
  const span = document.createElement('span');
  span.textContent = text;
  li.append(span);
  if (button) li.append(button);
  return li;
}

function revokeButton(id) {
  const b = document.createElement('button');
  b.type = 'button';
  b.className = 'btn btn-danger';
  b.textContent = t('offline.revoke');
  b.addEventListener('click', async () => {
    b.disabled = true;
    const res = await postJSON('/api/vps/devices/revoke', { id });
    say(res.ok ? 'ok' : 'error', res.ok ? 'offline.revoked' : 'offline.error');
    await load();
  });
  return b;
}

async function load() {
  const res = await fetch('/api/vps/offline', { credentials: 'same-origin' });
  if (res.status === 401) { location.replace('/v/login.html?next=%2Fadmin'); return; }
  if (!res.ok) { say('error', 'offline.error'); return; }
  const data = await res.json();
  fill(document.getElementById('queue'),
    (data.queuedByChild || []).filter(c => c.queued > 0).map(c => line(t('offline.queue_line', { name: c.name, n: c.queued }))),
    'offline.queue_empty');
  fill(document.getElementById('devices'),
    (data.devices || []).filter(d => !d.revoked).map(d => line((d.childName || '') + ' - ' + (d.name || ''), revokeButton(d.id))),
    'offline.devices_empty');
  fill(document.getElementById('passkeys'),
    (data.passkeys || []).map(p => line(p.name || '-')),
    'offline.passkeys_empty');
}

await loadI18n();
mountPrefs();
await load();

// When the PC comes back, leave for where the visitor was going; the server's / routing does the rest.
function nextPath() {
  const n = new URLSearchParams(location.search).get('next') || '';
  const ok = /^\/(admin|request)(\/|$)/.test(n);
  return ok ? n : '/';
}

let checking = false;
async function checkOnline() {
  if (checking || document.visibilityState !== 'visible') return;
  checking = true;
  try {
    const res = await fetch('/api/vps/online', { credentials: 'same-origin', cache: 'no-store' });
    if (res.ok && (await res.json()).online === true) location.replace(nextPath());
  } catch (e) { /* network blip: try again on the next tick */ }
  checking = false;
}

setInterval(checkOnline, 5000);
document.addEventListener('visibilitychange', checkOnline);
checkOnline();
