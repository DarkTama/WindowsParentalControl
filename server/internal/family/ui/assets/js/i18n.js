// Strings for the family screens. Indonesian is the default; English when the browser asks for it.
// The dictionaries are assets/i18n/{id,en}.json; a missing key shows the key itself.

let dict = {};

export function pickLang(nav = globalThis.navigator, storage = globalThis.localStorage) {
  try {
    const saved = storage && storage.getItem('pc.lang');
    if (saved === 'en' || saved === 'id') return saved;
  } catch (e) { /* no storage: follow the browser */ }
  const l = String((nav && nav.language) || 'id').toLowerCase();
  return l.startsWith('en') ? 'en' : 'id';
}

export function t(key, vars) {
  let s = Object.prototype.hasOwnProperty.call(dict, key) ? dict[key] : key;
  if (vars) for (const k of Object.keys(vars)) s = s.split('{' + k + '}').join(String(vars[k]));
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
