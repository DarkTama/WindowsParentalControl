import { loadI18n, t } from '/v/assets/js/i18n.js';
import { mountPrefs } from '/v/assets/js/prefs.js';
import { supported, prepareCreate, serializeCreate, postJSON } from '/v/assets/js/webauthn.js';

const btn = document.getElementById('enroll');
const remember = document.getElementById('remember');
const nameInput = document.getElementById('name');
const status = document.getElementById('status');

// The token lives in the URL fragment so no log or referrer sees it. Read it once, then drop it from the address bar.
const token = decodeURIComponent(location.hash.replace(/^#/, ''));
if (token) history.replaceState(null, '', location.pathname);

function say(kind, key) {
  status.dataset.kind = kind;
  status.textContent = key ? t(key) : '';
}

async function enroll() {
  btn.disabled = true;
  say('', 'enroll.working');
  try {
    const begin = await postJSON('/auth/enroll/begin', { token });
    if (begin.status === 429) { say('error', 'enroll.error_rate'); return; }
    if (!begin.ok) { say('error', 'enroll.error_invalid'); return; }
    const cred = await navigator.credentials.create(prepareCreate(begin.data));
    const fin = await postJSON('/auth/enroll/finish', { token, name: nameInput.value.trim(), remember: remember.checked, credential: serializeCreate(cred) });
    if (!fin.ok) { say('error', fin.status === 429 ? 'enroll.error_rate' : 'enroll.error_invalid'); return; }
    say('ok', 'enroll.done');
    document.getElementById('form').hidden = true;
    // The server signed this browser in with the passkey it just saved.
    location.replace('/admin');
  } catch (e) {
    say('error', e && e.name === 'NotAllowedError' ? 'enroll.error_cancelled' : 'enroll.error_generic');
  } finally {
    btn.disabled = false;
  }
}

await loadI18n();
mountPrefs();
if (!token) {
  say('error', 'enroll.error_no_token');
  btn.disabled = true;
} else if (!supported()) {
  say('error', 'enroll.error_unsupported');
  btn.disabled = true;
} else {
  nameInput.value = t('enroll.name_default');
  btn.addEventListener('click', enroll);
}
