// Family screens and the card/system renderers. DOM code only in this file; the rules
// live in cards.js, timeleft.js, asks.js, storage.js and quiet.js, which the node tests cover.
// Text is set with textContent only, never as markup; dialogs are inline sheets, not alert or confirm.
//
// Entry point: register(api) → api.registerKindRenderer('card' | 'system', fn). The chat
// shell calls fn({ message, payload, role, pcOnline, api }) and appends the returned element.
// mountChildTime / mountAdminChildren / mountAdminSettings take a root element and a family api.

import { t, loadI18n } from './i18n.js';
import { makeApi } from './api.js';
import {
  cardButtons, cardDetail, cardTitleKey, formatLinkedAt, decideBody, partialError, reasonError, stateChip, isTime,
} from './cards.js';
import { remainingView, countdownParts, weekRows, localDate, hhmm } from './timeleft.js';
import { qrSvg } from './qr.js';
import { ASK_KINDS, buildAsk, famSettingsPayload, errorKey, newClientId, queuedAnswer } from './asks.js';
import { storageLevel, usedBarPercent, formatBytes, retentionPreview, RETENTION_CHOICES } from './storage.js';
import { quietPayload, inQuietHours } from './quiet.js';
import { historyItems } from './requests.js';

// h builds an element. props: className, attrs, on (listeners), value, checked, disabled, hidden.
// Children may be strings, nodes, arrays or null/false (skipped).
export function h(tag, props = {}, ...children) {
  const el = document.createElement(tag);
  if (props.className) el.className = props.className;
  if (props.text !== undefined) el.textContent = String(props.text);
  if (props.attrs) for (const [k, v] of Object.entries(props.attrs)) el.setAttribute(k, String(v));
  if (props.on) for (const [k, fn] of Object.entries(props.on)) el.addEventListener(k, fn);
  if (props.value !== undefined) el.value = props.value;
  if (props.checked !== undefined) el.checked = Boolean(props.checked);
  if (props.disabled !== undefined) el.disabled = Boolean(props.disabled);
  if (props.hidden !== undefined) el.hidden = Boolean(props.hidden);
  const flat = [];
  const push = (c) => {
    if (Array.isArray(c)) c.forEach(push);
    else if (c !== null && c !== undefined && c !== false) flat.push(c);
  };
  push(children);
  for (const c of flat) el.appendChild(typeof c === 'string' || typeof c === 'number' ? document.createTextNode(String(c)) : c);
  return el;
}

function chip(state) {
  const { key, tone } = stateChip(state);
  return h('span', { className: 'chip chip-' + tone, text: t(key) });
}

// sheet opens a small panel inside root with a title, body nodes and buttons.
// It returns close(). Buttons: [{label, primary, onClick}].
function sheet(root, title, body, buttons = []) {
  const err = h('p', { className: 'error', hidden: true, attrs: { role: 'alert' } });
  const panel = h('section', { className: 'sheet', attrs: { role: 'dialog', 'aria-label': title } },
    h('h3', { text: title }),
    body,
    err,
    h('div', { className: 'actions' },
      buttons.map((b) => h('button', {
        className: b.primary ? 'primary' : 'secondary',
        text: b.label,
        on: { click: () => b.onClick(showError) },
      }))));
  function showError(key) {
    err.textContent = t(key);
    err.hidden = false;
  }
  root.prepend(panel);
  return {
    close: () => panel.remove(),
    showError,
  };
}

function minutesInput(value, label) {
  return h('label', { className: 'field' }, label,
    h('input', { attrs: { type: 'number', inputmode: 'numeric', min: '1', max: '480', step: '1' }, value: value ?? '' }));
}

function timeInput(value, label) {
  return h('label', { className: 'field' }, label,
    h('input', { attrs: { type: 'time', step: '60' }, value: value || '' }));
}

