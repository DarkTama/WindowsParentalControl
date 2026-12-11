// Settings: phones linked through the VPS (Perangkat) and passkeys. Both lists live on the VPS and
// reach this page through the PC's /api/admin/devices and /api/admin/passkeys routes.
// The whole block is absent unless GET /api/admin/vps/status says enabled. While the tunnel is down
// (503 vps.offline) each card says so inline instead of showing an old list.
import { t, getLang } from '/assets/js/i18n.js';
import { el } from '/assets/js/components/dom.js';
import { openSheet } from '/assets/js/components/sheet.js';
import { api } from '/assets/js/admin/api.js';
import { applyOnline, confirmSheet, runAction, isBusy, toast } from '/assets/js/admin/ui.js';

const locale = () => (getLang() === 'en' ? 'en-US' : 'id-ID');

// Unix seconds from the VPS.
function when(seconds) {
  return new Date(seconds * 1000).toLocaleString(locale(), { day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' });
}

function day(seconds) {
  return new Date(seconds * 1000).toLocaleDateString(locale(), { day: 'numeric', month: 'short', year: 'numeric' });
}

// One list: states are loading, offline (VPS unreachable), failed and the rows. A late answer from
// an older load never overwrites a newer one.
function listCard({ id, title, hint, load, render, extra }) {
  const body = el('div', { class: 'vps-body', 'aria-live': 'polite' });
  const root = el('section', { class: 'card stack', 'aria-labelledby': `${id}-title` },
    el('h3', { class: 'section-title', id: `${id}-title` }, title),
    el('p', { class: 'hint' }, hint),
    body,
    extra ?? null);
  let serial = 0;

  async function refresh() {
    const mine = ++serial;
    try {
      const data = await load();
      if (mine !== serial) return;
      body.replaceChildren(render(data, refresh));
    } catch (e) {
      if (mine !== serial) return;
      const offline = e?.status === 503 && e?.code === 'vps.offline';
      body.replaceChildren(el('div', { class: `banner ${offline ? 'banner-warning' : 'banner-error'}`, role: 'status' },
        offline ? t('admin.vps.offline') : t('admin.vps.load_failed'),
        ' ',
        el('button', { type: 'button', class: 'btn btn-small', onClick: refresh }, t('common.retry_action'))));
    }
    applyOnline(root);
  }
  return { root, refresh };
}

function row(main, actions) {
  return el('li', { class: 'vps-row' }, el('div', { class: 'vps-main' }, main), actions.length ? el('div', { class: 'vps-actions' }, actions) : null);
}

function devicesCard() {
  async function act(key, path, id, doneKey, refresh) {
    await runAction({
      key, failMessage: t('admin.vps.action_failed'), doneMessage: t(doneKey),
      run: () => api(path, { body: { id } })
    });
    refresh();
  }

  async function revoke(device, refresh) {
    const confirmed = await confirmSheet({
      title: t('admin.devices.revoke_title', { device: device.name }),
      body: t('admin.devices.revoke_body', { child: device.childName || t('admin.devices.unknown_child') }),
      confirmLabel: t('admin.devices.revoke'), danger: true, needsPc: true
    });
    if (confirmed && !isBusy(`device:${device.id}`)) await act(`device:${device.id}`, '/api/admin/devices/revoke', device.id, 'admin.devices.revoked', refresh);
  }

  function render(list, refresh) {
    const live = (Array.isArray(list) ? list : []).filter(d => !d.revoked);
    if (!live.length) return el('p', { class: 'hint' }, t('admin.devices.empty'));
    const groups = new Map();
    for (const d of live) {
      const key = d.childSid;
      if (!groups.has(key)) groups.set(key, { name: d.childName || t('admin.devices.unknown_child'), items: [] });
      groups.get(key).items.push(d);
    }
    return el('div', { class: 'stack' }, [...groups.values()].map(g =>
      el('div', { class: 'vps-group' },
        el('h4', { class: 'vps-child' }, g.name),
        el('ul', { class: 'vps-list' }, g.items.map(d => row([
          el('p', { class: 'vps-name' }, d.name),
          el('p', { class: 'vps-meta' }, t('admin.devices.linked', { date: day(d.createdAt) }), ' · ',
            d.lastSeenAt ? t('admin.devices.last_seen', { time: when(d.lastSeenAt) }) : t('admin.devices.never_seen')),
          d.status === 'pending' ? el('p', { class: 'vps-badge' }, t('admin.devices.pending')) : null
        ], [
          d.status === 'pending' ? el('button', {
            type: 'button', class: 'btn btn-primary btn-small', 'data-needs-pc': true,
            onClick: () => act(`device:${d.id}`, '/api/admin/devices/approve', d.id, 'admin.devices.approved', refresh)
          }, t('admin.devices.approve')) : null,
          el('button', {
            type: 'button', class: 'btn btn-small', 'data-needs-pc': true,
            'aria-label': `${t('admin.devices.revoke')}: ${d.name}`, onClick: () => revoke(d, refresh)
          }, t('admin.devices.revoke'))
        ]))))));
  }

  return listCard({
    id: 'set-devices', title: t('admin.devices.title'), hint: t('admin.devices.hint'),
    load: () => api('/api/admin/devices'), render
  });
}

async function copyText(text, input) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch (e) {
    input.focus();
    input.select();
    try { return document.execCommand('copy'); } catch (err) { return false; }
  }
}

// The invite is shown once: the VPS keeps only a hash, so closing the sheet loses the link.
function showInvite(url) {
  const field = el('input', { class: 'field', type: 'text', readonly: true, value: url, 'aria-label': t('admin.passkeys.invite_link') });
  const copy = el('button', {
    type: 'button', class: 'btn btn-primary btn-block',
    onClick: async () => { toast(await copyText(url, field) ? t('admin.passkeys.copied') : t('admin.passkeys.copy_failed')); }
  }, t('admin.passkeys.copy'));
  const open = el('a', { class: 'btn btn-block', href: url, target: '_blank', rel: 'noopener noreferrer' }, t('admin.passkeys.open'));
  openSheet({
    title: t('admin.passkeys.invite_title'),
    subtitle: t('admin.passkeys.invite_body'),
    content: el('div', { class: 'stack' }, field, copy, open)
  });
  field.select();
}

function passkeysCard() {
  async function remove(key, refresh) {
    const confirmed = await confirmSheet({
      title: t('admin.passkeys.remove_title', { name: key.name }),
      body: t('admin.passkeys.remove_body'),
      confirmLabel: t('admin.passkeys.remove'), danger: true, needsPc: true
    });
    if (!confirmed || isBusy(`passkey:${key.id}`)) return;
    await runAction({
      key: `passkey:${key.id}`, failMessage: t('admin.vps.action_failed'), doneMessage: t('admin.passkeys.removed'),
      run: () => api('/api/admin/passkeys/remove', { body: { id: key.id } })
    });
    refresh();
  }

  function render(list, refresh) {
    const keys = Array.isArray(list) ? list : [];
    if (!keys.length) return el('p', { class: 'hint' }, t('admin.passkeys.empty'));
    return el('ul', { class: 'vps-list' }, keys.map(k => row([
      el('p', { class: 'vps-name' }, k.name || t('admin.passkeys.unnamed')),
      el('p', { class: 'vps-meta' }, t('admin.passkeys.added', { date: day(k.createdAt) }), ' · ',
        k.lastUsedAt ? t('admin.passkeys.last_used', { time: when(k.lastUsedAt) }) : t('admin.passkeys.never_used'))
    ], [
      el('button', {
        type: 'button', class: 'btn btn-small', 'data-needs-pc': true,
        'aria-label': `${t('admin.passkeys.remove')}: ${k.name}`, onClick: () => remove(k, refresh)
      }, t('admin.passkeys.remove'))
    ])));
  }

  const add = el('button', {
    type: 'button', class: 'btn btn-primary', 'data-needs-pc': true,
    onClick: async () => {
      let url = null;
      const ok = await runAction({
        key: 'passkey:enroll', failMessage: t('admin.vps.action_failed'),
        run: async () => { url = (await api('/api/admin/passkeys/enroll', { method: 'POST', body: {} }))?.url ?? null; }
      });
      if (ok && url) showInvite(url);
      else if (ok) toast(t('admin.vps.action_failed'), { kind: 'error' });
    }
  }, t('admin.passkeys.add'));

  return listCard({
    id: 'set-passkeys', title: t('admin.passkeys.title'), hint: t('admin.passkeys.hint'),
    load: () => api('/api/admin/passkeys'), render, extra: add
  });
}

// Returns { root, unmount }. root stays empty until the status answer says the VPS is in use.
export function vpsSection() {
  const root = el('div', { class: 'stack' });
  let alive = true;

  api('/api/admin/vps/status').then(status => {
    if (!alive || !status?.enabled) return;
    const devices = devicesCard();
    const passkeys = passkeysCard();
    root.replaceChildren(devices.root, passkeys.root);
    devices.refresh();
    passkeys.refresh();
    applyOnline(root);
  }).catch(() => { /* No VPS section when the status cannot be read; the rest of Settings still works. */ });

  return { root, unmount: () => { alive = false; } };
}
