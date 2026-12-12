// Pure fetch decisions for the service worker. No browser globals here, so the
// node test drives every branch with plain objects.
//
// decide(request, { origin, precache }) returns one of:
//   'cache'            the exact precached shell URL: answer from the cache
//   'offline-fallback' a same-origin app navigation: network, and the offline
//                      page if the network fails
//   'network'          everything else: network only, never stored
//
// `request` needs { method, url, mode, headers } where headers has get(name).

// The chat shell and the family layer are both precached.
const SHELL_PREFIXES = ['/v/assets/chat/', '/v/assets/fam/'];

// Paths that must never be served from cache, whatever their method.
const NETWORK_ONLY_PREFIXES = ['/api/', '/auth/', '/ws/', '/admin', '/v/'];

export function decide(request, { origin, precache = [] }) {
  const url = new URL(request.url, origin);

  if (request.method !== 'GET') return 'network';
  if (url.origin !== origin) return 'network';
  if (request.headers && request.headers.get && request.headers.get('authorization')) {
    return 'network';
  }

  const path = url.pathname;
  if (SHELL_PREFIXES.some((p) => path.startsWith(p))) {
    // Only exact precached shell files; anything else under the prefix is network.
    return url.search === '' && precache.includes(path) ? 'cache' : 'network';
  }

  if (NETWORK_ONLY_PREFIXES.some((p) => path === p || path.startsWith(p))) {
    return 'network';
  }

  return request.mode === 'navigate' ? 'offline-fallback' : 'network';
}

export const SHELL = Object.freeze({ prefix: SHELL_PREFIXES[0], prefixes: SHELL_PREFIXES });
