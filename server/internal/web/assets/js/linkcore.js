// Pure helpers for the phone link pages. No imports and no DOM, so node tests can load it.

// A link token is 20 random bytes in base32: 32 characters.
const TOKEN_RE = /^[A-Za-z2-7]{32}$/;

// parseLinkText takes the text a QR code decoded to and returns the link token,
// or null when it is anything else. Only <origin>/link#<token> is accepted: the
// same origin as this page, the exact path, no credentials, no extra query.
export function parseLinkText(text, origin) {
  if (typeof text !== 'string' || text.length > 512) return null;
  let url;
  try { url = new URL(text.trim()); } catch (e) { return null; }
  if (url.origin !== origin || url.origin === 'null') return null;
  if (url.pathname !== '/link' || url.search !== '' || url.username || url.password) return null;
  const token = url.hash.replace(/^#/, '');
  return TOKEN_RE.test(token) ? token.toUpperCase() : null;
}

// codeDigits returns the six digits of what a person typed ("123 456"), or '' when it is not exactly six.
export function codeDigits(text) {
  const d = String(text ?? '').replace(/[\s-]/g, '');
  return /^[0-9]{6}$/.test(d) ? d : '';
}

// formatCode groups six digits as "123 456".
export function formatCode(code) {
  const d = codeDigits(code);
  return d ? d.slice(0, 3) + ' ' + d.slice(3) : String(code ?? '');
}
