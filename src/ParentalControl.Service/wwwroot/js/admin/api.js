// Every admin request goes through here.

// api(path, { method?, body?, timeoutMs? }) -> parsed JSON (null for an empty body).
// body is JSON-encoded and implies POST. 401 returns to the login page and never resolves.
// Failures throw { status, serverMessage?, code?, args? }; status 0 is a network error or timeout.
// code is the server's error code, shown as the error.<code> text (see errorText in ui.js).
export async function api(path, { method, body, timeoutMs = 8000 } = {}) {
  const abort = new AbortController();
  const timer = setTimeout(() => abort.abort(), timeoutMs);
  let res;
  let text;
  try {
    res = await fetch(path, {
      method: method || (body === undefined ? 'GET' : 'POST'),
      headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: abort.signal
    });
    if (res.status === 401) {
      location.href = '/admin';
      return new Promise(() => {}); // The page is navigating away.
    }
    text = await res.text();
  } catch (e) {
    throw { status: 0 };
  } finally {
    clearTimeout(timer);
  }

  let data = null;
  let parsed = true;
  try {
    if (text) data = JSON.parse(text);
  } catch (e) {
    parsed = false;
  }
  if (!res.ok) throw { status: res.status, serverMessage: data?.error, code: data?.code, args: data?.args };
  if (!parsed) throw { status: 0 };
  return data;
}
