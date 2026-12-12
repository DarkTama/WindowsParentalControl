// Run: node --test tests/web/family-api.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { makeApi } from '../../server/internal/family/ui/assets/js/api.js';

function recorder(status = 200, body = {}) {
  const calls = [];
  const fetchImpl = async (url, init) => {
    calls.push({ url, init });
    return { status, json: async () => body };
  };
  return { calls, fetchImpl };
}

test('decide posts the card id in the path and the body as JSON', async () => {
  const r = recorder(200, { card: { state: 'approved' } });
  const api = makeApi(r.fetchImpl);
  const out = await api.decideCard(42, { action: 'approve' });
  assert.equal(out.ok, true);
  assert.equal(r.calls[0].url, '/api/fam/card/42/decide');
  assert.equal(r.calls[0].init.method, 'POST');
  assert.equal(r.calls[0].init.credentials, 'same-origin');
  assert.equal(r.calls[0].init.body, '{"action":"approve"}');
});

test('a refused call returns its code and status without throwing', async () => {
  const r = recorder(409, { code: 'already_resolved', state: 'declined' });
  const out = await makeApi(r.fetchImpl).decideCard(7, { action: 'approve' });
  assert.equal(out.ok, false);
  assert.equal(out.status, 409);
  assert.equal(out.body.code, 'already_resolved');
});

test('a network failure becomes a code, never an exception', async () => {
  const api = makeApi(async () => { throw new TypeError('offline'); });
  const out = await api.snapshot();
  assert.deepEqual(out, { ok: false, status: 0, body: { code: 'network' } });
});

test('a non-JSON answer keeps the status and an empty body', async () => {
  const api = makeApi(async () => ({ status: 502, json: async () => { throw new SyntaxError('x'); } }));
  const out = await api.snapshot();
  assert.equal(out.ok, false);
  assert.equal(out.body, null);
});

test('ask, actions and revoke use the documented routes and fields', async () => {
  const r = recorder(200, {});
  const api = makeApi(r.fetchImpl);
  await api.ask({ clientId: 'c'.repeat(32), kind: 'turn' });
  await api.actions({ childSid: 'S-1', action: 'grant', minutes: 15 });
  await api.revokeDevice('dev-1');
  assert.deepEqual(r.calls.map((c) => c.url), ['/api/fam/ask', '/api/fam/actions', '/api/vps/devices/revoke']);
  assert.equal(JSON.parse(r.calls[2].init.body).id, 'dev-1');
});

test('the retention preview sends the chosen months as a query value', async () => {
  const r = recorder(200, { messages: 1, images: 0 });
  await makeApi(r.fetchImpl).retentionPreview(6);
  assert.equal(r.calls[0].url, '/api/chat/admin/retention/preview?months=6');
  assert.equal(r.calls[0].init.method, 'GET');
  assert.equal(r.calls[0].init.body, undefined);
});

test('PIN calls send the person id and never a PIN in the URL', async () => {
  const r = recorder(200, { ok: true });
  const api = makeApi(r.fetchImpl);
  await api.pinSet(5, '123456');
  await api.pinClear(5);
  await api.pinResetLock(5);
  await api.pinUnlock('123456');
  for (const c of r.calls) assert.ok(!c.url.includes('123456'), c.url);
  assert.deepEqual(JSON.parse(r.calls[0].init.body), { personId: 5, pin: '123456' });
});

test('admin link creation sends the child sid only', async () => {
  const r = recorder(200, { url: 'https://x/link#A', code: '123456', expiresAt: 1 });
  const out = await makeApi(r.fetchImpl).adminCreateLink('S-9');
  assert.equal(r.calls[0].url, '/api/vps/link/admin-create');
  assert.deepEqual(JSON.parse(r.calls[0].init.body), { childSid: 'S-9' });
  assert.equal(out.body.code, '123456');
});

test('family settings go to /api/fam/settings, and the payload is checked first', async () => {
  const { famSettingsPayload } = await import('../../server/internal/family/ui/assets/js/asks.js');
  const r = recorder(200, { chatEnabled: true });
  const api = makeApi(r.fetchImpl);
  await api.famSettings();
  assert.equal(r.calls[0].url, '/api/fam/settings');
  assert.equal(r.calls[0].init.method, 'GET');
  const ok = famSettingsPayload({ chatEnabled: 1, minutes: '300', start: '08:00', end: '20:00' });
  assert.deepEqual(ok, { ok: true, body: { chatEnabled: true, dayoffTemplate: { minutes: 300, start: '08:00', end: '20:00' } } });
  await api.saveFamSettings(ok.body);
  assert.equal(r.calls[1].url, '/api/fam/settings');
  assert.equal(r.calls[1].init.method, 'POST');
  assert.equal(JSON.parse(r.calls[1].init.body).dayoffTemplate.minutes, 300);
  assert.equal(famSettingsPayload({ minutes: '0', start: '08:00', end: '20:00' }).key, 'fam.err.minutesRange');
  assert.equal(famSettingsPayload({ minutes: '60', start: '20:00', end: '08:00' }).key, 'fam.err.timeWindow');
});