// renderCard shows one request, turn or link card with its buttons for the admin.
// card = { payload: { cardId, kind, state, ... } } as stored in the chat message.
export function renderCard({ payload, role, pcOnline, api, onChanged }) {
  const card = { kind: payload.kind, state: payload.state, payload };
  const cardId = payload.cardId;
  const detail = cardDetail(card);
  const state = { current: payload.state };
  const chipHolder = h('span', {}, chip(state.current));
  const buttonRow = h('div', { className: 'actions' });
  const body = h('div', { className: 'card-body' });

  const facts = [];
  if (detail.minutes !== null) facts.push(t('fam.card.asked', { minutes: detail.minutes }));
  if (detail.decidedMinutes !== null && state.current !== 'pending') {
    facts.push(t('fam.card.granted', { minutes: detail.decidedMinutes }));
  }
  if (detail.start && detail.end) facts.push(t('fam.card.window', { start: detail.start, end: detail.end }));
  if (detail.targetDate) facts.push(t('fam.card.date', { date: detail.targetDate }));
  if (detail.deviceName) facts.push(t('fam.card.device', { name: detail.deviceName }));
  if (detail.oldDeviceName) facts.push(t('fam.card.oldDevice', { name: detail.oldDeviceName }));
  if (detail.linkedAt) facts.push(t('fam.card.linkedAt', { when: formatLinkedAt(detail.linkedAt, document.documentElement.lang) }));
  if (detail.reason) facts.push(t('fam.card.reason', { reason: detail.reason }));
  if (detail.declineReason) facts.push(t('fam.card.declineReason', { reason: detail.declineReason }));
  const notice = h('p', { className: 'muted small', hidden: true });

  function applyState(newState) {
    state.current = newState;
    chipHolder.replaceChildren(chip(newState));
    buttonRow.replaceChildren();
    notice.hidden = true;
    if (onChanged) onChanged(newState);
  }

  function submit(action, form) {
    const body2 = decideBody(action, form);
    if (!body2) return Promise.resolve({ ok: false, body: { code: 'bad_action' } });
    return api.decideCard(cardId, body2);
  }

  function handleResult(res, close) {
    if (res.ok) {
      if (close) close();
      const next = res.body && res.body.card && res.body.card.state;
      applyState(next || 'approved');
      return;
    }
    if (res.body && res.body.code === 'already_resolved') {
      if (close) close();
      applyState((res.body.state) || (res.body.card && res.body.card.state) || state.current);
      notice.textContent = t('fam.card.alreadyResolved');
      notice.hidden = false;
      return;
    }
    if (close) close(); // the caller shows the error on its own sheet when it is still open
    notice.textContent = t(errorKey(res.body && res.body.code));
    notice.hidden = false;
  }

  function openPartial() {
    const minutes = minutesInput(detail.minutes ?? '', t('fam.card.minutesLabel'));
    const start = timeInput(detail.start || '', t('fam.card.startLabel'));
    const end = timeInput(detail.end || '', t('fam.card.endLabel'));
    const fields = [minutes.querySelector('input')];
    if (card.kind === 'schedule') fields.push(start.querySelector('input'), end.querySelector('input'));
    const isSchedule = card.kind === 'schedule';
    const sh = sheet(body, t('fam.card.partialTitle'),
      h('div', { className: 'stack' }, minutes, isSchedule ? [start, end] : null),
      [
        { label: t('fam.card.cancel'), onClick: () => sh.close() },
        {
          label: t('fam.card.partialSave'),
          primary: true,
          onClick: async (showError) => {
            const form = {
              kind: card.kind,
              minutes: fields[0].value,
              asked: detail.minutes,
              start: isSchedule ? start.querySelector('input').value : undefined,
              end: isSchedule ? end.querySelector('input').value : undefined,
            };
            const bad = partialError(card.kind, form);
            if (bad) return showError(bad);
            const res = await submit('partial', form);
            if (!res.ok && res.body && res.body.code !== 'already_resolved') return showError(errorKey(res.body.code));
            handleResult(res, () => sh.close());
          },
        },
      ]);
    return sh;
  }

  function openDecline() {
    const reasonInput = h('textarea', { attrs: { maxlength: '200', rows: '3' } });
    const sh = sheet(body, t('fam.card.declineTitle'),
      h('div', { className: 'stack' },
        h('label', { className: 'field' }, t('fam.card.reasonLabel'), reasonInput)),
      [
        { label: t('fam.card.cancel'), onClick: () => sh.close() },
        {
          label: t('fam.card.decline'),
          primary: true,
          onClick: async (showError) => {
            const bad = reasonError(reasonInput.value);
            if (bad) return showError(bad);
            const res = await submit('decline', { reason: reasonInput.value });
            if (!res.ok && res.body && res.body.code !== 'already_resolved') return showError(errorKey(res.body.code));
            handleResult(res, () => sh.close());
          },
        },
      ]);
    return sh;
  }

  async function press(action) {
    if (action === 'partial') return openPartial();
    if (action === 'decline') return openDecline();
    const res = await submit('approve', {});
    handleResult(res, null);
    return null;
  }

  if (role === 'admin' && state.current === 'pending') {
    for (const b of cardButtons(card, { role, pcOnline })) {
      buttonRow.appendChild(h('button', {
        className: b.action === 'approve' ? 'primary' : 'secondary',
        text: t(b.key),
        disabled: !b.enabled,
        attrs: b.reason ? { title: t(b.reason) } : {},
        on: { click: () => press(b.action) },
      }));
    }
    if (!pcOnline && card.kind !== 'link') {
      buttonRow.appendChild(h('p', { className: 'muted small', text: t('fam.card.pcOff') }));
    }
  }

  body.append(h('p', { className: 'card-title', text: t(cardTitleKey(card.kind)) }), chipHolder, h('ul', { className: 'facts' },
    facts.map((f) => h('li', { text: f }))), notice, buttonRow);
  return h('article', { className: 'card kind-' + card.kind, attrs: { 'data-card-id': String(cardId) } }, body);
}

