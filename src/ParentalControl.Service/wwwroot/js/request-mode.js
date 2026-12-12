// Which way the child portal is running, from GET /api/request/state. Imports nothing.
//
// portalMode(state) -> 'offline' | 'linked' | 'local' | 'unidentified' | 'unlinked'
//   offline       the VPS says the PC is off (pcOffline); wins over everything.
//   linked        the page came through the VPS with a device cookie (viaVps): one child, no picker.
//   local         this PC's own browser, identified by the Windows session TCP owner.
//   unidentified  no identity (e.g. an unidentified LAN phone); shows how to link or open from PC.
//   unlinked      the state has no usable body at all (the VPS serves its own page for a phone with no cookie).
export function portalMode(state) {
  if (!state || typeof state !== 'object') return 'unlinked';
  if (state.pcOffline === true) return 'offline';
  if (state.viaVps === true) return 'linked';
  if (!state.username) return 'unidentified';
  return 'local';
}

// elsewhereFor(status, body) -> where the page must go instead of showing an error, or null.
//   401 { code: 'unlinked' }       the VPS does not know this phone: go and link it.
//   403 { code: 'admin_not_child' } an admin session on the child portal: the dashboard is the right place.
export function elsewhereFor(status, body) {
  const code = body && typeof body === 'object' ? body.code : null;
  if (status === 401 && code === 'unlinked') return '/v/unlinked.html';
  if (status === 403 && code === 'admin_not_child') return '/admin';
  return null;
}
