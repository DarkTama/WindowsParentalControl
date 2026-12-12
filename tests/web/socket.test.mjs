import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createSocket, backoffDelay } from '../../server/internal/chat/ui/assets/js/socket.js';

function fakeTimers() {
  let now = 0;
  let nextId = 1;
  const live = new Map();
  return {
    live,
    setTimeout(fn, ms) { const id = nextId++; live.set(id, { fn, at: now + ms, every: 0 }); return id; },
    clearTimeout(id) { live.delete(id); },
    setInterval(fn, ms) { const id = nextId++; live.set(id, { fn, at: now + ms, every: ms }); return id; },
    clearInterval(id) { live.delete(id); },
    advance(ms) {
      const end = now + ms;
      for (;;) {
        let best = null;
        for (const [id, t] of live) if (t.at <= end && (!best || t.at < best[1].at)) best = [id, t];
        if (!best) break;
        const [id, t] = best;
        now = t.at;
        if (t.every) t.at += t.every; else live.delete(id);
        t.fn();
      }
      now = end;
    },
  };
}
class FakeWS {
  static all = [];
  constructor(url) { this.url = url; this.sent = []; FakeWS.all.push(this); }
  send(d) { this.sent.push(d); }
  close() { this.onclose && this.onclose(); }
  open() { this.onopen && this.onopen(); }
  recv(o) { this.onmessage && this.onmessage({ data: JSON.stringify(o) }); }
  fail() { this.onerror && this.onerror(); }
}
const mk = (extra = {}) => {
  FakeWS.all = [];
  const timers = fakeTimers();
  const log = { polls: 0, frames: [], states: [] };
  const sock = createSocket({ url: 'wss://x/ws/chat', WebSocketCtor: FakeWS, timers, random: () => 0, onPoll: () => log.polls++, onFrame: (f) => log.frames.push(f), onState: (s) => log.states.push(s), ...extra });
  return { sock, timers, log };
};

test('backoff doubles from 1 s to a 30 s cap, jitter only shortens', () => {
  const seq = [1, 2, 3, 4, 5, 6, 7].map((n) => backoffDelay(n, { random: () => 0 }));
  assert.deepEqual(seq, [1000, 2000, 4000, 8000, 16000, 30000, 30000]);
  const j = backoffDelay(3, { random: () => 1 });
  assert.ok(j < 4000 && j >= 3200);
});

test('reconnects with the backoff sequence and resets after an open', () => {
  const { sock, timers } = mk();
  sock.start();
  FakeWS.all[0].fail(); // 1st failure -> 1 s
  timers.advance(999);
  assert.equal(FakeWS.all.length, 1);
  timers.advance(1);
  assert.equal(FakeWS.all.length, 2);
  FakeWS.all[1].fail(); // 2nd -> 2 s
  timers.advance(2000);
  assert.equal(FakeWS.all.length, 3);
  FakeWS.all[2].open();
  assert.equal(sock.failures(), 0);
  FakeWS.all[2].close(); // dropped after open -> back to 1 s
  timers.advance(1000);
  assert.equal(FakeWS.all.length, 4);
  sock.close();
});

test('polling fallback starts after 3 failed upgrades and stops on open', () => {
  const { sock, timers, log } = mk();
  sock.start();
  FakeWS.all[0].fail(); timers.advance(1000);
  FakeWS.all[1].fail(); timers.advance(2000);
  assert.equal(sock.polling(), false);
  FakeWS.all[2].fail();
  assert.equal(sock.polling(), true);
  assert.equal(log.polls, 1);
  timers.advance(10_000);
  assert.equal(log.polls, 2);
  timers.advance(4000);
  FakeWS.all[3].open();
  assert.equal(sock.polling(), false);
  const before = log.polls;
  timers.advance(60_000 - 1);
  assert.equal(log.polls, before);
  sock.close();
});

test('answers ping, passes unknown frames on, resolves acks', async () => {
  const { sock, log } = mk();
  sock.start();
  const ws = FakeWS.all[0];
  ws.open();
  ws.recv({ t: 'ping' });
  assert.equal(ws.sent[0], '{"t":"pong"}');
  ws.recv({ t: 'snapshot', children: [] });
  assert.equal(log.frames[0].t, 'snapshot');
  const p = sock.sendForAck({ t: 'send', clientId: 'abcdefgh1', conv: 1 });
  ws.recv({ t: 'ack', clientId: 'abcdefgh1', id: 5 });
  assert.equal((await p).id, 5);
  const q = sock.sendForAck({ t: 'send', clientId: 'abcdefgh2', conv: 1 });
  ws.recv({ t: 'ack', clientId: 'abcdefgh2', err: { code: 'forbidden' } });
  await assert.rejects(q, (e) => e.code === 'forbidden');
  sock.close();
});

test('silence for 60 s closes and reconnects', () => {
  const { sock, timers } = mk();
  sock.start();
  FakeWS.all[0].open();
  timers.advance(59_000);
  assert.equal(FakeWS.all.length, 1);
  timers.advance(1000);
  timers.advance(1000);
  assert.equal(FakeWS.all.length, 2);
  sock.close();
});

test('no timers left after close()', async () => {
  const { sock, timers } = mk();
  sock.start();
  FakeWS.all[0].fail(); timers.advance(1000);
  FakeWS.all[1].fail(); timers.advance(2000);
  FakeWS.all[2].fail(); // polling on, retry pending
  FakeWS.all[2].onclose = FakeWS.all[2].onclose;
  timers.advance(4000);
  FakeWS.all[3].open();
  const p = sock.sendForAck({ t: 'send', clientId: 'abcdefgh3' }).catch((e) => e);
  sock.close();
  assert.equal(timers.live.size, 0);
  assert.equal((await p).network, true);
  const n = FakeWS.all.length;
  timers.advance(120_000);
  assert.equal(FakeWS.all.length, n);
});
