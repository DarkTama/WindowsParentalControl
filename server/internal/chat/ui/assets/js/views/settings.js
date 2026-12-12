import { el, clear } from '../dom.js';
import { t } from '../i18n.js';
import { BRAND } from '../brand.js';
import { settingsSectionList } from '../registry.js';
import { pushState, pushSupported, currentSubscription, enablePush, disablePush, testPush } from '../push.js';
import { isStandalone, isIOSDevice } from '../install.js';
import { openSheet, toast } from './sheet.js';

const HIDE_KEY = 'pc.hidePreview';

function section(title, ...kids) {
  return el('section', { class: 'set-section' }, el('h3', { class: 'set-title', text: title }), ...kids);
}

function choice(name, options, value, onPick) {
  return el(
    'div',
    { class: 'seg', role: 'radiogroup', 'aria-label': name },
    options.map((o) =>
      el('button', { type: 'button', class: 'seg-btn', role: 'radio', 'aria-checked': String(o.value === value), text: o.label, onclick: () => onPick(o.value) }),
    ),
  );
}

export function openSettings(ctx) {
  const win = window;
  const body = el('div', { class: 'settings' });
  let sheet = null;

  async function build() {
    clear(body);
    const lang = ctx.lang();
    const theme = ctx.theme();
    body.append(
      section(
        t('chat.set.language'),
        choice(t('chat.set.language'), [{ value: 'id', label: 'Bahasa Indonesia' }, { value: 'en', label: 'English' }], lang, (v) => ctx.setLang(v)),
      ),
      section(
        t('chat.set.theme'),
        choice(t('chat.set.theme'), [{ value: 'system', label: t('chat.set.theme_system') }, { value: 'dark', label: t('chat.set.theme_dark') }, { value: 'light', label: t('chat.set.theme_light') }], theme, (v) => {
          ctx.setTheme(v);
          build();
        }),
      ),
    );

    // notifications
    const sub = await currentSubscription(win);
    const standalone = isStandalone(win);
    const ios = isIOSDevice(win.navigator);
    const state = pushState({ supported: pushSupported(win), standalone, isIOS: ios, permission: win.Notification ? win.Notification.permission : 'denied', subscribed: Boolean(sub) });
    const hide = (() => {
      try {
        return win.localStorage.getItem(HIDE_KEY) === '1';
      } catch {
        return false;
      }
    })();
    const notif = section(t('chat.set.notifications'));
    const note = (key) => el('p', { class: 'muted', text: t(key) });
    if (state === 'unsupported') notif.append(note('chat.push.unsupported'));
    else if (state === 'ios-install') notif.append(note('chat.push.ios_install'));
    else if (state === 'denied') notif.append(note('chat.push.denied'));
    else if (state === 'enabled') {
      notif.append(
        note('chat.push.on'),
        el('label', { class: 'check' }, el('input', { type: 'checkbox', checked: hide, onchange: async (e) => {
          const v = e.target.checked;
          try {
            win.localStorage.setItem(HIDE_KEY, v ? '1' : '0');
          } catch { /* the server value still applies */ }
          try {
            await ctx.api.pushPrefs(v);
          } catch {
            toast(t('chat.error.generic'), { kind: 'error' });
          }
        } }), el('span', { text: t('chat.push.hide_preview') })),
        el('button', { type: 'button', class: 'btn', text: t('chat.push.test'), onclick: async (e) => {
          e.currentTarget.disabled = true;
          try {
            const res = await testPush(win, ctx.api, t('chat.push.test_title'), t('chat.push.test_body'));
            const msg = { sent: t('chat.push.test_sent'), gone: t('chat.push.test_gone'), not_subscribed: t('chat.push.test_not_subscribed') }[res] || t('chat.push.test_failed');
            toast(msg, { kind: res === 'sent' ? 'info' : 'error' });
          } catch {
            toast(t('chat.push.test_failed'), { kind: 'error' });
          }
          build();
        } }),
        el('button', { type: 'button', class: 'btn', text: t('chat.push.turn_off'), onclick: async () => {
          try {
            await disablePush(win, ctx.api);
          } catch {
            toast(t('chat.error.generic'), { kind: 'error' });
          }
          build();
        } }),
      );
    } else {
      const hideBox = el('input', { type: 'checkbox', checked: hide });
      notif.append(
        note('chat.push.ask'),
        el('label', { class: 'check' }, hideBox, el('span', { text: t('chat.push.hide_preview') })),
        el('button', { type: 'button', class: 'btn btn-primary', text: t('chat.push.turn_on'), onclick: async () => {
          try {
            win.localStorage.setItem(HIDE_KEY, hideBox.checked ? '1' : '0');
          } catch { /* optional */ }
          try {
            const res = await enablePush(win, ctx.api, { hidePreview: hideBox.checked });
            if (res !== 'granted') toast(t('chat.push.denied'), { kind: 'error' });
          } catch {
            toast(t('chat.error.generic'), { kind: 'error' });
          }
          build();
        } }),
      );
    }
    body.append(notif);

    const inst = ctx.installNode ? ctx.installNode(true) : null;
    if (inst) body.append(section(t('chat.install.title'), inst));

    for (const make of settingsSectionList()) {
      try {
        const n = make(ctx.kindCtx);
        if (n) body.append(n);
      } catch {
        /* a broken section must not break the sheet */
      }
    }
    body.append(el('p', { class: 'muted set-about', text: BRAND.appName }));
  }

  sheet = openSheet({ title: t('chat.settings'), body, wide: true, onClose: () => ctx.navigate(ctx.homeHash ? ctx.homeHash() : '#/') });
  build();
  return sheet;
}
