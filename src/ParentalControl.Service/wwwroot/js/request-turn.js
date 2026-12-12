// Portal tab "Minta giliran": who is asking, whose turn it is, and the child's own turn request.
//
// initTurn(root, { children, initialUser, onChoose?, onFirstLive? }) -> { choose(name), setActive(bool), render() }
//   root is filled once; render() only rewrites text and visibility, so focus stays where it was.
//   The chosen child is remembered on this phone (pc.me). GET /api/turn/state is polled every 5 s while
//   the tab is open or the child has a live request. Turns do not depend on internet or the daily limit.
//   onChoose(name) runs when a name is tapped here; onFirstLive() runs once if the first answer already
//   holds a live request.
import { t } from '/assets/js/i18n.js';
import { el } from '/assets/js/components/dom.js';
import { elsewhereFor } from '/assets/js/request-mode.js';

const STORE_KEY = 'pc.me';
const POLL_MS = 5000;
const CANCELLABLE = ['ASKING', 'ESCALATED', 'COUNTDOWN'];

export function readMe() {
  try {
    return localStorage.getItem(STORE_KEY);
  } catch (e) {
    return null;
  }
}

export function writeMe(name) {
  try {
    localStorage.setItem(STORE_KEY, name);
  } catch (e) {
    // Storage blocked: the choice lasts for this page view only.
  }
}

function clock(seconds) {
  return `${String(Math.floor(seconds / 60)).padStart(2, '0')}:${String(seconds % 60).padStart(2, '0')}`;
}

