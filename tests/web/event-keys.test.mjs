// Every EventType the service logs must have a label on the Beranda/Aktivitas,
// in both languages; an unknown kind is hidden on the Beranda.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const root = new URL('../../', import.meta.url);
const read = (p) => readFileSync(new URL(p, root), 'utf8');

test('every EventType has an admin.event.* label in id and en', () => {
  const enumSrc = read('src/ParentalControl.Core/Models/EventType.cs');
  const kinds = [...enumSrc.matchAll(/^\s*([A-Z_]+),?\s*$/gm)].map((m) => m[1].toLowerCase());
  assert.ok(kinds.length > 20, 'parsed the enum');
  const home = read('src/ParentalControl.Service/wwwroot/js/admin/tabs/home.js');
  const id = JSON.parse(read('src/ParentalControl.Service/wwwroot/i18n/id.json'));
  const en = JSON.parse(read('src/ParentalControl.Service/wwwroot/i18n/en.json'));
  for (const k of kinds) {
    const m = home.match(new RegExp(`\\b${k}: '(admin\\.event\\.[a-z_]+)'`));
    assert.ok(m, `EVENT_KEYS lacks ${k}`);
    assert.ok(id[m[1]] && en[m[1]], `missing strings for ${m[1]}`);
  }
});
