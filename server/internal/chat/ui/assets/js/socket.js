// WebSocket client with reconnect, a polling fallback and ack tracking.
//
// Backoff: 1 s doubling to 30 s, each wait shortened by up to `jitter` of
// itself. The server pings every 25 s and drops us after 60 s of silence; we
// mirror that: no frame for deadAfterMs closes the socket and reconnects.
// After three upgrades in a row that never opened, onPoll() runs every pollMs
// until a socket opens, so the chat still moves behind a proxy that blocks it.
//
// Everything time-related is injected, so the node test drives it with fakes
// and can prove close() leaves no timer behind.

export function backoffDelay(failures, { base = 1000, max = 30000, jitter = 0.2, random = Math.random } = {}) {
  const raw = Math.min(max, base * 2 ** Math.max(0, failures - 1));
  return Math.round(raw * (1 - jitter * random()));
}

export function createSocket({
  url,
  WebSocketCtor,
  // Wrapped, not the bare functions: called as timers.setTimeout(...) a browser throws
  // "Illegal invocation" (this !== window), which killed the socket before it ever opened.
  timers = {
    setTimeout: (fn, ms) => setTimeout(fn, ms),
    clearTimeout: (id) => clearTimeout(id),
    setInterval: (fn, ms) => setInterval(fn, ms),
    clearInterval: (id) => clearInterval(id),
  },
  random = Math.random,
  onFrame = () => {},
  onState = () => {},
  onPoll = () => {},
  pollMs = 10_000,
  deadAfterMs = 60_000,
  failuresBeforePolling = 3,
  backoff = {},
} = {}) {
  let ws = null;
  let state = 'closed'; // closed | connecting | open
  let failures = 0;
  let opened = false;
  let retryTimer = null;
  let pollTimer = null;
  let deadTimer = null;
  let stopped = true;
  const pendingAcks = new Map(); // clientId -> { resolve, reject, timer }

  const setState = (s) => {
    if (state === s) return;
    state = s;
    onState(s);
  };

  function armDead() {
    timers.clearTimeout(deadTimer);
    deadTimer = timers.setTimeout(() => {
      if (ws) ws.close();
    }, deadAfterMs);
  }

  function startPolling() {
    if (pollTimer !== null) return;
    pollTimer = timers.setInterval(() => onPoll(), pollMs);
    onPoll();
  }
  function stopPolling() {
    if (pollTimer === null) return;
    timers.clearInterval(pollTimer);
    pollTimer = null;
  }

  function failPending(code) {
    for (const [id, p] of pendingAcks) {
      timers.clearTimeout(p.timer);
      p.reject({ network: true, code });
      pendingAcks.delete(id);
    }
  }

  function scheduleRetry() {
    if (stopped) return;
    timers.clearTimeout(retryTimer);
    retryTimer = timers.setTimeout(connect, backoffDelay(Math.max(1, failures), { ...backoff, random }));
  }

  function connect() {
    if (stopped || state !== 'closed') return;
    timers.clearTimeout(retryTimer);
    retryTimer = null;
    opened = false;
    setState('connecting');
    let sock;
    try {
      sock = new WebSocketCtor(url);
    } catch {
      setState('closed');
      failures += 1;
      if (failures >= failuresBeforePolling) startPolling();
      scheduleRetry();
      return;
    }
    ws = sock;
    sock.onopen = () => {
      if (ws !== sock) return;
      opened = true;
      failures = 0;
      stopPolling();
      setState('open');
      armDead();
    };
    sock.onmessage = (ev) => {
      if (ws !== sock) return;
      armDead();
      let frame;
      try {
        frame = JSON.parse(ev.data);
      } catch {
        return;
      }
      if (!frame || typeof frame.t !== 'string') return;
      if (frame.t === 'ping') {
        sock.send('{"t":"pong"}');
        return;
      }
      if (frame.t === 'ack' && typeof frame.clientId === 'string') {
        const p = pendingAcks.get(frame.clientId);
        if (p) {
          timers.clearTimeout(p.timer);
          pendingAcks.delete(frame.clientId);
          if (frame.err) p.reject({ code: (frame.err && frame.err.code) || 'failed' });
          else p.resolve(frame);
        }
      }
      onFrame(frame);
    };
    const gone = () => {
      if (ws !== sock) return;
      ws = null;
      timers.clearTimeout(deadTimer);
      deadTimer = null;
      failPending('socket_closed');
      setState('closed');
      if (!opened) {
        failures += 1;
        if (failures >= failuresBeforePolling) startPolling();
      }
      scheduleRetry();
    };
    sock.onclose = gone;
    sock.onerror = () => {
      // close follows; some browsers only fire error for a refused upgrade
      if (!opened && ws === sock) gone();
    };
  }

  return {
    state: () => state,
    failures: () => failures,
    polling: () => pollTimer !== null,
    start() {
      stopped = false;
      connect();
    },
    // Back in the foreground or online again: do not wait out the backoff.
    reconnectNow() {
      if (stopped || state !== 'closed') return;
      timers.clearTimeout(retryTimer);
      retryTimer = null;
      connect();
    },
    send(frame) {
      if (state !== 'open' || !ws) return false;
      ws.send(typeof frame === 'string' ? frame : JSON.stringify(frame));
      return true;
    },
    // Sends a frame that carries a clientId and resolves with its ack frame.
    sendForAck(frame, timeoutMs = 8000) {
      return new Promise((resolve, reject) => {
        if (state !== 'open' || !ws) {
          reject({ network: true, code: 'socket_closed' });
          return;
        }
        const timer = timers.setTimeout(() => {
          pendingAcks.delete(frame.clientId);
          reject({ network: true, code: 'ack_timeout' });
        }, timeoutMs);
        pendingAcks.set(frame.clientId, { resolve, reject, timer });
        ws.send(JSON.stringify(frame));
      });
    },
    close() {
      stopped = true;
      timers.clearTimeout(retryTimer);
      timers.clearTimeout(deadTimer);
      retryTimer = null;
      deadTimer = null;
      stopPolling();
      failPending('closed');
      const sock = ws;
      ws = null;
      if (sock) {
        sock.onopen = sock.onmessage = sock.onclose = sock.onerror = null;
        try {
          sock.close();
        } catch {
          /* already closed */
        }
      }
      state = 'closed';
    },
  };
}