// renderSystem shows a one-line note ("+15 menit untuk Kakak") in the thread.
export function renderSystem({ payload, message }) {
  const text = (payload && typeof payload.text === 'string' && payload.text) || (message && message.body) || '';
  return h('p', { className: 'system-line', text });
}

// register wires the renderers into the chat shell. api is { registerKindRenderer }.
export function register(api) {
  api.registerKindRenderer('card', (ctx) => renderCard({ ...ctx, api: ctx.api || makeApi() }));
  api.registerKindRenderer('system', (ctx) => renderSystem(ctx));
}

// ---- child: time and schedule, asks --------------------------------------------------

// mountChildTime renders "Waktu & jadwal" for the child. It counts down on the phone only
// while the PC is online and the snapshot is fresh; otherwise it shows "per HH:mm".
// send/convId (optional): the chat shell's outbox. With both, an ask goes through the outbox, so
// offline it shows one pending card in the chat that the real card replaces; without them it
// is posted directly.
export async function mountChildTime(root, { api = makeApi(), nowFn = () => new Date(), send: outboxSend, convId } = {}) {
  await loadI18n();
  const view = h('div', { className: 'time-view' });
  root.replaceChildren(view);
  let timer = null;
  const askHost = h('div', { className: 'ask-host' });

  // refresh(true) is the timer / frame / visibility refresh: it leaves an open ask form alone.
  async function refresh(auto = false) {
    if (auto && askHost.querySelector('.sheet')) return;
    const [res, reqRes] = await Promise.all([api.snapshot(), api.requests ? api.requests() : Promise.resolve(null)]);
    if (!res.ok) {
      view.replaceChildren(h('p', { className: 'error', text: t(errorKey(res.body && res.body.code)) }));
      return;
    }
    const { children = [], asOf = 0, pcOnline = false } = res.body;
    const mine = children[0];
    if (!mine) {
      view.replaceChildren(h('p', { className: 'muted', text: t('fam.time.none') }));
      return;
    }
    const today = (mine.week || []).find((d) => d.date === mine.today?.date) || mine.today || {};
    const countdown = h('p', { className: 'big-number' });
    const staticLine = h('p', { className: 'muted' });
    const tick = () => {
      const now = nowFn();
      const v = remainingView({
        remainingMin: mine.remainingMin,
        asOf,
        nowSec: Math.floor(now.getTime() / 1000),
        pcOnline,
        snapshotDate: mine.today?.date,
        currentDate: localDate(now),
      });
      if (v.mode === 'countdown') {
        const p = countdownParts(v.seconds);
        countdown.textContent = t(p.key, p.vars);
        countdown.hidden = false;
        staticLine.hidden = true;
      } else {
        countdown.hidden = true;
        staticLine.hidden = false;
        staticLine.textContent = v.asOfHM ? t('fam.time.perHM', { time: v.asOfHM }) : t('fam.time.unknown');
      }
    };
    tick();
    if (timer) clearInterval(timer);
    timer = setInterval(tick, 1000);

    const rows = weekRows(mine.week, mine.today?.date).map((d) => h('li', { className: d.isToday ? 'today' : '' },
      h('span', { text: d.date }),
      h('span', { text: t('fam.time.dayLine', { minutes: d.minutes, start: d.start, end: d.end }) }),
      d.isException ? h('span', { className: 'chip chip-neutral', text: t('fam.time.exception') }) : null));

    const askRow = h('div', { className: 'actions wrap' }, ASK_KINDS.map((k) => h('button', {
      className: 'secondary',
      text: t('fam.ask.' + k),
      disabled: k === 'turn' && !pcOnline,
      attrs: k === 'turn' && !pcOnline ? { title: t('fam.card.pcOff') } : {},
      on: { click: () => openAsk(k) },
    })));

    const items = historyItems(reqRes && reqRes.ok && reqRes.body ? reqRes.body.requests : []);
    const history = h('div', { className: 'history' }, items.length
      ? items.map((it) => historyEntry(it, { pcOnline, api }))
      : h('p', { className: 'muted', text: t('fam.history.none') }));
    view.replaceChildren(
      countdown,
      staticLine,
      h('p', { text: t('fam.time.window', {
        start: today.start || '--:--', end: today.end || '--:--',
      }) }),
      h('h3', { text: t('fam.time.week') }),
      h('ul', { className: 'week' }, rows),
      h('h3', { text: t('fam.ask.heading') }),
      askRow,
      askHost,
      h('h3', { text: t('fam.history.title') }),
      history,
    );

    function openAsk(kind) {
      askHost.replaceChildren();
      const clientId = newClientId();
      const minutes = h('input', { attrs: { type: 'number', inputmode: 'numeric', min: '1', max: '480' } });
      const start = h('input', { attrs: { type: 'time' } });
      const end = h('input', { attrs: { type: 'time' } });
      const date = h('input', { attrs: { type: 'date' } });
      const reason = h('input', { attrs: { maxlength: '200', type: 'text' } });
      const fields = [];
      if (kind === 'extra_time') fields.push(h('label', { className: 'field' }, t('fam.ask.minutesLabel'), minutes));
      if (kind === 'schedule') {
        fields.push(h('label', { className: 'field' }, t('fam.ask.minutesLabel'), minutes),
          h('label', { className: 'field' }, t('fam.card.startLabel'), start),
          h('label', { className: 'field' }, t('fam.card.endLabel'), end));
      }
      if (kind === 'day_off') fields.push(h('label', { className: 'field' }, t('fam.ask.dateLabel'), date));
      if (kind === 'turn') fields.push(h('p', { className: 'muted', text: t('fam.ask.turnHint') }));
      if (kind !== 'turn') fields.push(h('label', { className: 'field' }, t('fam.ask.reasonLabel'), reason));

      let sh = null;
      const send = async (showError) => {
        const built = buildAsk(kind, {
          minutes: minutes.value, start: start.value, end: end.value, targetDate: date.value, reason: reason.value,
        }, clientId);
        if (!built.ok) return showError(built.key);
        const conv = outboxSend && convId ? convId() : 0;
        if (conv) {
          const { clientId: _own, ...payload } = built.body; // the outbox assigns the id
          try {
            await outboxSend({ conv, kind: 'ask', payload });
          } catch (e) {
            return showError(errorKey(e && e.code));
          }
          sh.close();
          askHost.replaceChildren(h('p', { className: 'notice', text: t('fam.ask.sent') }));
          refresh(true);
          return;
        }
        const res = await api.ask(built.body);
        if (res.ok) {
          sh.close();
          const note = queuedAnswer(res.body) ? t('fam.ask.queued') : t('fam.ask.sent');
          askHost.replaceChildren(h('p', { className: 'notice', text: note }));
          refresh(true);
          return;
        }
        // a network error keeps the same clientId, so a second tap cannot create a second ask
        showError(errorKey(res.body && res.body.code));
      };
      sh = sheet(askHost, t('fam.ask.' + kind), h('div', { className: 'stack' }, fields), [
        { label: t('fam.card.cancel'), onClick: () => { askHost.replaceChildren(); } },
        { label: t('fam.ask.send'), primary: true, onClick: send },
      ]);
    }
  }

  await refresh();
  return {
    refresh,
    stop: () => {
      if (timer) clearInterval(timer);
      timer = null;
    },
  };
}

