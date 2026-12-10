// Request card for one time request (a dashboard requests[] item).
//
// createRequestCard({ request, busy?, onApprove(minutes), onDecline() }) -> HTMLElement
//   request: { id, username, requestType, requestedMinutes, targetDate, requestedStart,
//              requestedEnd, reason, createdAt }
//   Approve calls onApprove(requestedMinutes). "Beri 15" calls onApprove(15) and is left out for
//   schedule_change and when requestedMinutes <= 15. Tolak calls onDecline().
//   busy disables every button. Every button carries data-needs-pc.
// Server text is inserted as text nodes only. Depends on dom.js and i18n.js, nothing from js/admin/.
import { el } from '/assets/js/components/dom.js';
import { t, tn } from '/assets/js/i18n.js';

export function createRequestCard({ request, busy = false, onApprove, onDecline }) {
  const isSchedule = request.requestType === 'schedule_change';
  const minutes = Number(request.requestedMinutes) || 0;
  const time = String(request.createdAt || '').slice(0, 5);

  const body = isSchedule
    ? tn(minutes, 'component.request.schedule_body_one', 'component.request.schedule_body', {
      user: request.username, date: request.targetDate || '', minutes,
      start: request.requestedStart || '', end: request.requestedEnd || ''
    })
    : tn(minutes, 'component.request.body_one', 'component.request.body', { user: request.username, minutes });

  const showGive15 = !isSchedule && minutes > 15;

  return el('article', { class: 'request-card' },
    el('h3', { class: 'request-card-title' }, t('component.request.title', { time })),
    el('p', { class: 'request-card-body' }, body),
    request.reason ? el('p', { class: 'request-card-reason' }, request.reason) : null,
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
