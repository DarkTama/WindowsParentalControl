// Request and link card rules: which state chip and buttons a card shows, and the
// checks before an admin sends a decision. Pure: no DOM, no fetch, so node tests load it.
//
// The server (family/cards.go, links.go) is the authority. These helpers only decide
// what the page offers; a refused decision still comes back as an error code.

export const CARD_KINDS = Object.freeze(['extra_time', 'schedule', 'day_off', 'turn', 'link']);
export const MAX_PARTIAL_SCHEDULE_MINUTES = 480;
export const MAX_REASON_CHARS = 200;

const STATE_TONE = Object.freeze({
  queued: 'neutral',
  pending: 'pending',
  approved: 'ok',
  partial: 'ok',
  declined: 'bad',
  cancelled: 'neutral',
  dropped: 'neutral',
  expired: 'neutral',
  superseded: 'neutral',
});

// Every state the server can store, so the chip never shows a raw value.
export const CARD_STATES = Object.freeze(Object.keys(STATE_TONE));

const TIME_RE = /^([01]\d|2[0-3]):[0-5]\d$/;

export function isTime(s) {
  return typeof s === 'string' && TIME_RE.test(s);
}

export function timeToMinutes(s) {
  if (!isTime(s)) return -1;
  return Number(s.slice(0, 2)) * 60 + Number(s.slice(3, 5));
}

// stateChip returns the i18n key and tone for a card state. Unknown states show as "neutral".
export function stateChip(state) {
  const known = Object.prototype.hasOwnProperty.call(STATE_TONE, state);
  return {
    key: known ? 'fam.state.' + state : 'fam.state.unknown',
    tone: known ? STATE_TONE[state] : 'neutral',
  };
}

// cardButtons lists what an admin may press on a card. Children never see buttons.
// Only a pending card can be decided. Request cards need the PC; a link card is
// decided on the VPS, so it does not wait for the PC.
export function cardButtons(card, { role, pcOnline }) {
  if (role !== 'admin' || !card || card.state !== 'pending') return [];
  const isLink = card.kind === 'link';
  const offPc = !isLink && !pcOnline;
  const reason = offPc ? 'fam.card.pcOff' : null;
  if (isLink) {
    const replaces = Boolean(card.payload && card.payload.replacesOld);
    return [
      { action: 'approve', key: replaces ? 'fam.card.replace' : 'fam.card.approve', enabled: true, reason: null },
      { action: 'decline', key: 'fam.card.decline', enabled: true, reason: null },
    ];
  }
  const buttons = [{ action: 'approve', key: 'fam.card.approve', enabled: !offPc, reason }];
  if (card.kind === 'extra_time' || card.kind === 'schedule') {
    buttons.push({ action: 'partial', key: 'fam.card.partial', enabled: !offPc, reason });
  }
  buttons.push({ action: 'decline', key: 'fam.card.decline', enabled: !offPc, reason });
  return buttons;
}

// cardTitleKey gives the heading of a card by kind.
export function cardTitleKey(kind) {
  return CARD_KINDS.includes(kind) ? 'fam.card.kind.' + kind : 'fam.card.kind.unknown';
}

// cardDetail reads the facts a card shows from its payload. Missing values are null.
export function cardDetail(card) {
  const p = (card && card.payload) || {};
  const num = (v) => (Number.isFinite(Number(v)) && v !== null && v !== '' ? Number(v) : null);
  return {
    minutes: num(p.minutes),
    decidedMinutes: num(p.decidedMinutes),
    start: isTime(p.start) ? p.start : null,
    end: isTime(p.end) ? p.end : null,
    targetDate: typeof p.targetDate === 'string' ? p.targetDate : null,
    reason: typeof p.reason === 'string' ? p.reason : '',
    declineReason: typeof p.declineReason === 'string' ? p.declineReason : '',
    childName: typeof p.childName === 'string' ? p.childName : '',
    deviceName: typeof p.deviceName === 'string' ? p.deviceName : '',
    oldDeviceName: typeof p.oldDeviceName === 'string' ? p.oldDeviceName : '',
    linkedAt: Number.isFinite(Number(p.linkedAt)) && Number(p.linkedAt) > 0 ? Number(p.linkedAt) : null,
  };
}

// formatLinkedAt shows when a phone was scanned (unix seconds) as a local date and time,
// so two cards for the same child can be told apart. '' when the time is unknown.
export function formatLinkedAt(seconds, locale) {
  const n = Number(seconds);
  if (!Number.isFinite(n) || n <= 0) return '';
  try {
    return new Date(n * 1000).toLocaleString(locale || undefined, { dateStyle: 'medium', timeStyle: 'short' });
  } catch (e) {
    return new Date(n * 1000).toISOString().slice(0, 16).replace('T', ' ');
  }
}

// partialError checks an admin's partial approval before it is sent.
// extra_time: 1..asked minutes (never more than the child asked for).
// schedule:   1..480 minutes and a start before the end.
// Returns null when valid, else an i18n key.
export function partialError(kind, { minutes, asked, start, end }) {
  const m = Number(minutes);
  if (kind === 'extra_time') {
    if (!Number.isInteger(m) || m < 1 || (asked !== undefined && asked !== null && m > asked)) {
      return 'fam.err.minutesRange';
    }
    return null;
  }
  if (kind === 'schedule') {
    if (!Number.isInteger(m) || m < 1 || m > MAX_PARTIAL_SCHEDULE_MINUTES) return 'fam.err.minutesRange';
    if (!isTime(start) || !isTime(end) || timeToMinutes(start) >= timeToMinutes(end)) return 'fam.err.timeWindow';
    return null;
  }
  return 'fam.err.unsupported';
}

// reasonError checks a decline reason: free text, at most 200 characters after trimming.
export function reasonError(text) {
  const t = String(text ?? '').trim();
  return t.length > MAX_REASON_CHARS ? 'fam.err.reasonLong' : null;
}

// decideBody builds the POST body of /api/fam/card/{id}/decide. It only includes the
// fields the action uses, so the server never sees stale form values.
export function decideBody(action, form = {}) {
  if (action === 'approve') return { action };
  if (action === 'decline') {
    const body = { action: 'decline' };
    const reason = String(form.reason ?? '').trim();
    if (reason) body.reason = reason;
    return body;
  }
  if (action === 'partial') {
    const body = { action: 'partial', minutes: Number(form.minutes) };
    if (form.kind === 'schedule') {
      body.start = form.start;
      body.end = form.end;
    }
    return body;
  }
  return null;
}
