// The admin is called by name, never "orang tua" / "parent". Every user-facing string file must stay free of both,
// and a page a not-yet-trusted visitor can open must not carry the admin's real name ({admin}).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';

const read = (p) => fs.readFileSync(p, 'utf8');
const BAD = /orang\s*tua|\bparents?\b/i;
const strip = (s) => s.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');

const I18N_DIRS = [
  'server/internal/web/assets/i18n',
  'server/internal/chat/ui/assets/i18n',
  'server/internal/family/ui/assets/i18n',
  'src/ParentalControl.Service/wwwroot/i18n',
];
const jsonFiles = I18N_DIRS.flatMap((d) => fs.readdirSync(d).filter((f) => f.endsWith('.json')).map((f) => path.join(d, f)));

test('no user-facing i18n JSON value says "orang tua" or "parent"', () => {
  assert.ok(jsonFiles.length >= 8);
  for (const f of jsonFiles) {
    for (const [k, v] of Object.entries(JSON.parse(read(f)))) assert.ok(!BAD.test(v), `${f} ${k}: ${v}`);
  }
});

test('no VPS HTML page says "orang tua" or "parent"', () => {
  const pages = ['server/internal/web/unlinked.html', 'server/internal/web/link.html', 'server/internal/chat/ui/chat.html']
    .concat(fs.readdirSync('server/internal/web/pages').filter((f) => f.endsWith('.html')).map((f) => 'server/internal/web/pages/' + f));
  for (const f of pages) {
    if (!fs.existsSync(f)) continue;
    const text = read(f).replace(/<!--[\s\S]*?-->/g, '').replace(/<script[\s\S]*?<\/script>/gi, '');
    assert.ok(!BAD.test(text.replace(/data-i18n="[^"]*"/g, '')), `${f} names the admin as parent`);
  }
});

test('the WPF string files and the portal decline sheet do not say "orang tua" or "parent"', () => {
  for (const f of ['src/Shared/Strings.id.xaml', 'src/Shared/Strings.en.xaml']) {
    const texts = [...read(f).matchAll(/<s:String[^>]*>([^<]*)<\/s:String>/g)].map((m) => m[1]);
    assert.ok(texts.length > 50, f);
    for (const v of texts) assert.ok(!BAD.test(v), `${f}: ${v}`);
  }
  assert.ok(!BAD.test(strip(read('src/ParentalControl.Service/wwwroot/js/components/decline-sheet.js'))));
});

test('PopupText.cs string literals do not say "orang tua" or "parent"', () => {
  const code = read('src/ParentalControl.Core/Platform/PopupText.cs').replace(/\/\/\/.*$/gm, '').replace(/\/\/.*$/gm, '');
  const literals = [...code.matchAll(/\$?"[^"]*"/g)].map((m) => m[0]);
  assert.ok(literals.length > 20);
  for (const l of literals) assert.ok(!BAD.test(l), l);
});

test('pages a visitor can open before being trusted use the generic word, never {admin}', () => {
  for (const lang of ['id', 'en']) {
    const web = JSON.parse(read(`server/internal/web/assets/i18n/${lang}.json`));
    for (const [k, v] of Object.entries(web)) assert.ok(!v.includes('{admin}'), `web ${lang} ${k}`);
    const chat = JSON.parse(read(`server/internal/chat/ui/assets/i18n/${lang}.json`));
    assert.ok(!chat['chat.revoked.lead'].includes('{admin}'), 'the revoked page is for an untrusted phone');
  }
});

test('the chat core badge hook: a registered function labels a person, a throwing one is ignored', async () => {
  const reg = await import('../../server/internal/chat/ui/assets/js/registry.js');
  assert.equal(reg.nameBadge({ role: 'admin' }), null);
  reg.registerNameBadge(() => { throw new Error('boom'); });
  reg.registerNameBadge((p) => (p.role === 'admin' ? 'Admin' : null));
  assert.equal(reg.nameBadge({ role: 'admin', name: 'Eka' }), 'Admin');
  assert.equal(reg.nameBadge({ role: 'child' }), null);
  assert.equal(reg.nameBadge(undefined), null);
});

test('t() fills {admin} with the name, or the plain word before it is known', async () => {
  const fam = await import('../../server/internal/family/ui/assets/js/i18n.js');
  fam.setDict({ a: 'Kirim ke {admin}.' });
  assert.equal(fam.t('a'), 'Kirim ke admin.');
  fam.setVars({ admin: 'Eka' });
  assert.equal(fam.t('a'), 'Kirim ke Eka.');
});

test('the family settings payload carries a valid admin name only', async () => {
  const { famSettingsPayload } = await import('../../server/internal/family/ui/assets/js/asks.js');
  const base = { chatEnabled: true, minutes: '60', start: '08:00', end: '20:00' };
  assert.equal(famSettingsPayload({ ...base, adminName: '  Eka  ' }).body.adminName, 'Eka');
  assert.equal(famSettingsPayload({ ...base, adminName: '   ' }).key, 'fam.err.adminName');
  assert.equal(famSettingsPayload({ ...base, adminName: 'x'.repeat(41) }).key, 'fam.err.adminName');
  assert.equal(famSettingsPayload({ ...base, adminName: 'a\u0007b' }).key, 'fam.err.adminName');
  assert.ok(!('adminName' in famSettingsPayload(base).body));
});
