// Generates the PWA icons from the brand mark (icon.ico at the repo root).
//
//   node tests/web/tools/make-icons.mjs [path/to/icon.ico] [output/dir]
//
// The mark is recoloured to the Ink & Gold tokens: gold mark on the ink
// background, so the result does not depend on the source colours. Output:
// icon-192.png and icon-512.png (full-bleed, mark at 72%) and
// icon-maskable-512.png (mark inside the central 60%, leaving 20% padding on
// every side for platform masks). Only 32-bit DIB entries are read, which is
// what icon.ico contains; anything else stops the script with an error.
//
// Placeholder brand: the app name and colours live in
// server/internal/chat/ui/assets/js/brand.js and the manifest. Replacing the
// icon means replacing icon.ico and rerunning this script.

import { readFileSync, writeFileSync, mkdirSync } from 'node:fs';
import { deflateSync } from 'node:zlib';
import { fileURLToPath } from 'node:url';
import { dirname, join, resolve } from 'node:path';

const here = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(here, '../../..');
const sourcePath = resolve(process.argv[2] ?? join(repoRoot, 'icon.ico'));
const outDir = resolve(process.argv[3] ?? join(repoRoot, 'server/internal/chat/ui/assets/icons'));

const INK = [0x12, 0x14, 0x1f]; // --ink-950, the dark theme background
const GOLD = [0xd8, 0xb4, 0x6a]; // --gold-400, the accent
const MARK_SCALE_ANY = 0.72; // share of the icon the mark may fill (any)
const MARK_SCALE_MASKABLE = 0.6; // central 60%: 20% safe padding per side

// ---- read the largest 32-bit DIB entry of an .ico ----------------------------

function readIcoMark(buf) {
  const count = buf.readUInt16LE(4);
  if (buf.readUInt16LE(2) !== 1 || count < 1) throw new Error('not an icon file');
  let best = null;
  for (let i = 0; i < count; i++) {
    const o = 6 + i * 16;
    const w = buf[o] || 256;
    const size = buf.readUInt32LE(o + 8);
    const offset = buf.readUInt32LE(o + 12);
    if (!best || w > best.w) best = { w, size, offset };
  }
  const off = best.offset;
  const headerSize = buf.readUInt32LE(off);
  if (headerSize !== 40) throw new Error('only DIB icon entries are supported');
  const width = buf.readInt32LE(off + 4);
  const height2 = buf.readInt32LE(off + 8); // XOR + AND masks stacked
  const bpp = buf.readUInt16LE(off + 14);
  const compression = buf.readUInt32LE(off + 16);
  if (bpp !== 32 || compression !== 0) throw new Error('only 32-bit uncompressed icons are supported');
  const height = height2 / 2;
  const pixels = off + headerSize;
  const stride = width * 4;
  // coverage: 0 for white paper, up to 1 for the dark or saturated parts of the mark
  const coverage = new Float32Array(width * height);
  for (let y = 0; y < height; y++) {
    const row = pixels + (height - 1 - y) * stride; // bottom-up rows
    for (let x = 0; x < width; x++) {
      const p = row + x * 4;
      const min = Math.min(buf[p + 2], buf[p + 1], buf[p]);
      const alpha = buf[p + 3] / 255;
      coverage[y * width + x] = Math.min(1, ((255 - min) / 255) * 1.2) * alpha;
    }
  }
  return { width, height, coverage };
}

// bounding box of the visible mark, so it can be centred and scaled
function bounds({ width, height, coverage }) {
  let x0 = width, y0 = height, x1 = -1, y1 = -1;
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      if (coverage[y * width + x] > 0.05) {
        if (x < x0) x0 = x;
        if (x > x1) x1 = x;
        if (y < y0) y0 = y;
        if (y > y1) y1 = y;
      }
    }
  }
  if (x1 < 0) throw new Error('the mark is empty');
  return { x0, y0, w: x1 - x0 + 1, h: y1 - y0 + 1 };
}

function sample(mark, x, y) {
  const { width, height, coverage } = mark;
  // outside the source is empty paper, not a smear of its edge pixels
  if (x < 0 || y < 0 || x > width - 1 || y > height - 1) return 0;
  const cx = x, cy = y;
  const ix = Math.floor(cx), iy = Math.floor(cy);
  const fx = cx - ix, fy = cy - iy;
  const ix1 = Math.min(ix + 1, width - 1), iy1 = Math.min(iy + 1, height - 1);
  const a = coverage[iy * width + ix], b = coverage[iy * width + ix1];
  const c = coverage[iy1 * width + ix], d = coverage[iy1 * width + ix1];
  return (a * (1 - fx) + b * fx) * (1 - fy) + (c * (1 - fx) + d * fx) * fy;
}

// ---- render one square icon --------------------------------------------------

function renderIcon(mark, box, size, markScale) {
  const b = bounds(mark);
  const target = size * markScale;
  const scale = Math.min(target / b.w, target / b.h);
  const drawnW = b.w * scale, drawnH = b.h * scale;
  const left = (size - drawnW) / 2, top = (size - drawnH) / 2;
  const rgb = Buffer.alloc(size * size * 3);
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      // map output pixel centre back into source coordinates
      const sx = b.x0 + (x + 0.5 - left) / scale - 0.5;
      const sy = b.y0 + (y + 0.5 - top) / scale - 0.5;
      const c = sample(mark, sx, sy);
      const o = (y * size + x) * 3;
      for (let k = 0; k < 3; k++) {
        rgb[o + k] = Math.round(INK[k] + (GOLD[k] - INK[k]) * c);
      }
    }
  }
  return rgb;
}

// ---- PNG (8-bit RGB, no filter) ----------------------------------------------

const crcTable = (() => {
  const t = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    t[n] = c >>> 0;
  }
  return t;
})();

function crc32(buf) {
  let c = 0xffffffff;
  for (const v of buf) c = crcTable[(c ^ v) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}

function chunk(type, data) {
  const len = Buffer.alloc(4);
  len.writeUInt32BE(data.length);
  const td = Buffer.concat([Buffer.from(type, 'ascii'), data]);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(td));
  return Buffer.concat([len, td, crc]);
}

export function encodePng(width, height, rgb) {
  const raw = Buffer.alloc((width * 3 + 1) * height);
  for (let y = 0; y < height; y++) {
    raw[y * (width * 3 + 1)] = 0; // filter: none
    rgb.copy(raw, y * (width * 3 + 1) + 1, y * width * 3, (y + 1) * width * 3);
  }
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8; // bit depth
  ihdr[9] = 2; // colour type RGB
  return Buffer.concat([
    Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
    chunk('IHDR', ihdr),
    chunk('IDAT', deflateSync(raw, { level: 9 })),
    chunk('IEND', Buffer.alloc(0)),
  ]);
}

// ---- main --------------------------------------------------------------------

const mark = readIcoMark(readFileSync(sourcePath));
mkdirSync(outDir, { recursive: true });
const outputs = [
  ['icon-192.png', 192, MARK_SCALE_ANY],
  ['icon-512.png', 512, MARK_SCALE_ANY],
  ['icon-maskable-512.png', 512, MARK_SCALE_MASKABLE],
];
for (const [name, size, scale] of outputs) {
  const png = encodePng(size, size, renderIcon(mark, null, size, scale));
  writeFileSync(join(outDir, name), png);
  console.log(`wrote ${join(outDir, name)} (${size}x${size}, ${png.length} bytes)`);
}
