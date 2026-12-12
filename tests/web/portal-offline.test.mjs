// Run: node tests/web/portal-offline.test.mjs
import { readFile } from 'node:fs/promises';
import assert from 'node:assert/strict';

const source = await readFile(new URL('../../src/ParentalControl.Service/wwwroot/js/request-mode.js', import.meta.url), 'utf8');
const { portalMode } = await import('data:text/javascript,' + encodeURIComponent(source));

const kids = ['Kakak', 'Adik'];
assert.equal(portalMode({ availableUsers: kids }), 'unidentified', 'no viaVps, no username');
assert.equal(portalMode({ username: '', availableUsers: kids, viaVps: false }), 'unidentified');
assert.equal(portalMode({ username: 'Kakak', viaVps: false }), 'local');
assert.equal(portalMode({ username: 'Kakak', viaVps: true }), 'linked');
assert.equal(portalMode({ viaVps: true, pcOffline: true }), 'offline', 'pcOffline wins over viaVps');
assert.equal(portalMode({ pcOffline: true }), 'offline');
assert.equal(portalMode({}), 'unidentified', 'missing fields');
assert.equal(portalMode({ pcOffline: 'yes', viaVps: 1 }), 'unidentified', 'only true counts');
assert.equal(portalMode(null), 'unlinked');
assert.equal(portalMode(undefined), 'unlinked');
console.log('portal-offline: ALL ASSERTIONS PASSED');

const { elsewhereFor } = await import('data:text/javascript,' + encodeURIComponent(source));
assert.equal(elsewhereFor(401, { code: 'unlinked' }), '/v/unlinked.html');
assert.equal(elsewhereFor(403, { code: 'admin_not_child' }), '/admin');
assert.equal(elsewhereFor(401, { code: 'other' }), null);
assert.equal(elsewhereFor(500, { code: 'unlinked' }), null, 'status must match too');
assert.equal(elsewhereFor(401, null), null);
assert.equal(elsewhereFor(403, 'admin_not_child'), null);
