import { loadI18n, t } from '/v/assets/js/i18n.js';
import { mountPrefs } from '/v/assets/js/prefs.js';
import { supported, prepareGet, serializeGet, postJSON } from '/v/assets/js/webauthn.js';

const btn = document.getElementById('signin');
const remember = document.getElementById('remember');
const status = document.getElementById('status');

function say(kind, key) {
  status.dataset.kind = kind;
  status.textContent = key ? t(key) : '';
}

function nextPath() {
  const n = new URLSearchParams(location.search).get('next') || '';
  return n.startsWith('/') && !n.startsWith('//') && !n.startsWith('/\\') ? n : '/admin';
}

async function signIn() {
  btn.disabled = true;
  say('', 'login.working');
  try {
    const begin = await postJSON('/auth/login/begin', {});
    if (begin.status === 429) { say('error', 'login.error_rate'); return; }
    if (!begin.ok) { say('error', 'login.error_generic'); return; }
    const cred = await navigator.credentials.get(prepareGet(begin.data));
    const fin = await postJSON('/auth/login/finish', { credential: serializeGet(cred), remember: remember.checked });
    if (fin.status === 429) { say('error', 'login.error_rate'); return; }
    if (!fin.ok) { say('error', 'login.error_failed'); return; }
    say('ok', 'login.done');
    location.replace(nextPath());
  } catch (e) {
    say('error', e && e.name === 'NotAllowedError' ? 'login.error_cancelled' : 'login.error_generic');
  } finally {
    btn.disabled = false;
  }
}

await loadI18n();
mountPrefs();
if (!supported()) {
  say('error', 'login.error_unsupported');
  btn.disabled = true;
} else {
  btn.addEventListener('click', signIn);
}
