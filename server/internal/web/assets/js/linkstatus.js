// What a phone shows while its link request is not decided, and how it keeps asking.
// Pure: no DOM, no fetch, no timers of its own, so tests/web drives it with plain
// functions. The server (/api/vps/link/status) is the only source of truth; nothing
// about the request is remembered in the page.
//
// Words for the visitor say "admin" on purpose: this visitor is not trusted yet, so the
// page never shows the admin's real name.

export const POLL_MS = 5000;

// status -> what to show. Anything unknown is treated as "unlinked" (the scanner).
const VIEWS = {
  pending: { titleKey: 'link.status.pending', poll: true, retry: false },
  declined: { titleKey: 'link.status.declined', poll: false, retry: true },
  expired: { titleKey: 'link.status.expired', poll: false, retry: true },
  superseded: { titleKey: 'link.status.superseded', poll: false, retry: true },
};

// viewFor turns a status reply into a view:
// { mode: 'status' | 'home' | 'scanner', titleKey, childName, createdAt, reason, retry, poll }
export function viewFor(reply) {
  const status = reply && typeof reply.status === 'string' ? reply.status : 'unlinked';
  if (status === 'active') return { mode: 'home', poll: false, retry: false };
  const v = Object.prototype.hasOwnProperty.call(VIEWS, status) ? VIEWS[status] : null;
  if (!v) return { mode: 'scanner', poll: false, retry: false };
  return {
    mode: 'status',
    status,
    titleKey: v.titleKey,
    childName: typeof reply.childName === 'string' ? reply.childName : '',
    createdAt: Number.isFinite(Number(reply.createdAt)) && Number(reply.createdAt) > 0 ? Number(reply.createdAt) : null,
    reason: status === 'declined' && typeof reply.reason === 'string' ? reply.reason.trim() : '',
    retry: v.retry,
    poll: v.poll,
  };
}

// createStatusPoller keeps asking while a request is pending and the page is visible.
//   fetchStatus() -> Promise<reply>   (a rejection or a null reply is a failed try: keep the last view, ask again)
//   render(view)                      (called for every reply)
//   navigate(path)                    (called once with '/' when the admin approved)
//   isHidden()                        (document.hidden)
//   setTimer / clearTimer             (setTimeout / clearTimeout, injectable)
// start(first?) shows `first` (a reply already fetched) or fetches one. visibility() is for the
// visibilitychange event: hidden stops the timer, visible asks at once. stop() ends everything.
export function createStatusPoller({
  fetchStatus, render, navigate, isHidden,
  setTimer = (fn, ms) => setTimeout(fn, ms),
  clearTimer = (id) => clearTimeout(id),
  interval = POLL_MS,
}) {
  let timer = null;
  let busy = false;
  let ended = false;

  function cancel() {
    if (timer !== null) { clearTimer(timer); timer = null; }
  }

  function schedule() {
    if (ended || timer !== null || isHidden()) return;
    timer = setTimer(() => { timer = null; ask(); }, interval);
  }

  function apply(reply) {
    const v = viewFor(reply);
    render(v);
    if (v.mode === 'home') {
      ended = true;
      cancel();
      navigate('/');
      return;
    }
    if (!v.poll) { ended = true; cancel(); return; }
    schedule();
  }

  async function ask() {
    if (ended || busy || isHidden()) return;
    busy = true;
    let reply = null;
    try { reply = await fetchStatus(); } catch (e) { reply = null; }
    busy = false;
    if (ended) return;
    if (!reply) { schedule(); return; }
    apply(reply);
  }

  return {
    start(first) {
      ended = false;
      cancel();
      if (first) apply(first); else ask();
    },
    visibility() {
      if (ended) return;
      if (isHidden()) { cancel(); return; }
      cancel();
      ask();
    },
    stop() { ended = true; cancel(); },
  };
}

// formatScanTime shows the scan time (unix seconds) as a local date and time. '' when unknown.
export function formatScanTime(seconds, locale) {
  const n = Number(seconds);
  if (!Number.isFinite(n) || n <= 0) return '';
  try {
    return new Date(n * 1000).toLocaleString(locale || undefined, { dateStyle: 'medium', timeStyle: 'short' });
  } catch (e) {
    return new Date(n * 1000).toISOString().slice(0, 16).replace('T', ' ');
  }
}
