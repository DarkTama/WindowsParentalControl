// Run: node tests/web/portal-mode.test.mjs
import { readFile } from 'node:fs/promises';
import assert from 'node:assert/strict';
import test from 'node:test';

const modeSrc = await readFile(new URL('../../src/ParentalControl.Service/wwwroot/js/request-mode.js', import.meta.url), 'utf8');
const { portalMode } = await import('data:text/javascript,' + encodeURIComponent(modeSrc));

test('portalMode removes lan-picker and returns unidentified when no identity', () => {
  assert.notEqual(portalMode({ availableUsers: ['Kakak', 'Adik'] }), 'lan-picker');
  assert.equal(portalMode({ availableUsers: ['Kakak', 'Adik'] }), 'unidentified');
  assert.equal(portalMode({ username: null, availableUsers: [] }), 'unidentified');
  assert.equal(portalMode({}), 'unidentified');
  assert.equal(portalMode({ username: 'Kakak', viaVps: true }), 'linked');
  assert.equal(portalMode({ username: 'Kakak', viaVps: false }), 'local');
  assert.equal(portalMode({ pcOffline: true }), 'offline');
  assert.equal(portalMode(null), 'unlinked');
});

test('request.js has no pc.me and no mePicker', async () => {
  const reqSrc = await readFile(new URL('../../src/ParentalControl.Service/wwwroot/js/request.js', import.meta.url), 'utf8');
  assert.equal(reqSrc.includes('pc.me'), false, 'request.js must not reference pc.me');
  assert.equal(reqSrc.includes('readMe'), false, 'request.js must not import readMe');
  assert.equal(reqSrc.includes('writeMe'), false, 'request.js must not import writeMe');
});

test('wwwroot i18n id/en parity and Task 14 keys', async () => {
  const idJson = JSON.parse(await readFile(new URL('../../src/ParentalControl.Service/wwwroot/i18n/id.json', import.meta.url), 'utf8'));
  const enJson = JSON.parse(await readFile(new URL('../../src/ParentalControl.Service/wwwroot/i18n/en.json', import.meta.url), 'utf8'));
  assert.deepEqual(Object.keys(idJson).sort(), Object.keys(enJson).sort(), 'id.json and en.json keys must match');
  for (const prefix of ['admin.settings.link.', 'admin.nav.chat', 'request.unidentified.', 'admin.settings.vps_alert.', 'admin.home.vps_outage']) {
    assert.ok(Object.keys(idJson).some(k => k.startsWith(prefix)), `Missing i18n key prefix: ${prefix}`);
  }
});
