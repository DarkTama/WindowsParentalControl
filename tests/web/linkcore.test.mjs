// Run: node tests/web/linkcore.test.mjs
import { readFile } from 'node:fs/promises';
import assert from 'node:assert/strict';

// linkcore.js imports nothing, so it loads through a data URL.
const source = await readFile(new URL('../../server/internal/web/assets/js/linkcore.js', import.meta.url), 'utf8');
const { parseLinkText, codeDigits, formatCode } = await import('data:text/javascript,' + encodeURIComponent(source));

const origin = 'https://pc.example.com';
const tok = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
assert.equal(parseLinkText(`${origin}/link#${tok}`, origin), tok);
assert.equal(parseLinkText(`  ${origin}/link#${tok.toLowerCase()}  `, origin), tok, 'lowercase and spaces are tolerated');

// Foreign origin, scheme, port, subdomain, userinfo tricks, then right origin with the wrong path or shape.
for (const bad of [
  `https://evil.example/link#${tok}`,
  `http://pc.example.com/link#${tok}`,
  `https://pc.example.com:8443/link#${tok}`,
  `https://pc.example.com.evil.example/link#${tok}`,
  `https://sub.pc.example.com/link#${tok}`,
  `https://pc.example.com@evil.example/link#${tok}`,
  `https://user:pw@pc.example.com/link#${tok}`,
  `https://evil.example/?u=${origin}/link#${tok}`,
  `${origin}/linkx#${tok}`, `${origin}/link/#${tok}`, `${origin}/admin#${tok}`, `${origin}/link?x=1#${tok}`,
  `${origin}/link`, `${origin}/link#`, `${origin}/link#short`, `${origin}/link#${tok}0`, `${origin}/link#${tok.slice(1)}1`,
  'WIFI:S:home;T:WPA;P:secret;;', 'hello', '', 'javascript:alert(1)', `${origin}/link#${tok}`.padEnd(600, 'x'),
]) assert.equal(parseLinkText(bad, origin), null, bad);
assert.equal(parseLinkText(null, origin), null);
assert.equal(parseLinkText(`${origin}/link#${tok}`, 'null'), null);

assert.equal(codeDigits('123456'), '123456');
assert.equal(codeDigits(' 123 456 '), '123456');
assert.equal(codeDigits('123-456'), '123456');
for (const bad of ['', '12345', '1234567', '12a456', null]) assert.equal(codeDigits(bad), '');
assert.equal(formatCode('123456'), '123 456');
assert.equal(formatCode('012345'), '012 345');
console.log('linkcore ok');
