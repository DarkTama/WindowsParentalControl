import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, resolve } from 'node:path';
import { BRAND } from '../../server/internal/chat/ui/assets/js/brand.js';

const here = dirname(fileURLToPath(import.meta.url));
const assets = resolve(here, '../../server/internal/chat/ui/assets');
const tokens = resolve(here, '../../server/internal/web/assets/css/tokens.css');
const SHELL_PREFIX = '/v/assets/chat/';

const manifest = JSON.parse(readFileSync(resolve(assets, 'manifest.webmanifest'), 'utf8'));

// width and height from the IHDR chunk of a PNG
function pngSize(path) {
  const b = readFileSync(path);
  assert.deepEqual([...b.subarray(0, 8)], [137, 80, 78, 71, 13, 10, 26, 10], `${path} is a PNG`);
  assert.equal(b.toString('ascii', 12, 16), 'IHDR');
  return { w: b.readUInt32BE(16), h: b.readUInt32BE(20) };
}

test('manifest parses and carries the app names and the start scope', () => {
  assert.equal(manifest.name, BRAND.fullName);
  assert.equal(manifest.short_name, BRAND.appName);
  assert.equal(manifest.start_url, '/');
  assert.equal(manifest.scope, '/');
  assert.equal(manifest.display, 'standalone');
  assert.equal(manifest.lang, 'id');
});

test('icons exist and are PNGs of the stated sizes', () => {
  assert.ok(manifest.icons.length >= 3);
  for (const icon of manifest.icons) {
    assert.ok(icon.src.startsWith(SHELL_PREFIX), `${icon.src} is under the shell prefix`);
    const path = resolve(assets, icon.src.slice(SHELL_PREFIX.length));
    const [w, h] = icon.sizes.split('x').map(Number);
    assert.deepEqual(pngSize(path), { w, h }, icon.src);
  }
});

test('there is a 192 and a 512 any icon and a 512 maskable icon', () => {
  const find = (sizes, purpose) => manifest.icons.find((i) => i.sizes === sizes && i.purpose === purpose);
  assert.ok(find('192x192', 'any'));
  assert.ok(find('512x512', 'any'));
  assert.ok(find('512x512', 'maskable'));
});

test('theme colour is a token in tokens.css and matches the brand constant', () => {
  const css = readFileSync(tokens, 'utf8').toLowerCase();
  assert.ok(css.includes(manifest.theme_color.toLowerCase()), 'theme_color is an Ink & Gold token');
  assert.equal(manifest.theme_color.toLowerCase(), BRAND.themeColor.toLowerCase());
  assert.equal(manifest.background_color.toLowerCase(), BRAND.themeColor.toLowerCase());
});
