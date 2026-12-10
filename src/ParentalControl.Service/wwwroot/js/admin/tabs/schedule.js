// Stub: replaced by its own task. Contract: see js/admin/main.js.
import { t } from '/assets/js/i18n.js';
import { el } from '/assets/js/components/dom.js';
import { store } from '/assets/js/admin/store.js';
import { skeleton, noChildren } from '/assets/js/admin/ui.js';

export function mount(root) {
  const render = () => root.replaceChildren(
    el('h2', { class: 'view-title' }, t('admin.nav.schedule')),
    store.data && !store.data.children?.length ? noChildren() : skeleton());
  render();
  return { unmount: store.subscribe(render) };
}
