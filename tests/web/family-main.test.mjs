import { test } from 'node:test';
import assert from 'node:assert/strict';
import { init, payloadOf } from '../../server/internal/family/ui/assets/js/main.js';

test('payloadOf reads objects, JSON strings and junk', () => {
  assert.deepEqual(payloadOf({ payload: { a: 1 } }), { a: 1 });
  assert.deepEqual(payloadOf({ payload: '{"b":2}' }), { b: 2 });
  assert.deepEqual(payloadOf({ payload: 'nope' }), {});
  assert.deepEqual(payloadOf({}), {});
  assert.deepEqual(payloadOf(null), {});
});

test('init plugs the family layer into every chat hook', async () => {
  const got = { kinds: [], frames: [], routes: [], headers: 0, settings: 0 };
  const registry = {
    registerKindRenderer: (k) => got.kinds.push(k),
    registerFrameHook: (f) => got.frames.push(f),
    registerRoute: (r) => got.routes.push(r),
    registerHeaderAction: () => got.headers++,
    registerSettingsSection: () => got.settings++,
  };
  await init({ registry, me: () => ({ role: 'child' }), meta: () => ({ pcOnline: true }) });
  assert.deepEqual(got.kinds.sort(), ['card', 'system']);
  assert.deepEqual(got.frames.sort(), ['ready', 'snapshot']);
  assert.deepEqual(got.routes.sort(), ['ask', 'fam']);
  assert.equal(got.headers, 1);
  assert.equal(got.settings, 1);
});
