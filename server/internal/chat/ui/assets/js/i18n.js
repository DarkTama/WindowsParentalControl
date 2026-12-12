// Tiny i18n for the chat page. A choice saved on this device (pc.lang, shared
// with the other VPS pages) wins; otherwise the admin's language preset, which
// the server sends as the pc_dl cookie; otherwise Indonesian. Never the
// browser's language: a phone set to English showed English to an Indonesian family.
// Other folders (the family UI) add their own strings with addStrings().
let dict = {};

export function pickLang(storage, doc) {
  try {
    const saved = storage && storage.getItem('pc.lang');
    if (saved === 'en' || saved === 'id') return saved;
  } catch {
    /* no storage: use the admin's preset */
  }
  const m = doc && typeof doc.cookie === 'string' && /(?:^|;\s*)pc_dl=(en|id)(?:;|$)/.exec(doc.cookie);
  return m ? m[1] : 'id';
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
