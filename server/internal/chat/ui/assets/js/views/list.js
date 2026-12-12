import { el, clear, iconButton } from '../dom.js';
import { t } from '../i18n.js';
import { BRAND } from '../brand.js';
import { headerActionList } from '../registry.js';
import { convTitle, titleBadge, nameNodes } from './thread.js';

function preview(conv, store) {
  const th = store.thread(conv.id);
  const last = th[th.length - 1];
  if (!last) return '';
  if (last.deleted) return t('chat.deleted');
  if (last.kind === 'image') return t('chat.image.label');
  if (last.kind === 'text') return last.body.slice(0, 80);
  return '';
}

export function createList(ctx) {
  const { store } = ctx;
  const title = el('h1', { class: 'list-title', text: BRAND.appName });
  const actions = el('div', { class: 'list-actions' });
  const net = el('p', { class: 'netbar', role: 'status', hidden: true });
  const body = el('ul', { class: 'conv-list' });
  const root = el('nav', { class: 'list', 'aria-label': t('chat.conversations') }, el('header', { class: 'list-head' }, title, actions), net, body);
  let activeId = 0;

  function renderActions() {
    clear(actions);
    for (const make of headerActionList()) {
      try {
        const n = make(ctx.kindCtx);
        if (n) actions.append(n);
      } catch {
        /* one broken action must not hide the rest */
      }
    }
    const install = ctx.installNode ? ctx.installNode() : null;
    if (install) actions.append(install);
    actions.append(iconButton('gear', t('chat.settings'), () => ctx.navigate('#/settings')));
  }

  function render() {
    const me = store.me();
    clear(body);
    for (const c of store.convList()) {
      const unread = c.unread;
      const a = el(
        'a',
        { class: 'conv' + (c.id === activeId ? ' active' : ''), href: '#/c/' + c.id, 'aria-current': c.id === activeId ? 'true' : undefined },
        el('span', { class: 'conv-main' }, el('span', { class: 'conv-name' }, ...nameNodes(convTitle(c, me), titleBadge(c, me))), el('span', { class: 'conv-prev muted', text: preview(c, store) })),
        unread > 0 ? el('span', { class: 'badge', 'aria-label': t('chat.unread', { n: unread }), text: unread > 99 ? '99+' : String(unread) }) : null,
      );
      body.append(el('li', null, a));
    }
    if (!body.firstChild) body.append(el('li', { class: 'empty muted', text: t('chat.no_convs') }));
  }

  store.subscribe(render);
  renderActions();
  return {
    root,
    render,
    renderActions,
    setActive(id) {
      activeId = id;
      render();
    },
    setNet(text) {
      net.hidden = !text;
      net.textContent = text || '';
    },
  };
}