// historyEntry: one request of the history, a card without buttons plus when it last changed.
// An ask that waits for the PC is a pending one; the note says why nobody answered yet.
function historyEntry(item, { pcOnline, api }) {
  const when = item.when ? formatLinkedAt(item.when, document.documentElement.lang) : '';
  return h('div', { className: 'history-item' },
    renderCard({ payload: item.payload, role: 'child', pcOnline, api }),
    item.queued ? h('p', { className: 'muted small', text: t('fam.history.waitingPc') }) : null,
    when ? h('p', { className: 'muted small', text: t('fam.history.when', { when }) }) : null);
}

// ---- admin: children panel ------------------------------------------------------------

export async function mountAdminChildren(root, { api = makeApi(), nowFn = () => new Date() } = {}) {
  await loadI18n();
  const list = h('div', { className: 'children' });
  const linkHost = h('div', { className: 'link-host' });
  const reqHost = h('div', { className: 'pending-requests' });
  const dash = h('a', { className: 'fam-dash-link', text: t('fam.kids.openDash'), attrs: { href: '/admin' } });
  root.replaceChildren(h('p', { className: 'muted small', text: t('fam.kids.dashHint') }), dash, reqHost, list, linkHost);
  let linkTimer = null;

  // refresh(true) is the timer / frame / visibility refresh: it leaves an open sheet alone.
  async function refresh(auto = false) {
    if (auto && list.querySelector('.sheet')) return;
    const [res, reqRes] = await Promise.all([api.snapshot(), api.requests ? api.requests() : Promise.resolve(null)]);
    if (res.ok) renderPending(reqRes && reqRes.ok && reqRes.body ? reqRes.body.requests : [], Boolean(res.body && res.body.pcOnline));
    if (!res.ok) {
      list.replaceChildren(h('p', { className: 'error', text: t(errorKey(res.body && res.body.code)) }));
      return;
    }
    const { children = [], pcOnline = false, asOfLabel = '' } = res.body;
    if (!pcOnline) list.replaceChildren(h('p', { className: 'notice', text: t('fam.kids.pcOff', { when: asOfLabel }) }));
    else list.replaceChildren();
    if (children.length === 0) {
      list.append(h('p', { className: 'muted', text: t('fam.kids.none') }));
      return;
    }
    for (const c of children) list.append(childCard(c, pcOnline));
  }

  // What waits for a decision: the same card as in the chat, so the admin can answer here too.
  function renderPending(requests, pcOnline) {
    const items = historyItems(requests).filter((x) => x.payload.state === 'pending');
    reqHost.replaceChildren(h('h3', { text: t('fam.kids.pending') }));
    if (!items.length) {
      reqHost.append(h('p', { className: 'muted', text: t('fam.kids.noPending') }));
      return;
    }
    for (const it of items) {
      reqHost.append(h('div', { className: 'history-item' },
        h('p', { className: 'muted small', text: it.childName }),
        renderCard({ payload: it.payload, role: 'admin', pcOnline, api, onChanged: () => setTimeout(() => refresh(true), 1500) })));
    }
  }

  function childCard(c, pcOnline) {
    const status = [];
    status.push(h('span', { className: 'chip chip-' + (c.active ? 'ok' : 'neutral'),
      text: t(c.active ? 'fam.kids.onPc' : 'fam.kids.offPc') }));
    if (c.locked) status.push(h('span', { className: 'chip chip-bad', text: t('fam.kids.locked') }));
    if (c.capped) status.push(h('span', { className: 'chip chip-pending', text: t('fam.kids.capped') }));
    const quick = (label, action, minutes) => h('button', {
      className: 'secondary',
      text: label,
      disabled: !pcOnline,
      attrs: pcOnline ? {} : { title: t('fam.card.pcOff') },
      on: { click: () => quickAction(c, action, minutes, label) },
    });
    return h('article', { className: 'card child' },
      h('p', { className: 'card-title', text: c.name }),
      h('p', { text: t('fam.kids.remaining', { minutes: c.remainingMin }) }),
      h('div', { className: 'actions wrap' }, status),
      h('div', { className: 'actions wrap' },
        quick(t('fam.kids.plus15'), 'grant', 15),
        quick(t('fam.kids.minus15'), 'take', 15),
        quick(t('fam.kids.lock'), 'lock', 0),
        quick(t('fam.kids.message'), 'message', 0)),
      h('button', {
        className: 'secondary',
        text: t('fam.kids.linkPhone'),
        on: { click: () => makeLink(c) },
      }));
  }

  function quickAction(c, action, minutes, label) {
    if (action === 'message') {
      const input = h('textarea', { attrs: { maxlength: '200', rows: '3' } });
      const urgent = h('input', { attrs: { type: 'checkbox' } });
      const sh = sheet(list, t('fam.kids.messageTitle', { name: c.name }),
        h('div', { className: 'stack' }, h('label', { className: 'field' }, t('fam.kids.messageLabel'), input),
          h('label', { className: 'check' }, urgent, t('fam.kids.urgent'))),
        [
          { label: t('fam.card.cancel'), onClick: () => sh.close() },
          { label: t('fam.kids.send'), primary: true, onClick: async (showError) => {
            const text = input.value.trim();
            if (!text) return showError('fam.err.textEmpty');
            const res = await api.actions({ childSid: c.sid, action: 'message', text, urgent: urgent.checked });
            if (!res.ok) return showError(errorKey(res.body && res.body.code));
            sh.close();
            await refresh();
          } },
        ]);
      return;
    }
    const sh = sheet(list, label + ' · ' + c.name,
      h('p', { text: t('fam.kids.confirm.' + action, { name: c.name, minutes }) }),
      [
        { label: t('fam.card.cancel'), onClick: () => sh.close() },
        { label: label, primary: true, onClick: async (showError) => {
          const body = { childSid: c.sid, action };
          if (action === 'grant' || action === 'take') body.minutes = minutes;
          const res = await api.actions(body);
          if (!res.ok) return showError(errorKey(res.body && res.body.code));
          sh.close();
          await refresh();
        } },
      ]);
  }

  async function makeLink(c) {
    const res = await api.adminCreateLink(c.sid);
    linkHost.replaceChildren();
    if (!res.ok) {
      linkHost.append(h('p', { className: 'error', text: t(errorKey(res.body && res.body.code)) }));
      return;
    }
    const { url = '', code = '', expiresAt = 0 } = res.body;
    const timeLine = h('p', { className: 'muted' });
    const copy = h('button', {
      className: 'secondary',
      text: t('fam.link.copy'),
      on: { click: async () => {
        try { await navigator.clipboard.writeText(url); copy.textContent = t('fam.link.copied'); } catch (e) { /* no clipboard: the text is on screen */ }
      } },
    });
    linkHost.append(
      h('h3', { text: t('fam.link.title', { name: c.name }) }),
      h('p', { className: 'muted small', text: t('fam.link.hint') }),
      h('input', { className: 'mono', value: url, attrs: { readonly: 'readonly', 'aria-label': t('fam.link.title', { name: c.name }) } }),
      copy,
      h('div', { className: 'qr-box' }, [qrSvg(url, { label: t('fam.link.qr', { name: c.name }) })]),
      h('p', { className: 'code', text: formatCode(code) }),
      timeLine,
    );
    if (linkTimer) clearInterval(linkTimer);
    const tick = () => {
      const left = Math.max(0, Number(expiresAt) - Math.floor(nowFn().getTime() / 1000));
      if (left <= 0) {
        timeLine.textContent = t('fam.link.expired');
        clearInterval(linkTimer);
        linkTimer = null;
        return;
      }
      timeLine.textContent = t('fam.link.countdown', { time: Math.floor(left / 60) + ':' + String(left % 60).padStart(2, '0') });
    };
    tick();
    linkTimer = setInterval(tick, 1000);
  }

  await refresh();
  return { refresh, stop: () => { if (linkTimer) clearInterval(linkTimer); linkTimer = null; } };
}

