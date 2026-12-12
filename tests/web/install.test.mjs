import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  installState,
  captureInstallPrompt,
  isStandalone,
  isIOSDevice,
} from '../../server/internal/chat/ui/assets/js/install.js';

const base = { standalone: false, isIOS: false, hasPrompt: false, linked: false, dismissedSession: false };

test('Android with a captured prompt after link offers the prompt button', () => {
  assert.equal(installState({ ...base, hasPrompt: true, linked: true }), 'prompt-button');
});

test('an iPhone Safari tab before link shows the three steps', () => {
  assert.equal(installState({ ...base, isIOS: true, linked: false }), 'ios-steps');
});

test('an installed iPhone app shows nothing', () => {
  assert.equal(installState({ ...base, isIOS: true, standalone: true }), 'none');
});

test('a desktop tab shows the banner', () => {
  assert.equal(installState({ ...base }), 'banner');
});

test('a dismissed session shows nothing', () => {
  assert.equal(installState({ ...base, dismissedSession: true }), 'none');
  assert.equal(installState({ ...base, isIOS: true, dismissedSession: true }), 'none');
});

test('standalone shows nothing on any platform', () => {
  assert.equal(installState({ ...base, standalone: true }), 'none');
  assert.equal(installState({ ...base, standalone: true, hasPrompt: true, linked: true }), 'none');
});

test('a prompt that is not yet linked does not show the prompt button', () => {
  assert.equal(installState({ ...base, hasPrompt: true, linked: false }), 'banner');
});

test('isStandalone reads navigator.standalone or the display-mode query', () => {
  assert.equal(isStandalone({ navigator: { standalone: true } }), true);
  assert.equal(isStandalone({ navigator: {}, matchMedia: () => ({ matches: true }) }), true);
  assert.equal(isStandalone({ navigator: {}, matchMedia: () => ({ matches: false }) }), false);
});

test('isIOSDevice recognises iPhone and iPadOS reporting as a Mac', () => {
  assert.equal(isIOSDevice({ userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)' }), true);
  assert.equal(isIOSDevice({ userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)', maxTouchPoints: 5 }), true);
  assert.equal(isIOSDevice({ userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)', maxTouchPoints: 0 }), false);
  assert.equal(isIOSDevice({ userAgent: 'Mozilla/5.0 (Linux; Android 15)' }), false);
});

function fakeWindow() {
  const listeners = {};
  return {
    listeners,
    addEventListener(type, fn) {
      (listeners[type] ??= []).push(fn);
    },
    emit(type, event = {}) {
      for (const fn of listeners[type] ?? []) fn(event);
    },
  };
}

test('captureInstallPrompt keeps the event, prompts once and reports the choice', async () => {
  const win = fakeWindow();
  const cap = captureInstallPrompt(win);
  assert.equal(cap.has(), false);

  let prevented = false;
  let asked = 0;
  win.emit('beforeinstallprompt', {
    preventDefault: () => {
      prevented = true;
    },
    prompt: () => {
      asked += 1;
    },
    userChoice: Promise.resolve({ outcome: 'accepted' }),
  });
  assert.equal(prevented, true);
  assert.equal(cap.has(), true);

  assert.equal(await cap.prompt(), 'accepted');
  assert.equal(asked, 1);
  assert.equal(cap.has(), false, 'the event is single use');
  assert.equal(await cap.prompt(), 'unavailable');
});

test('appinstalled clears the captured prompt and calls the page once', () => {
  const win = fakeWindow();
  let installed = 0;
  const cap = captureInstallPrompt(win, { onInstalled: () => (installed += 1) });
  win.emit('beforeinstallprompt', { preventDefault() {}, prompt() {}, userChoice: Promise.resolve({}) });
  win.emit('appinstalled');
  assert.equal(cap.has(), false);
  assert.equal(installed, 1);
});
