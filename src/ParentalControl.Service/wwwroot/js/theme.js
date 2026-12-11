// Theme preference: 'system' (follow the OS), 'light' or 'dark'.
// Stored per device under pc.theme. Storage can be blocked, so every access is guarded.
const KEY = 'pc.theme';

function readStored() {
  try {
    const v = localStorage.getItem(KEY);
    return v === 'light' || v === 'dark' ? v : 'system';
  } catch (e) {
    return 'system';
  }
}

function apply(mode) {
  if (mode === 'light' || mode === 'dark') {
    document.documentElement.dataset.theme = mode;
  } else {
    delete document.documentElement.dataset.theme;
  }
}

export function getTheme() {
  return readStored();
}

export function setTheme(mode) {
  const m = mode === 'light' || mode === 'dark' ? mode : 'system';
  try {
    if (m === 'system') localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, m);
  } catch (e) {
    // Storage blocked: still apply the choice for this page view.
  }
  apply(m);
}

export function initTheme() {
  apply(readStored());
}
