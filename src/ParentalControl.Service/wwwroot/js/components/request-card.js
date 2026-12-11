// Request card for one time request (a dashboard requests[] item).
//
// createRequestCard({ request, busy?, onApprove(minutes), onDecline() }) -> HTMLElement
//   request: { id, username, requestType, requestedMinutes, targetDate, requestedStart,
//              requestedEnd, reason, createdAt }
//   Approve calls onApprove(requestedMinutes). "Beri 15" calls onApprove(15) and is left out for
//   schedule_change, turn and when requestedMinutes <= 15. Tolak calls onDecline().
//   requestType 'turn' (an escalated turn) also takes holder and escalationReason
//   ('refused' | 'no_answer'); requestedMinutes is the wrap-up time the holder gets on approval.
//   The reason shows at most 3 lines; a "more"/"less" toggle appears only when it is longer.
//   The schedule date reads as "Sab, 13 Des" (see date-label.js).
//   busy disables every button. Every button that calls the service carries data-needs-pc.
// Server text is inserted as text nodes only. Depends on dom.js, date-label.js and i18n.js, nothing from js/admin/.
import { el } from '/assets/js/components/dom.js';
import { dateLabel } from '/assets/js/components/date-label.js';
import { t, tn } from '/assets/js/i18n.js';

// True when the clamped reason is cut off. Needs the card in the document to measure.
function overflows(node) {
  return node.scrollHeight > node.clientHeight + 1;
}

export function createRequestCard({ request, busy = false, onApprove, onDecline }) {
  const isSchedule = request.requestType === 'schedule_change';
  const isTurn = request.requestType === 'turn';
  const minutes = Number(request.requestedMinutes) || 0;
  const time = String(request.createdAt || '').slice(0, 5);

  let body;
  if (isTurn) {
    const vars = { user: request.username, holder: request.holder };
    body = request.escalationReason === 'refused'
      ? t('component.request.turn_refused', vars)
      : t('component.request.turn_no_answer', vars);
  } else if (isSchedule) {
    body = tn(minutes, 'component.request.schedule_body_one', 'component.request.schedule_body', {
      user: request.username, date: request.targetDate ? dateLabel(request.targetDate) : '', minutes,
      start: request.requestedStart || '', end: request.requestedEnd || ''
    });
  } else {
    body = tn(minutes, 'component.request.body_one', 'component.request.body', { user: request.username, minutes });
  }

  const showGive15 = !isSchedule && !isTurn && minutes > 15;

  let expanded = false;
  const reason = request.reason
    ? el('p', { class: 'request-card-reason is-clamped' }, request.reason)
    : null;
  const toggle = el('button', {
    type: 'button', class: 'btn btn-quiet request-card-toggle', hidden: true,
    'aria-expanded': 'false',
    onClick: () => {
      expanded = !expanded;
      reason.classList.toggle('is-clamped', !expanded);
      toggle.setAttribute('aria-expanded', String(expanded));
      toggle.textContent = expanded ? t('component.request.reason_less') : t('component.request.reason_more');
    }
  }, t('component.request.reason_more'));

  // Runs after the caller has inserted the card, so the clamp can be measured.
  if (reason) {
    requestAnimationFrame(() => {
      if (reason.isConnected) toggle.hidden = !(expanded || overflows(reason));
    });
  }

  return el('article', { class: 'request-card' },
    el('h3', { class: 'request-card-title' }, isTurn
      ? t('component.request.turn_title', { time })
      : t('component.request.title', { time })),
    el('p', { class: 'request-card-body' }, body),
    isTurn && minutes > 0 ? el('p', { class: 'request-card-reason' },
      tn(minutes, 'component.request.turn_approve_one', 'component.request.turn_approve', { holder: request.holder })) : null,
    reason,
    reason ? toggle : null,
    el('div', { class: 'request-card-actions' },
      el('button', {
        type: 'button', class: 'btn btn-primary', 'data-needs-pc': true, disabled: busy,
        onClick: () => onApprove(minutes)
      }, t('component.request.approve')),
      showGive15 ? el('button', {
        type: 'button', class: 'btn btn-raised', 'data-needs-pc': true, disabled: busy,
        onClick: () => onApprove(15)
      }, t('component.request.give15')) : null,
      el('button', {
        type: 'button', class: 'btn btn-quiet btn-danger', 'data-needs-pc': true, disabled: busy,
        onClick: () => onDecline()
      }, t('component.request.decline'))));
}
