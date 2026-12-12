// Strings for the family screens. Language: the device's saved choice (pc.lang), then the admin's
// preset (pc_dl cookie from the server), then Indonesian; never the browser's language.
// The dictionaries are assets/i18n/{id,en}.json; a missing key shows the key itself.

let dict = {};

export function pickLang(doc = globalThis.document, storage = globalThis.localStorage) {
  try {
    const saved = storage && storage.getItem('pc.lang');
    if (saved === 'en' || saved === 'id') return saved;
  } catch (e) { /* no storage: use the admin's preset */ }
  const m = doc && typeof doc.cookie === 'string' && /(?:^|;\s*)pc_dl=(en|id)(?:;|$)/.exec(doc.cookie);
  return m ? m[1] : 'id';
}

// Values every string may use, set once the page knows them ({admin}: the admin's name).
// A string that asks for {admin} before the name is known says the plain word "admin".
let shared = {};

export function setVars(map) {
  shared = { ...shared, ...map };
}

export function t(key, vars) {
  let s = Object.prototype.hasOwnProperty.call(dict, key) ? dict[key] : key;
  const all = { admin: 'admin', ...shared, ...(vars || {}) };
  for (const k of Object.keys(all)) s = s.split('{' + k + '}').join(String(all[k]));
  return s;
}

// setDict is for tests and for a page that already has the dictionary.
export function setDict(d) {
  dict = d && typeof d === 'object' ? d : {};
}

export async function loadI18n(fetchImpl = globalThis.fetch) {
  const lang = pickLang();
  if (globalThis.document) document.documentElement.lang = lang;
  try {
    const res = await fetchImpl('/v/assets/fam/i18n/' + lang + '.json', { credentials: 'same-origin' });
    if (res.ok) dict = await res.json();
  } catch (e) { /* keys stay visible; the screen still works */ }
  return lang;
}
