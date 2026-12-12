// Run: node --test tests/web/qr.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { qrMatrix, qrSvg } from '../../server/internal/family/ui/assets/js/qr.js';

const require = createRequire(import.meta.url);
const jsQR = require('../../server/internal/web/assets/js/jsQR.min.js');

// Draws the matrix like a screen would (4 module quiet zone, 6 px per module) as RGBA.
function toImage(rows, scale = 6, margin = 4) {
  const size = (rows.length + margin * 2) * scale;
  const data = new Uint8ClampedArray(size * size * 4).fill(255);
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      const r = Math.floor(y / scale) - margin;
      const c = Math.floor(x / scale) - margin;
      if (r >= 0 && c >= 0 && r < rows.length && c < rows.length && rows[r][c]) {
        const i = (y * size + x) * 4;
        data[i] = data[i + 1] = data[i + 2] = 0;
      }
    }
  }
  return { data, size };
}

test('known sizes: version 1 is 21 modules, a long link grows to version 4 (33)', () => {
  assert.equal(qrMatrix('hello').length, 21);
  const url = 'https://pc.example.com/link#' + 'x'.repeat(30);
  assert.equal(qrMatrix(url).length, 33);
});

test('the three finder patterns sit in the corners', () => {
  const m = qrMatrix('hello');
  const n = m.length;
  const finder = (r0, c0) => {
    for (let r = 0; r < 7; r++) {
      for (let c = 0; c < 7; c++) {
        const ring = r === 0 || r === 6 || c === 0 || c === 6;
        const core = r >= 2 && r <= 4 && c >= 2 && c <= 4;
        assert.equal(m[r0 + r][c0 + c], ring || core, `finder at ${r0},${c0} cell ${r},${c}`);
      }
    }
  };
  finder(0, 0);
  finder(0, n - 7);
  finder(n - 7, 0);
});

test('a link round-trips through the jsQR decoder the repo already ships', () => {
  const link = 'https://pc.example.com/l/AbCdEf0123456789?c=482913';
  const { data, size } = toImage(qrMatrix(link));
  const hit = jsQR(data, size, size);
  assert.ok(hit, 'decoded');
  assert.equal(hit.data, link);
});

test('qrSvg builds elements with DOM calls only and carries the label', () => {
  const made = [];
  const node = (tag) => {
    const n = { tag, attrs: {}, kids: [], setAttribute(k, v) { this.attrs[k] = v; }, append(...k) { this.kids.push(...k); } };
    made.push(n);
    return n;
  };
  const doc = { createElementNS: (ns, tag) => { assert.equal(ns, 'http://www.w3.org/2000/svg'); return node(tag); } };
  const svg = qrSvg('hello', { label: 'QR', doc });
  assert.equal(svg.tag, 'svg');
  assert.equal(svg.attrs['aria-label'], 'QR');
  assert.equal(svg.attrs.viewBox, '0 0 29 29'); // 21 + 2 * 4
  const path = svg.kids.find((k) => k.tag === 'path');
  assert.match(path.attrs.d, /^M\d+ \d+h1v1h-1z/);
});
