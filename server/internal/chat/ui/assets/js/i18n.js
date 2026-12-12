// Tiny i18n for the chat page. Indonesian is the default; English when the
// browser or the saved choice (same key as the other VPS pages) says so.
// Other folders (the family UI) add their own strings with addStrings().
let dict = {};

export function pickLang(storage, nav) {
  try {
    const saved = storage && storage.getItem('pc.lang');
    if (saved === 'en' || saved === 'id') return saved;
  } catch {
    /* no storage: follow the browser */
  }
  const l = ((nav && nav.language) || 'id').toLowerCase();
  return l.startsWith('en') ? 'en' : 'id';
}

export function t(key, vars) {
  let s = Object.prototype.hasOwnProperty.call(dict, key) ? dict[key] : key;
  if (vars) for (const k of Object.keys(vars)) s = s.split('{' + k + '}').join(String(vars[k]));
  return s;
}

export function addStrings(map) {
  dict = { ...dict, ...map };
}

export function setStrings(map) {
  dict = { ...map };
}

// Loads /v/assets/chat/i18n/<lang>.json (plus extra urls, ignoring failures).
export async function loadStrings(lang, fetchFn, urls) {
  for (const base of urls) {
    try {
      const res = await fetchFn(`${base}/${lang}.json`, { credentials: 'same-origin' });
      if (res.ok) addStrings(await res.json());
    } catch {
      /* keys stay visible; the page still works */
    }
  }
}

export function has(key) {
  return Object.prototype.hasOwnProperty.call(dict, key);
}

// A server error code as words: chat.error.<code>, then the family's error.<code>, then a generic line.
export function errorText(code) {
  if (code && has('chat.error.' + code)) return t('chat.error.' + code);
  if (code && has('error.' + code)) return t('error.' + code);
  return t('chat.error.generic');
}
