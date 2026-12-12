import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, resolve } from 'node:path';
import {
  POLL_MS, viewFor, createStatusPoller, formatScanTime,
} from '../../server/internal/web/assets/js/linkstatus.js';

const here = dirname(fileURLToPath(import.meta.url));
const web = resolve(here, '../../server/internal/web');

// A fake world: a queue of replies, a visible flag, a timer list the test fires by hand.
function world(replies, { hidden = false } = {}) {
  const w = {
    hidden, replies: [...replies], asked: 0, views: [], navigated: [], timers: new Map(), nextId: 1,
  };
  w.poller = createStatusPoller({
    fetchStatus: async () => {
      w.asked += 1;
      const r = w.replies.length > 1 ? w.replies.shift() : w.replies[0];
      if (r instanceof Error) throw r;
      return r;
    },
    render: (v) => w.views.push(v),
    navigate: (p) => w.navigated.push(p),
    isHidden: () => w.hidden,
    setTimer: (fn, ms) => { const id = w.nextId++; w.timers.set(id, { fn, ms }); return id; },
    clearTimer: (id) => { w.timers.delete(id); },
  });
  w.fire = async () => {
    const [id, t] = [...w.timers.entries()][0];
    w.timers.delete(id);
    t.fn();
    await new Promise((r) => setImmediate(r));
  };
  w.settle = () => new Promise((r) => setImmediate(r));
  return w;
}

test('viewFor maps every server status to a screen', () => {
  const p = viewFor({ status: 'pending', childName: 'Ayu', createdAt: 1797069600 });
  assert.deepEqual([p.mode, p.titleKey, p.poll, p.retry, p.childName, p.createdAt],
    ['status', 'link.status.pending', true, false, 'Ayu', 1797069600]);
  const d = viewFor({ status: 'declined', childName: 'Ayu', reason: '  Bukan HP kamu ' });
  assert.deepEqual([d.mode, d.titleKey, d.poll, d.retry, d.reason], ['status', 'link.status.declined', false, true, 'Bukan HP kamu']);
  assert.equal(viewFor({ status: 'declined' }).reason, '');
  assert.deepEqual([viewFor({ status: 'expired' }).titleKey, viewFor({ status: 'expired' }).retry], ['link.status.expired', true]);
  assert.deepEqual([viewFor({ status: 'superseded' }).titleKey, viewFor({ status: 'superseded' }).retry], ['link.status.superseded', true]);
  assert.equal(viewFor({ status: 'active' }).mode, 'home');
  for (const odd of [{ status: 'unlinked' }, { status: 'wat' }, {}, null, undefined]) {
    assert.equal(viewFor(odd).mode, 'scanner');
  }
});

test('only a declined request carries a reason', () => {
  assert.equal(viewFor({ status: 'expired', reason: 'x' }).reason, '');
  assert.equal(viewFor({ status: 'pending', reason: 'x' }).reason, '');
});

test('pending keeps asking every 5 seconds', async () => {
  const w = world([{ status: 'pending', childName: 'Ayu', createdAt: 5 }]);
  w.poller.start();
  await w.settle();
  assert.equal(w.asked, 1);
  assert.equal(w.views.at(-1).titleKey, 'link.status.pending');
  assert.equal(w.timers.size, 1);
  assert.equal([...w.timers.values()][0].ms, POLL_MS);
  assert.equal(POLL_MS, 5000);
  await w.fire();
  await w.fire();
  assert.equal(w.asked, 3);
  assert.equal(w.timers.size, 1, 'one timer at a time');
  assert.deepEqual(w.navigated, []);
});

test('start with a reply already in hand does not ask again, but still schedules the next ask', async () => {
  const w = world([{ status: 'pending' }]);
  w.poller.start({ status: 'pending', childName: 'Ayu' });
  assert.equal(w.asked, 0);
  assert.equal(w.views.length, 1);
  assert.equal(w.timers.size, 1);
});

test('approved goes to / once and stops asking', async () => {
  const w = world([{ status: 'pending' }, { status: 'active' }]);
  w.poller.start();
  await w.settle();
  await w.fire();
  assert.deepEqual(w.navigated, ['/']);
  assert.equal(w.timers.size, 0);
  w.poller.visibility();
  await w.settle();
  assert.equal(w.asked, 2, 'no more asking after navigating');
  assert.deepEqual(w.navigated, ['/']);
});

