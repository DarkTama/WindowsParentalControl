import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createApi, ApiError, isTransient, codeOf } from '../../server/internal/chat/ui/assets/js/api.js';

const res = (status, body, headers = {}) => ({ ok: status >= 200 && status < 300, status, headers: { get: (k) => headers[k] ?? null }, json: async () => body });

test('chat routes answer {code}, image routes answer {error}: both become code', async () => {
  assert.equal(codeOf({ code: 'forbidden' }, 403), 'forbidden');
  assert.equal(codeOf({ error: 'bad_image' }, 422), 'bad_image');
  assert.equal(codeOf(null, 502), 'http_502');
  const api = createApi({ fetchFn: async () => res(422, { error: 'bad_image' }) });
  await assert.rejects(api.request('POST', '/api/chat/images', { body: {} }), (e) => e instanceof ApiError && e.code === 'bad_image' && e.status === 422);
});

test('423 pin_required and 401 device_revoked call their hooks', async () => {
  const seen = [];
  const hooks = { onPinRequired: () => seen.push('pin'), onRevoked: () => seen.push('revoked'), onUnauthorized: () => seen.push('401') };
  await assert.rejects(createApi({ fetchFn: async () => res(423, { error: 'pin_required' }), hooks }).get('/api/chat/img/x'));
  await assert.rejects(createApi({ fetchFn: async () => res(401, { code: 'device_revoked' }), hooks }).get('/api/chat/me'));
  await assert.rejects(createApi({ fetchFn: async () => res(401, { code: 'unauthorized' }), hooks }).get('/api/chat/me'));
  assert.deepEqual(seen, ['pin', 'revoked', '401', '401']);
});

test('a dead network is a transient error; 429 and 5xx too; 403 is not', async () => {
  const net = createApi({ fetchFn: async () => { throw new TypeError('x'); } });
  await assert.rejects(net.get('/x'), (e) => e.network === true && isTransient(e));
  assert.ok(isTransient(new ApiError({ status: 429 })));
  assert.ok(isTransient(new ApiError({ status: 503 })));
  assert.ok(!isTransient(new ApiError({ status: 403, code: 'forbidden' })));
});

test('query strings skip empty values and the body is JSON', async () => {
  let seen;
  const api = createApi({ fetchFn: async (url, init) => { seen = { url, init }; return res(200, { ok: 1 }); } });
  await api.msgs(7, { after: 12 });
  assert.equal(seen.url, '/api/chat/msgs?conv=7&after=12');
  await api.sendMsg({ conv: 7, clientId: 'abcdefgh', kind: 'text', body: 'hi' });
  assert.equal(seen.init.method, 'POST');
  assert.equal(seen.init.headers['Content-Type'], 'application/json');
  assert.deepEqual(JSON.parse(seen.init.body).conv, 7);
});
