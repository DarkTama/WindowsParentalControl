// Theme and language buttons for the pages the VPS serves. Choices live in this browser only.
import { t, pickLang } from '/v/assets/js/i18n.js';

const THEME_KEY = 'pc.theme';
const LANG_KEY = 'pc.lang';

function store(key, value) {
  try { localStorage.setItem(key, value); } catch (e) { /* private mode: the choice lasts until reload */ }
}

function currentTheme() {
  let v = null;
  try { v = localStorage.getItem(THEME_KEY); } catch (e) { /* ignore */ }
  if (v === 'light' || v === 'dark') return v;
  return window.matchMedia && matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
}

export function applyTheme() {
  document.documentElement.dataset.theme = currentTheme();
}

// Call after loadI18n(): the labels come from the dictionary.
export function mountPrefs() {
  applyTheme();
  const bar = document.createElement('div');
  bar.className = 'prefs';
  const theme = document.createElement('button');
  theme.type = 'button';
  theme.className = 'btn btn-small';
  theme.textContent = t('prefs.theme');
  theme.addEventListener('click', () => {
    store(THEME_KEY, currentTheme() === 'light' ? 'dark' : 'light');
    applyTheme();
  });
  const lang = document.createElement('button');
  lang.type = 'button';
  lang.className = 'btn btn-small';
  lang.textContent = t('prefs.lang') + ' (' + pickLang().toUpperCase() + ')';
  lang.addEventListener('click', () => {
    store(LANG_KEY, pickLang() === 'en' ? 'id' : 'en');
    location.reload();
  });
  bar.append(theme, lang);
  document.body.prepend(bar);
}

applyTheme();
