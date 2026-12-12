import { el } from '../dom.js';
import { t } from '../i18n.js';
import { installState } from '../install.js';

// Install prompt pieces. `env` = { standalone, isIOS, prompt (captureInstallPrompt result), linked }.
// Returns a function that builds the right node for the moment.
export function createInstallUi(env, { dismissed = () => false, dismiss = () => {}, rerender = () => {} } = {}) {
  function state() {
    return installState({ standalone: env.standalone, isIOS: env.isIOS, hasPrompt: env.prompt.has(), linked: env.linked, dismissedSession: dismissed() });
  }
  return {
    state,
    // Header button: only the Android prompt.
    headerButton() {
      if (state() !== 'prompt-button') return null;
      return el('button', { type: 'button', class: 'btn btn-small btn-primary', text: t('chat.install.button'), onclick: async () => {
        await env.prompt.prompt();
        rerender();
      } });
    },
    // Slim banner above the list; dismissible for this visit only.
    banner() {
      const s = state();
      if (s === 'none') return null;
      const kids = [];
      if (s === 'ios-steps') {
        kids.push(el('div', { class: 'ios-steps' }, el('strong', { text: t('chat.install.title') }), el('ol', null, el('li', { text: t('chat.install.ios1') }), el('li', { text: t('chat.install.ios2') }), el('li', { text: t('chat.install.ios3') }))));
      } else if (s === 'prompt-button') {
        kids.push(el('span', { text: t('chat.install.banner') }), el('button', { type: 'button', class: 'btn btn-small btn-primary', text: t('chat.install.button'), onclick: async () => { await env.prompt.prompt(); rerender(); } }));
      } else {
        kids.push(el('span', { text: t('chat.install.banner_browser') }));
      }
      kids.push(el('button', { type: 'button', class: 'btn btn-small', text: t('chat.install.later'), onclick: () => { dismiss(); rerender(); } }));
      return el('div', { class: 'install-banner', role: 'region', 'aria-label': t('chat.install.title') }, kids);
    },
    // The same prompt inside the settings sheet.
    settingsNode() {
      const s = state();
      if (env.standalone) return el('p', { class: 'muted', text: t('chat.install.done') });
      if (s === 'prompt-button') return el('button', { type: 'button', class: 'btn btn-primary', text: t('chat.install.button'), onclick: async () => { await env.prompt.prompt(); rerender(); } });
      if (env.isIOS) return el('ol', { class: 'ios-steps' }, el('li', { text: t('chat.install.ios1') }), el('li', { text: t('chat.install.ios2') }), el('li', { text: t('chat.install.ios3') }));
      return el('p', { class: 'muted', text: t('chat.install.banner_browser') });
    },
  };
}
