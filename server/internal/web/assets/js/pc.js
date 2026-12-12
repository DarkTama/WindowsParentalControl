// The PC session page. The Agent opens /pc#<token>; the fragment never reaches
// the server, and this script removes it from the address bar before anything
// else, then posts it once. On success the server has set the cookie and names
// where to go (/chat or /chat#/ask).
import { loadI18n, t } from '/v/assets/js/i18n.js';

const status = document.getElementById('status');

function say(kind, key) {
  status.dataset.kind = kind;
  status.textContent = t(key);
}

// Only same-site chat targets are followed.
function safeTarget(r) {
  return typeof r === 'string' && /^\/chat(#\/[a-z]*)?$/.test(r) ? r : '/chat';
}

async function main() {
  const token = decodeURIComponent(location.hash.replace(/^#/, ''));
  if (location.hash) history.replaceState(null, '', location.pathname);
  await loadI18n();
  if (!token) return say('error', 'pc.invalid');
  let res;
  try {
    res = await fetch('/api/vps/pcsession/redeem', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    });
  } catch {
    return say('error', 'pc.failed');
  }
  if (res.status === 429) return say('error', 'pc.tooMany');
  const body = await res.json().catch(() => ({}));
  if (!res.ok || !body.ok) return say('error', res.status === 400 ? 'pc.invalid' : 'pc.failed');
  location.replace(safeTarget(body.redirect));
}

main();
