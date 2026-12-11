// Run: node tests/web/portal-offline.test.mjs
import { readFile } from 'node:fs/promises';
import assert from 'node:assert/strict';

const source = await readFile(new URL('../../src/ParentalControl.Service/wwwroot/js/request-mode.js', import.meta.url), 'utf8');
const { portalMode } = await import('data:text/javascript,' + encodeURIComponent(source));

const kids = ['Kakak', 'Adik'];
assert.equal(portalMode({ availableUsers: kids }), 'lan-picker', 'no viaVps, several children');
assert.equal(portalMode({ username: '', availableUsers: kids, viaVps: false }), 'lan-picker');
assert.equal(portalMode({ username: 'Kakak', viaVps: true }), 'linked');
assert.equal(portalMode({ viaVps: true, pcOffline: true }), 'offline', 'pcOffline wins over viaVps');
assert.equal(portalMode({ pcOffline: true }), 'offline');
assert.equal(portalMode({}), 'lan-picker', 'missing fields');
assert.equal(portalMode({ pcOffline: 'yes', viaVps: 1 }), 'lan-picker', 'only true counts');
assert.equal(portalMode(null), 'unlinked');
assert.equal(portalMode(undefined), 'unlinked');
console.log('portal-offline: ALL ASSERTIONS PASSED');
