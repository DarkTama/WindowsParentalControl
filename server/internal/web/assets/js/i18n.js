// Tiny i18n for the pages the VPS serves. Indonesian is the default; English when the browser asks for it.
let dict = {};

export function pickLang() {
  try {
    const saved = localStorage.getItem('pc.lang');
    if (saved === 'en' || saved === 'id') return saved;
  } catch (e) { /* no storage: follow the browser */ }
  const l = (navigator.language || 'id').toLowerCase();
  return l.startsWith('en') ? 'en' : 'id';
}

export function t(key, vars) {
  let s = Object.prototype.hasOwnProperty.call(dict, key) ? dict[key] : key;
  if (vars) for (const k of Object.keys(vars)) s = s.split('{' + k + '}').join(String(vars[k]));
  return s;
}

export async function loadI18n() {
  const lang = pickLang();
  document.documentElement.lang = lang;
  try {
    const res = await fetch('/v/assets/i18n/' + lang + '.json', { credentials: 'same-origin' });
    if (res.ok) dict = await res.json();
  } catch (e) { /* keys stay visible; the page still works */ }
  for (const el of document.querySelectorAll('[data-i18n]')) el.textContent = t(el.dataset.i18n);
  for (const el of document.querySelectorAll('[data-i18n-placeholder]')) el.setAttribute('placeholder', t(el.dataset.i18nPlaceholder));
  return lang;
}
