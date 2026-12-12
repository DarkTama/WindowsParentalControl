// Run: node --test tests/web/family-guards.test.mjs
// Guards for the family UI: both languages have every key the code uses, no innerHTML,
// no alert or confirm, no words the owner ruled out, no emoji in the strings.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFile, readdir } from 'node:fs/promises';

const root = new URL('../../server/internal/family/ui/assets/', import.meta.url);
const jsDir = new URL('js/', root);
const id = JSON.parse(await readFile(new URL('i18n/id.json', root), 'utf8'));
const en = JSON.parse(await readFile(new URL('i18n/en.json', root), 'utf8'));
const jsFiles = (await readdir(jsDir)).filter((f) => f.endsWith('.js'));
const sources = Object.fromEntries(await Promise.all(jsFiles.map(async (f) => [f, await readFile(new URL(f, jsDir), 'utf8')])));

test('id and en have the same keys', () => {
  assert.deepEqual(Object.keys(id).sort(), Object.keys(en).sort());
});

test('every literal key the family JS uses exists in both languages', () => {
  const missing = [];
  for (const [file, src] of Object.entries(sources)) {
    for (const m of src.matchAll(/'((?:fam|error)\.[A-Za-z0-9_.]*[A-Za-z0-9_])'/g)) {
      const key = m[1];
      if (!(key in id) || !(key in en)) missing.push(file + ': ' + key);
    }
  }
  assert.deepEqual(missing, []);
});

test('the dynamic key families have members in both languages', () => {
  const need = [
    'fam.ask.extra_time', 'fam.ask.schedule', 'fam.ask.day_off', 'fam.ask.turn',
    'fam.card.kind.extra_time', 'fam.card.kind.schedule', 'fam.card.kind.day_off', 'fam.card.kind.turn', 'fam.card.kind.link', 'fam.card.kind.unknown',
    'fam.dev.status.active', 'fam.dev.status.pending',
    'fam.kids.confirm.grant', 'fam.kids.confirm.take', 'fam.kids.confirm.lock',
    'fam.storage.level.ok', 'fam.storage.level.amber', 'fam.storage.level.red',
    'fam.state.queued', 'fam.state.pending', 'fam.state.approved', 'fam.state.partial', 'fam.state.declined',
    'fam.state.cancelled', 'fam.state.dropped', 'fam.state.expired', 'fam.state.unknown',
    'fam.time.m', 'fam.time.hm', 'fam.retention.months',
  ];
  for (const k of need) {
    assert.ok(k in id, 'id ' + k);
    assert.ok(k in en, 'en ' + k);
  }
});

test('every server error code the page maps has a message', async () => {
  const { ERROR_KEYS } = await import(new URL('js/asks.js', root));
  for (const k of ERROR_KEYS) {
    assert.ok(k in id, 'id ' + k);
    assert.ok(k in en, 'en ' + k);
  }
});

test('no innerHTML, outerHTML, insertAdjacentHTML, alert or confirm in the family JS', () => {
  for (const [file, src] of Object.entries(sources)) {
    assert.doesNotMatch(src, /innerHTML|outerHTML|insertAdjacentHTML/, file);
    assert.doesNotMatch(src, /\balert\(|\bconfirm\(/, file);
  }
});

test('no owner-ruled-out words in the strings', () => {
  for (const dict of [id, en]) {
    for (const [k, v] of Object.entries(dict)) {
      assert.doesNotMatch(v, /grace|bonus|extension/i, k);
    }
  }
});

test('no emoji in the strings or the UI code', () => {
  const emoji = /\p{Extended_Pictographic}/u;
  for (const dict of [id, en]) for (const [k, v] of Object.entries(dict)) assert.doesNotMatch(v, emoji, k);
  for (const [file, src] of Object.entries(sources)) assert.doesNotMatch(src, emoji, file);
});

test('the family UI does not name the product outside brand.js (the name comes from there)', () => {
  for (const dict of [id, en]) for (const v of Object.values(dict)) assert.doesNotMatch(v, /Keluarga/);
});