test('declined shows the reason and a retry, and stops asking', async () => {
  const w = world([{ status: 'pending' }, { status: 'declined', reason: 'Bukan HP kamu', childName: 'Ayu' }]);
  w.poller.start();
  await w.settle();
  await w.fire();
  const v = w.views.at(-1);
  assert.deepEqual([v.titleKey, v.reason, v.retry, v.poll], ['link.status.declined', 'Bukan HP kamu', true, false]);
  assert.equal(w.timers.size, 0);
});

test('expired and superseded show retry and stop asking', async () => {
  for (const [status, key] of [['expired', 'link.status.expired'], ['superseded', 'link.status.superseded']]) {
    const w = world([{ status }]);
    w.poller.start();
    await w.settle();
    const v = w.views.at(-1);
    assert.deepEqual([v.titleKey, v.retry], [key, true]);
    assert.equal(w.timers.size, 0);
    assert.equal(w.asked, 1);
  }
});

test('a request that is gone (unlinked) gives the scanner back', async () => {
  const w = world([{ status: 'unlinked' }]);
  w.poller.start();
  await w.settle();
  assert.equal(w.views.at(-1).mode, 'scanner');
  assert.equal(w.timers.size, 0);
});

test('hidden stops the timer; visible asks at once and resumes', async () => {
  const w = world([{ status: 'pending' }]);
  w.poller.start();
  await w.settle();
  assert.equal(w.timers.size, 1);
  w.hidden = true;
  w.poller.visibility();
  assert.equal(w.timers.size, 0, 'timer cleared while hidden');
  const before = w.asked;
  w.poller.visibility();
  await w.settle();
  assert.equal(w.asked, before, 'still hidden: no asking');
  w.hidden = false;
  w.poller.visibility();
  await w.settle();
  assert.equal(w.asked, before + 1, 'asks immediately when visible again');
  assert.equal(w.timers.size, 1, 'and keeps polling');
});

test('a timer that fires while hidden asks nothing and does not reschedule', async () => {
  const w = world([{ status: 'pending' }]);
  w.poller.start();
  await w.settle();
  w.hidden = true;
  const [id, t] = [...w.timers.entries()][0]; // a timer that was already due
  w.timers.delete(id);
  t.fn();
  await w.settle();
  assert.equal(w.asked, 1);
  assert.equal(w.timers.size, 0);
});

test('a failed ask keeps the last view and tries again later', async () => {
  const w = world([{ status: 'pending' }, new Error('offline'), { status: 'pending' }]);
  w.poller.start();
  await w.settle();
  await w.fire();
  assert.equal(w.views.length, 1, 'no new view from a failed ask');
  assert.equal(w.timers.size, 1, 'still scheduled');
  await w.fire();
  assert.equal(w.views.length, 2);
});

test('stop ends polling and a late reply is ignored', async () => {
  const w = world([{ status: 'pending' }]);
  w.poller.start();
  await w.settle();
  w.poller.stop();
  assert.equal(w.timers.size, 0);
  w.poller.visibility();
  await w.settle();
  assert.equal(w.asked, 1);
  // start again (a new request after "Coba lagi")
  w.poller.start();
  await w.settle();
  assert.equal(w.asked, 2);
  assert.equal(w.timers.size, 1);
});

test('formatScanTime gives a local date and time, or nothing', () => {
  assert.equal(formatScanTime(0, 'id'), '');
  assert.equal(formatScanTime('x', 'id'), '');
  const s = formatScanTime(1797069600, 'en');
  assert.match(s, /2026/);
  assert.match(s, /\d{1,2}:\d{2}/);
});

test('the status screen exists in the page and uses no word "orang tua"', () => {
  const html = readFileSync(resolve(web, 'unlinked.html'), 'utf8');
  for (const id of ['statusScreen', 'stTitle', 'stChild', 'stTime', 'stReason', 'retryBtn']) {
    assert.ok(html.includes(`id="${id}"`), id);
  }
  for (const lang of ['id', 'en']) {
    const m = JSON.parse(readFileSync(resolve(web, `assets/i18n/${lang}.json`), 'utf8'));
    const keys = Object.keys(m).filter((k) => k.startsWith('link.status.'));
    assert.ok(keys.length >= 9, lang);
    for (const k of keys) assert.ok(!/orang tua|parent/i.test(m[k]), `${lang} ${k}: ${m[k]}`);
    assert.equal(m['link.pending'], undefined, 'the old pending text is gone');
  }
});
