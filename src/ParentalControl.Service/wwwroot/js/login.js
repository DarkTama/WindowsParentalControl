// Login page boot: theme, ID/EN language, the header toggles and the ?error=1 message.
// The server's default language is 'id'; the login page has no settings access.
import { initTheme, setTheme, getTheme } from '/assets/js/theme.js';
import { initI18n, t, setLang } from '/assets/js/i18n.js';

const THEME_ORDER = ['system', 'light', 'dark'];

const themeBtn = document.getElementById('theme-toggle');
const langBtn = document.getElementById('lang-toggle');
const errorBox = document.getElementById('login-error');

function currentLang() {
  return document.documentElement.lang === 'en' ? 'en' : 'id';
}

function renderControls() {
  themeBtn.textContent = `${t('login.theme.label')}: ${t(`login.theme.${getTheme()}`)}`;
  langBtn.textContent = `${t('login.lang.label')}: ${t(`login.lang.${currentLang()}`)}`;
}

themeBtn.addEventListener('click', () => {
  const next = THEME_ORDER[(THEME_ORDER.indexOf(getTheme()) + 1) % THEME_ORDER.length];
  setTheme(next);
  renderControls();
});

langBtn.addEventListener('click', async () => {
  await setLang(currentLang() === 'en' ? 'id' : 'en');
  renderControls();
});

async function boot() {
  initTheme();
  await initI18n('id');
  errorBox.hidden = new URLSearchParams(location.search).get('error') !== '1';
  renderControls();
}

boot();
