// What the unlinked page shows, decided from two facts about the browser.
// Pure, so tests/web drives it with plain objects.
//
// An iPhone in a Safari tab cannot link for good: the installed app keeps its
// own storage, so a link made in the tab is lost when the app opens. There the
// page shows the Share, Add to Home Screen steps first, says linking continues
// inside the installed app, and keeps the scan and code controls out of the way.
// Everywhere else (the installed app, Android, a desktop tab) the page shows the
// scan and code controls as before.

export function unlinkedLayout({ standalone, isIOS }) {
  if (isIOS && !standalone) {
    return { iosSteps: true, controls: false, order: ['iosSteps'] };
  }
  return { iosSteps: false, controls: true, order: ['controls'] };
}

// After a link succeeded: the install button only where a prompt was captured
// (Android Chromium) and the app is not already installed.
export function installButtonAfterLink({ hasPrompt, standalone, isIOS }) {
  return Boolean(hasPrompt) && !standalone && !isIOS;
}
