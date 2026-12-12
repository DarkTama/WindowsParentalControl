// ID/EN dictionary and language switch.
// The language is kept per device in localStorage (pc.lang). Every storage
// access is wrapped in try/catch, so the page still works without it and
// falls back to the server's language_preset.

const STORE_KEY = 'pc.lang';
const SUPPORTED = ['id', 'en'];

let current = 'id';
const dictionaries = {};

function readStoredLang() {
  try {
    const value = localStorage.getItem(STORE_KEY);
    return SUPPORTED.includes(value) ? value : null;
  } catch (e) {
    return null;
  }
}

function writeStoredLang(lang) {
  try {
    localStorage.setItem(STORE_KEY, lang);
  } catch (e) {
    // Storage blocked: the choice lasts for this page view only.
  }
}

async function loadDictionary(lang) {
  if (dictionaries[lang]) return;
  try {
    const res = await fetch(`/assets/i18n/${lang}.json`, { cache: 'no-cache' });
    if (!res.ok) throw new Error(String(res.status));
    dictionaries[lang] = await res.json();
  } catch (e) {
    dictionaries[lang] = {};
  }
}

function lookup(lang, key) {
  const dict = dictionaries[lang];
  return dict && Object.prototype.hasOwnProperty.call(dict, key) ? dict[key] : undefined;
}

// Values every string may use. {admin} is the admin's own name; until the page knows it, "admin".
let shared = { admin: 'admin' };

export function setAdminName(name) {
  const clean = typeof name === 'string' ? name.trim() : '';
  shared = { ...shared, admin: clean || 'admin' };
}

// Fills {admin} in a text that does not come from the dictionary.
export function fillAdmin(text) {
  return String(text).split('{admin}').join(shared.admin);
}

function interpolate(text, vars) {
  const all = vars ? { ...shared, ...vars } : shared;
  return text.replace(/\{([A-Za-z0-9_]+)\}/g, (match, name) =>
    Object.prototype.hasOwnProperty.call(all, name) ? String(all[name]) : match);
}

export async function initI18n(serverDefault) {
  const fallback = SUPPORTED.includes(serverDefault) ? serverDefault : 'id';
  current = readStoredLang() || fallback;
  await Promise.all([loadDictionary('id'), loadDictionary(current)]);
  applyI18n();
}

export function t(key, vars) {
  // Current language, then id, then the key itself. Never blank text.
  const text = lookup(current, key) || lookup('id', key) || key;
  return interpolate(text, vars);
}

// Counts: both keys are written literally at the call site, e.g.
// tn(left, 'admin.home.min_left_one', 'admin.home.min_left'). {count} is filled in too.
export function tn(count, oneKey, otherKey, vars) {
  return t(Number(count) === 1 ? oneKey : otherKey, { count, ...vars });
}

export function getLang() {
  return current;
}

export async function setLang(lang) {
  if (!SUPPORTED.includes(lang)) return;
  current = lang;
  writeStoredLang(lang);
  await loadDictionary(lang);
  applyI18n();
}

export function applyI18n(root = document) {
  document.documentElement.lang = current;
  root.querySelectorAll('[data-i18n]').forEach(el => {
    el.textContent = t(el.dataset.i18n);
  });
  root.querySelectorAll('[data-i18n-placeholder]').forEach(el => {
    el.setAttribute('placeholder', t(el.dataset.i18nPlaceholder));
  });
  root.querySelectorAll('[data-i18n-aria]').forEach(el => {
    el.setAttribute('aria-label', t(el.dataset.i18nAria));
  });
  root.querySelectorAll('[data-i18n-title]').forEach(el => {
    el.setAttribute('title', t(el.dataset.i18nTitle));
  });
}
