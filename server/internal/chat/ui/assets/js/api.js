// REST client. Cookies carry the identity; the browser adds Origin on
// same-origin writes, which is the server's CSRF check, so there is no token.
//
// Errors are ApiError { status, code, network, retryAfter }. Chat routes answer
// { code }, the image routes answer { error }: both are read into `code`.

export class ApiError extends Error {
  constructor({ status = 0, code = 'network', network = false, retryAfter = 0, data = null } = {}) {
    super(code);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.network = network;
    this.retryAfter = retryAfter;
    this.data = data; // the error body, for fields such as lockedUntil and attemptsLeft
  }
}

// A refusal that retrying later can fix: the outbox holds the line instead of failing the item.
export function isTransient(err) {
  return Boolean(err && (err.network || err.status === 429 || err.status === 408 || err.status >= 500));
}

export function codeOf(body, status) {
  if (body && typeof body === 'object') {
    if (typeof body.code === 'string' && body.code) return body.code;
    if (typeof body.error === 'string' && body.error) return body.error;
  }
  return 'http_' + status;
}

// hooks: { onRevoked(), onUnauthorized(), onPinRequired(), onChatDisabled() }
export function createApi({ fetchFn, hooks = {} } = {}) {
  const doFetch = fetchFn || ((...a) => globalThis.fetch(...a));

  async function request(method, path, { query, body, form, signal } = {}) {
    let url = path;
    if (query) {
      const q = new URLSearchParams();
      for (const [k, v] of Object.entries(query)) if (v !== undefined && v !== null && v !== '') q.set(k, String(v));
      const s = q.toString();
      if (s) url += (path.includes('?') ? '&' : '?') + s;
    }
    const init = { method, credentials: 'same-origin', signal, headers: {} };
    if (form) init.body = form;
    else if (body !== undefined) {
      init.headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(body);
    }
    let res;
    try {
      res = await doFetch(url, init);
    } catch {
      throw new ApiError({ network: true });
    }
    let data = null;
    if (res.status !== 204) {
      try {
        data = await res.json();
      } catch {
        data = null;
      }
    }
    if (res.ok) return data;
    const code = codeOf(data, res.status);
    const retryAfter = Number(res.headers && res.headers.get && res.headers.get('Retry-After')) || 0;
    const err = new ApiError({ status: res.status, code, retryAfter, data });
    if (res.status === 401) {
      if (code === 'device_revoked' && hooks.onRevoked) hooks.onRevoked(err);
      if (hooks.onUnauthorized) hooks.onUnauthorized(err);
    } else if (res.status === 403 && code === 'chat_disabled') {
      if (hooks.onChatDisabled) hooks.onChatDisabled(err);
    } else if (res.status === 423 && code === 'pin_required' && hooks.onPinRequired) {
      hooks.onPinRequired(err);
    }
    throw err;
  }

  return {
    request,
    get: (path, opts) => request('GET', path, opts),
    post: (path, body, opts) => request('POST', path, { ...opts, body }),
    del: (path, body, opts) => request('DELETE', path, { ...opts, body }),

    me: () => request('GET', '/api/chat/me'),
    msgs: (conv, { before, after, limit } = {}) => request('GET', '/api/chat/msgs', { query: { conv, before, after, limit } }),
    sendMsg: (m) => request('POST', '/api/chat/msgs', { body: m }),
    read: (conv, upTo) => request('POST', '/api/chat/read', { body: { conv, upTo } }),
    deleteMsg: (msgId) => request('POST', '/api/chat/delete', { body: { msgId } }),
    uploadImage(conv, clientId, file, thumb) {
      const form = new FormData();
      form.append('conv', String(conv));
      form.append('clientId', clientId);
      form.append('file', file, 'image');
      if (thumb) form.append('thumb', thumb, 'thumb');
      return request('POST', '/api/chat/images', { form });
    },
    pushKey: () => request('GET', '/api/chat/push/key'),
    pushSubscribe: (sub) => request('POST', '/api/chat/push/subscribe', { body: sub }),
    pushUnsubscribe: (endpoint) => request('DELETE', '/api/chat/push/subscribe', { body: { endpoint } }),
    pushPrefs: (hidePreview) => request('POST', '/api/chat/push/prefs', { body: { hidePreview } }),
    pushTest: (endpoint, title, body) => request('POST', '/api/chat/push/test', { body: { endpoint, title, body } }),
    pinUnlock: (pin) => request('POST', '/api/chat/pin/unlock', { body: { pin } }),
  };
}

export function imageUrl(imageId, thumb) {
  return '/api/chat/img/' + encodeURIComponent(imageId) + (thumb ? '?t=1' : '');
}