function formatCode(code) {
  const d = String(code || '');
  return d.length === 6 ? d.slice(0, 3) + ' ' + d.slice(3) : d;
}

// ---- admin: settings -----------------------------------------------------------------

export async function mountAdminSettings(root, { api = makeApi() } = {}) {
  await loadI18n();
  const status = h('p', { className: 'notice', hidden: true });
  const storageHost = h('div', { className: 'storage' });
  const retentionPreviewLine = h('p', { className: 'muted' });
  const retention = h('select', { attrs: { 'aria-label': t('fam.set.retention') } },
    RETENTION_CHOICES.map((m) => h('option', { value: String(m), text: t('fam.retention.months', { n: m }) })));
  const adminName = h('input', { attrs: { maxlength: '40', type: 'text' } });
  const quietRows = h('div', { className: 'stack' });
  const pinHost = h('div', { className: 'stack' });
  const devicesHost = h('div', { className: 'stack' });
  let quiet = [];
  const chatOn = h('input', { attrs: { type: 'checkbox' } });
  const dayoffMinutes = minutesInput('', t('fam.set.dayoffMinutes'));
  const dayoffStart = timeInput('', t('fam.set.dayoffStart'));
  const dayoffEnd = timeInput('', t('fam.set.dayoffEnd'));
  const famStatus = h('p', { className: 'notice', hidden: true, attrs: { role: 'status' } });

  root.replaceChildren(
    h('h2', { text: t('fam.set.title') }),
    status,
    h('section', { className: 'panel' }, h('h3', { text: t('fam.set.famTitle') }),
      h('p', { className: 'muted small', text: t('fam.set.famHint') }),
      h('label', { className: 'field' }, chatOn, ' ', t('fam.set.chatEnabled')),
      dayoffMinutes, dayoffStart, dayoffEnd,
      h('button', { className: 'primary', text: t('fam.set.famSave'), on: { click: saveFam } }),
      famStatus),
    h('section', { className: 'panel' }, h('h3', { text: t('fam.set.storage') }), storageHost),
    h('section', { className: 'panel' }, h('h3', { text: t('fam.set.retentionTitle') }), h('label', { className: 'field' }, t('fam.set.retention'), retention), retentionPreviewLine),
    h('section', { className: 'panel' }, h('h3', { text: t('fam.set.adminName') }), h('label', { className: 'field' }, t('fam.set.adminNameLabel'), adminName)),
    h('section', { className: 'panel' }, h('h3', { text: t('fam.set.quiet') }), h('p', { className: 'muted small', text: t('fam.set.quietHint') }), quietRows),
    h('button', { className: 'primary', text: t('fam.set.save'), on: { click: save } }),
    h('section', { className: 'panel' }, h('h3', { text: t('fam.set.pin') }), pinHost),
    h('section', { className: 'panel' }, h('h3', { text: t('fam.set.devices') }), devicesHost),
  );

  function say(key, isError = false) {
    status.textContent = t(key);
    status.className = isError ? 'error' : 'notice';
    status.hidden = false;
  }

  async function loadFam() {
    const res = await api.famSettings();
    if (!res.ok) return;
    const s = res.body || {};
    chatOn.checked = Boolean(s.chatEnabled);
    const d = s.dayoffTemplate || {};
    dayoffMinutes.querySelector('input').value = d.minutes ?? '';
    dayoffStart.querySelector('input').value = d.start ?? '';
    dayoffEnd.querySelector('input').value = d.end ?? '';
  }

  // The PC owns both values: the VPS forwards, and says pc_offline when the PC is not there.
  async function saveFam() {
    const built = famSettingsPayload({
      chatEnabled: chatOn.checked,
      minutes: dayoffMinutes.querySelector('input').value,
      start: dayoffStart.querySelector('input').value,
      end: dayoffEnd.querySelector('input').value,
    });
    const key = built.ok ? null : built.key;
    const res = built.ok ? await api.saveFamSettings(built.body) : null;
    const failed = !built.ok || !res.ok;
    famStatus.textContent = t(failed ? (key || errorKey(res.body && res.body.code)) : 'fam.set.famSaved');
    famStatus.className = failed ? 'error' : 'notice';
    famStatus.hidden = false;
    if (!failed) await loadFam();
  }

  async function loadStorage() {
    const res = await api.storage();
    if (!res.ok) return storageHost.replaceChildren(h('p', { className: 'error', text: t(errorKey(res.body && res.body.code)) }));
    const s = res.body;
    const level = storageLevel(s);
    const used = usedBarPercent(s);
    // Width through the CSSOM: a style attribute is inline style, which the page's CSP blocks.
    const fill = h('span');
    fill.style.width = `${used}%`;
    storageHost.replaceChildren(
      h('div', { className: 'bar ' + level, attrs: { role: 'meter', 'aria-valuemin': '0', 'aria-valuemax': '100', 'aria-valuenow': String(used) } }, fill),
      h('p', { className: level === 'ok' ? 'muted small' : 'error small', text: t('fam.storage.level.' + level, { free: Math.round(s.freePercent ?? 0) }) }),
      h('p', { className: 'muted small', text: t('fam.storage.detail', {
        images: s.imageCount ?? 0, messages: s.messageCount ?? 0, size: formatBytes(s.chatImageBytes),
      }) }),
    );
  }

  async function loadPreview() {
    const months = Number(retention.value);
    const res = await api.retentionPreview(months);
    if (!res.ok) return retentionPreviewLine.replaceChildren();
    const p = retentionPreview(res.body);
    retentionPreviewLine.textContent = t(p.key, p.vars);
  }

  async function loadSettings() {
    const res = await api.chatSettings();
    if (!res.ok) return say(errorKey(res.body && res.body.code), true);
    const s = res.body;
    retention.value = String(s.retentionMonths || 3);
    adminName.value = s.adminName || '';
    quiet = Array.isArray(s.quietDefaults) ? s.quietDefaults : [];
    quietRows.replaceChildren(...quiet.map((q, i) => {
      const from = h('input', { attrs: { type: 'time', 'aria-label': t('fam.set.quietFrom', { name: q.name }) }, value: q.from || '' });
      const to = h('input', { attrs: { type: 'time', 'aria-label': t('fam.set.quietTo', { name: q.name }) }, value: q.to || '' });
      quiet[i].__from = from;
      quiet[i].__to = to;
      return h('div', { className: 'quiet-row' }, h('span', { text: q.name }), from, to,
        h('span', { className: 'muted small', text: inQuietHours(hhmm(Date.now() / 1000), q.from, q.to) ? t('fam.set.quietNow') : '' }));
    }));
    await loadPreview();
  }

  async function save() {
    const rows = quiet.map((q) => ({ personId: q.personId, from: q.__from.value, to: q.__to.value }));
    const quietRes = quietPayload(rows);
    if (!quietRes.ok) return say(quietRes.key, true);
    const res = await api.saveChatSettings({
      retentionMonths: Number(retention.value),
      adminName: adminName.value.trim(),
      quietDefaults: quietRes.value,
    });
    if (!res.ok) return say(errorKey(res.body && res.body.code), true);
    say('fam.set.saved');
    await loadStorage();
  }

  async function loadPins() {
    const res = await api.pinStatus();
    if (!res.ok) return pinHost.replaceChildren(h('p', { className: 'error', text: t(errorKey(res.body && res.body.code)) }));
    const kids = (res.body && res.body.children) || [];
    if (kids.length === 0) return pinHost.replaceChildren(h('p', { className: 'muted', text: t('fam.pin.none') }));
    pinHost.replaceChildren(...kids.map((k) => {
      const locked = Number(k.lockedUntil) > 0;
      const row = h('div', { className: 'pin-row' },
        h('span', { text: k.name }),
        h('span', { className: 'chip chip-' + (k.hasPin ? 'ok' : 'neutral'), text: t(k.hasPin ? 'fam.pin.set' : 'fam.pin.notSet') }),
        locked ? h('span', { className: 'chip chip-bad', text: t('fam.pin.locked') }) : null,
        h('button', { className: 'secondary', text: t('fam.pin.setButton'), on: { click: () => setPin(k) } }),
        k.hasPin ? h('button', { className: 'secondary', text: t('fam.pin.clear'), on: { click: async () => {
          const r = await api.pinClear(k.personId);
          say(r.ok ? 'fam.pin.cleared' : errorKey(r.body && r.body.code), !r.ok);
          await loadPins();
        } } }) : null,
        locked ? h('button', { className: 'secondary', text: t('fam.pin.reset'), on: { click: async () => {
          const r = await api.pinResetLock(k.personId);
          say(r.ok ? 'fam.pin.resetDone' : errorKey(r.body && r.body.code), !r.ok);
          await loadPins();
        } } }) : null);
      return row;
    }));
  }

  function setPin(k) {
    const input = h('input', { attrs: { type: 'password', inputmode: 'numeric', maxlength: '6', autocomplete: 'off' } });
    const sh = sheet(pinHost, t('fam.pin.setTitle', { name: k.name }),
      h('label', { className: 'field' }, t('fam.pin.label'), input),
      [
        { label: t('fam.card.cancel'), onClick: () => sh.close() },
        { label: t('fam.pin.save'), primary: true, onClick: async (showError) => {
          if (!/^[0-9]{4,6}$/.test(input.value)) return showError('fam.err.pinFormat');
          const r = await api.pinSet(k.personId, input.value);
          if (!r.ok) return showError(errorKey(r.body && r.body.code));
          sh.close();
          say('fam.pin.saved');
          await loadPins();
        } },
      ]);
  }

  async function loadDevices() {
    const res = await api.devices();
    if (!res.ok) return devicesHost.replaceChildren(h('p', { className: 'error', text: t(errorKey(res.body && res.body.code)) }));
    const rows = (res.body || []).filter((d) => d.status === 'active' || d.status === 'pending');
    if (rows.length === 0) return devicesHost.replaceChildren(h('p', { className: 'muted', text: t('fam.dev.none') }));
    devicesHost.replaceChildren(...rows.map((d) => h('div', { className: 'device-row' },
      h('span', { text: d.name || '' }),
      h('span', { className: 'muted small', text: t(d.kind === 'pc' ? 'fam.dev.pc' : 'fam.dev.phone') + ' · ' + t('fam.dev.status.' + d.status) + ' · ' + (d.childName || '') }),
      h('button', { className: 'secondary', text: t('fam.dev.revoke'), on: { click: () => revoke(d) } }))));
  }

  function revoke(d) {
    const sh = sheet(devicesHost, t('fam.dev.revokeTitle', { name: d.name || '' }),
      h('p', { text: t('fam.dev.revokeBody') }),
      [
        { label: t('fam.card.cancel'), onClick: () => sh.close() },
        { label: t('fam.dev.revoke'), primary: true, onClick: async (showError) => {
          const r = await api.revokeDevice(d.id);
          if (!r.ok) return showError(errorKey(r.body && r.body.code));
          sh.close();
          await loadDevices();
        } },
      ]);
  }

  retention.addEventListener('change', loadPreview);
  await Promise.all([loadFam(), loadStorage(), loadSettings(), loadPins(), loadDevices()]);
  return { refresh: () => Promise.all([loadFam(), loadStorage(), loadSettings(), loadPins(), loadDevices()]) };
}
