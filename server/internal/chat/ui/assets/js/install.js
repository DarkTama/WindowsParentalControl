// Install-flow decisions. The browser never forces an install; this only chooses
// what the page offers.

// installState → 'none' | 'banner' | 'prompt-button' | 'ios-steps'
//   standalone (installed app, any platform)        → none
//   dismissed for this session                       → none
//   iPhone Safari tab (no prompt exists there)       → ios-steps
//   Android Chromium with a captured prompt, linked  → prompt-button
//   any other browser tab                            → banner
export function installState({ standalone, isIOS, hasPrompt, linked, dismissedSession }) {
  if (standalone) return 'none';
  if (dismissedSession) return 'none';
  if (isIOS) return 'ios-steps';
  if (hasPrompt && linked) return 'prompt-button';
  return 'banner';
}

export function isStandalone(win) {
  if (win.navigator && win.navigator.standalone === true) return true;
  return Boolean(win.matchMedia && win.matchMedia('(display-mode: standalone)').matches);
}

export function isIOSDevice(nav) {
  const ua = (nav && nav.userAgent) || '';
  if (/iPhone|iPad|iPod/.test(ua)) return true;
  // iPadOS 13+ reports itself as a Mac with touch
  return /Macintosh/.test(ua) && (nav.maxTouchPoints || 0) > 1;
}

// Keeps the browser's beforeinstallprompt event for a later button tap.
// onInstalled runs once the app is installed so the page can hide its prompts.
export function captureInstallPrompt(win, { onInstalled } = {}) {
  let deferred = null;

  win.addEventListener('beforeinstallprompt', (event) => {
    event.preventDefault();
    deferred = event;
  });
  win.addEventListener('appinstalled', () => {
    deferred = null;
    if (onInstalled) onInstalled();
  });

  return {
    has: () => deferred !== null,
    // Resolves to 'accepted', 'dismissed' or 'unavailable'. The event is single use.
    async prompt() {
      if (!deferred) return 'unavailable';
      const event = deferred;
      deferred = null;
      event.prompt();
      const choice = await event.userChoice;
      return choice.outcome;
    },
  };
}