export function initTurn(root, { children, initialUser, onChoose, onFirstLive }) {
  const known = name => children.find(c => c.toLowerCase() === String(name ?? '').toLowerCase()) ?? null;

  let me = known(initialUser) ?? known(readMe());
  let state = null;         // last answer for `me`
  let deadline = 0;         // when the shown countdown reaches zero
  let active = false;
  let busy = false;
  let refusal = null;       // () => why the last ask or cancel did not go through
  let offline = false;      // the last poll did not get an answer
  let pollTimer = 0;
  let sequence = 0;         // answers to an older question are dropped
  let first = true;

  const label = el('span', { class: 'field-label', id: 'turnMeLabel' });
  const chips = children.map(name => el('button', {
    type: 'button', class: 'me-chip', 'data-name': name, onClick: () => { choose(name); onChoose?.(name); }
  }, name));
  const holderLine = el('p', { class: 'turn-holder' });
  const nextLine = el('p', { class: 'turn-next' });
  const board = el('div', { class: 'turn-board' }, holderLine, nextLine);
  const title = el('p', { class: 'turn-title', role: 'status' });
  const timer = el('p', { class: 'turn-timer' });
  const detail = el('p', { class: 'turn-detail' });
  const requestBox = el('div', { class: 'turn-request' }, title, timer, detail);
  const hint = el('p', { class: 'turn-hint' });
  const error = el('div', { class: 'banner banner-error', role: 'alert' });
  const askButton = el('button', { type: 'button', class: 'submit-btn', onClick: ask });
  const cancelButton = el('button', { type: 'button', class: 'turn-cancel', onClick: cancel });

  root.replaceChildren(
    label,
    el('div', { class: 'me-chips', role: 'group', 'aria-labelledby': 'turnMeLabel' }, chips),
    board, requestBox, error, askButton, hint, cancelButton);

  const status = () => state?.request?.status ?? null;
  const live = () => CANCELLABLE.includes(status()) || status() === 'HANDOVER';

  // Only on change, so a live region is not read out again every poll.
  function write(node, text) {
    node.hidden = !text;
    if (node.textContent !== (text || '')) node.textContent = text || '';
  }

  function paintTimer() {
    const running = (status() === 'ASKING' || status() === 'COUNTDOWN') && deadline > 0;
    write(timer, running ? clock(Math.max(0, Math.ceil((deadline - Date.now()) / 1000))) : '');
  }

  function requestText() {
    const request = state?.request;
    if (!request) return [null, null];
    const holder = request.holder ?? '';
    switch (request.status) {
      case 'ASKING': return [t('request.turn.asking', { holder }), t('request.turn.asking_hint')];
      case 'ESCALATED': return [t('request.turn.escalated'), t('request.turn.escalated_hint')];
      case 'COUNTDOWN': return [t('request.turn.countdown', { holder }), null];
      case 'HANDOVER': return [state.holder === me ? t('request.turn.yours') : t('request.turn.sign_in'), null];
      case 'DECLINED': return [t('request.turn.declined'), request.declineReason ? `“${request.declineReason}”` : null];
      default: return [null, null]; // CANCELLED and DONE are over; the ask button says what is possible now.
    }
  }

  function render() {
    label.textContent = t('request.turn.me');
    for (const chip of chips) chip.setAttribute('aria-pressed', String(chip.dataset.name === me));

    board.hidden = !state;
    write(holderLine, !state ? '' : state.holder
      ? t('request.turn.holder', { user: state.holder })
      : t('request.turn.holder_none'));
    write(nextLine, !state?.next ? '' : state.nextAt
      ? t('request.turn.next_at', { user: state.next, time: state.nextAt })
      : t('request.turn.next', { user: state.next }));

    const [heading, body] = requestText();
    requestBox.hidden = !heading;
    requestBox.dataset.status = status() ?? '';
    write(title, heading);
    write(detail, body);
    paintTimer();

    write(error, refusal?.() ?? (offline ? t('request.feedback.connect') : ''));

    askButton.hidden = !me || !state || live();
    askButton.disabled = busy || !state?.canAsk;
    askButton.textContent = busy ? t('request.turn.sending') : t('request.turn.ask');

    write(hint, !me ? t('request.turn.choose')
      : state && !live() && !state.canAsk && state.code ? t(`error.${state.code}`) : '');

    cancelButton.hidden = !CANCELLABLE.includes(status());
    cancelButton.disabled = busy;
    cancelButton.textContent = t('request.turn.cancel');
  }

  function schedule() {
    clearTimeout(pollTimer);
    if (active || live()) pollTimer = setTimeout(refresh, POLL_MS);
  }

  async function refresh() {
    clearTimeout(pollTimer);
    const mine = ++sequence;
    try {
      const res = await fetch(`/api/turn/state${me ? `?user=${encodeURIComponent(me)}` : ''}`, { cache: 'no-store' });
      if (!res.ok) {
        const to = elsewhereFor(res.status, await res.json().catch(() => null));
        if (to) {
          location.replace(to);
          return;
        }
        throw new Error(String(res.status));
      }
      const data = await res.json();
      if (mine !== sequence) return;
      state = data;
      const seconds = data.request?.status === 'ASKING' ? data.request.answerSeconds : data.request?.lockSeconds;
      deadline = seconds ? Date.now() + seconds * 1000 : 0;
      offline = false;
      if (first) {
        first = false;
        if (live()) onFirstLive?.();
      }
    } catch (e) {
      if (mine !== sequence) return;
      offline = true; // Keep what is on screen and say it may be old.
    }
    render();
    schedule();
  }

  function choose(name) {
    if (name === me) return;
    me = name;
    writeMe(name);
    state = null;
    refusal = null;
    render();
    refresh();
  }

  async function send(path, body) {
    if (busy) return;
    busy = true;
    refusal = null;
    render();
    try {
      const res = await fetch(path, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body)
      });
      if (!res.ok) {
        const data = await res.json().catch(() => null);
        const to = elsewhereFor(res.status, data);
        if (to) {
          location.replace(to);
          return;
        }
        const code = data?.code;
        refusal = () => (code ? t(`error.${code}`, data.args) : t('request.turn.failed'));
      }
    } catch (e) {
      refusal = () => t('request.feedback.connect');
    }
    await refresh();
    busy = false;
    render();
  }

  function ask() {
    send('/api/turn', { username: me });
  }

  function cancel() {
    send('/api/turn/cancel', { username: me, requestId: state.request.id });
  }

  setInterval(paintTimer, 1000);
  document.addEventListener('visibilitychange', () => { if (!document.hidden && (active || live())) refresh(); });

  render();
  refresh();

  return {
    choose,
    setActive(value) {
      if (value === active) return;
      active = value;
      refusal = null;
      if (active) refresh();
      else schedule();
    },
    render
  };
}
