// The family API calls the page makes. fetchImpl is injected so node tests can check
// each method, URL and body without a server. Every call resolves to
// { ok, status, body } and never throws: a network failure is { ok: false, status: 0, body: { code: 'network' } }.

export function makeApi(fetchImpl = globalThis.fetch, base = '') {
  async function call(method, path, payload) {
    const init = { method, credentials: 'same-origin', headers: {} };
    if (payload !== undefined) {
      init.headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(payload);
    }
    let res;
    try {
      res = await fetchImpl(base + path, init);
    } catch (e) {
      return { ok: false, status: 0, body: { code: 'network' } };
    }
    let body = null;
    try {
      body = await res.json();
    } catch (e) {
      body = null;
    }
    return { ok: res.status >= 200 && res.status < 300, status: res.status, body };
  }

  const enc = encodeURIComponent;
  return {
    snapshot: () => call('GET', '/api/fam/snapshot'),
    requests: () => call('GET', '/api/fam/requests'),
    ask: (body) => call('POST', '/api/fam/ask', body),
    decideCard: (cardId, body) => call('POST', '/api/fam/card/' + enc(String(cardId)) + '/decide', body),
    actions: (body) => call('POST', '/api/fam/actions', body),

    devices: () => call('GET', '/api/vps/devices'),
    revokeDevice: (id) => call('POST', '/api/vps/devices/revoke', { id }),
    adminCreateLink: (childSid) => call('POST', '/api/vps/link/admin-create', { childSid }),

    famSettings: () => call('GET', '/api/fam/settings'),
    saveFamSettings: (body) => call('POST', '/api/fam/settings', body),

    chatSettings: () => call('GET', '/api/chat/admin/settings'),
    saveChatSettings: (body) => call('POST', '/api/chat/admin/settings', body),
    storage: () => call('GET', '/api/chat/admin/storage'),
    retentionPreview: (months) => call('GET', '/api/chat/admin/retention/preview?months=' + enc(String(months))),

    pinStatus: () => call('GET', '/api/chat/pin/status'),
    pinSet: (personId, pin) => call('POST', '/api/chat/pin/set', { personId, pin }),
    pinClear: (personId) => call('POST', '/api/chat/pin/clear', { personId }),
    pinResetLock: (personId) => call('POST', '/api/chat/pin/reset-lock', { personId }),
    pinUnlock: (pin) => call('POST', '/api/chat/pin/unlock', { pin }),
  };
}
