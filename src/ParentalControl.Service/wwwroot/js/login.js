// Login page boot: theme, ID/EN language, the header toggles, the six-box code field
// and the ?error=1 message. The server's default language is 'id'; the login page has
// no settings access. The form works without JS: the button submits the typed code.
import { initTheme, setTheme, getTheme } from '/assets/js/theme.js';
import { initI18n, t, setLang } from '/assets/js/i18n.js';

const THEME_ORDER = ['system', 'light', 'dark'];
const CODE_LENGTH = 6;

const themeBtn = document.getElementById('theme-toggle');
const langBtn = document.getElementById('lang-toggle');
const errorBox = document.getElementById('login-error');
const throttledBox = document.getElementById('login-throttled');
const form = document.getElementById('login-form');
const codeInput = document.getElementById('code');
const boxes = Array.from(document.querySelectorAll('.code-box'));

let autoSubmitted = false;

function currentLang() {
  return document.documentElement.lang === 'en' ? 'en' : 'id';
}

function renderControls() {
  themeBtn.textContent = `${t('login.theme.label')}: ${t(`login.theme.${getTheme()}`)}`;
  langBtn.textContent = `${t('login.lang.label')}: ${t(`login.lang.${currentLang()}`)}`;
}

// Keeps digits only, at most six. Pasted "481 920" and autofilled codes become "481920".
function digitsOnly(value) {
  return value.replace(/\D/g, '').slice(0, CODE_LENGTH);
}

// Shows the typed digits in the boxes; while the field has focus the next empty box gets the focus border.
function renderBoxes() {
  const digits = codeInput.value;
  const focused = document.activeElement === codeInput;
  const activeIndex = focused && digits.length < CODE_LENGTH ? digits.length : -1;
  boxes.forEach((box, i) => {
    box.textContent = digits[i] || '';
    box.classList.toggle('is-active', i === activeIndex);
  });
}

codeInput.addEventListener('input', () => {
  const digits = digitsOnly(codeInput.value);
  if (codeInput.value !== digits) codeInput.value = digits;
  renderBoxes();
  if (digits.length < CODE_LENGTH) {
    autoSubmitted = false;
    return;
  }
  if (!autoSubmitted) {
    autoSubmitted = true;
    form.requestSubmit();
  }
});

codeInput.addEventListener('focus', renderBoxes);
codeInput.addEventListener('blur', renderBoxes);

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
  const err = new URLSearchParams(location.search).get('error');
  errorBox.hidden = err !== '1';
  throttledBox.hidden = err !== '2';
  renderControls();
  renderBoxes();
}

boot();
