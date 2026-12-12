// QR code for the "Buat tautan HP" link. The encoder is the vendored qrcode.js;
// this file only turns its module matrix into an SVG built with DOM calls only, never from a markup string,
// so the page needs no canvas and the shape stays crisp at any size.

import qrcode from './qrcode.js';

const SVG_NS = 'http://www.w3.org/2000/svg';

// qrMatrix returns the QR code of `text` as an array of rows of booleans (true = dark).
// Error correction M; the version is picked from the text length (auto), up to 40.
export function qrMatrix(text, level = 'M') {
  const q = qrcode(0, level);
  q.addData(String(text), 'Byte');
  q.make();
  const n = q.getModuleCount();
  const rows = [];
  for (let r = 0; r < n; r++) {
    const row = [];
    for (let c = 0; c < n; c++) row.push(q.isDark(r, c));
    rows.push(row);
  }
  return rows;
}

// qrSvg builds an <svg> element (needs a DOM `doc`; defaults to the page's) with a white
// background, a quiet zone of `margin` modules, and one path of the dark modules.
export function qrSvg(text, { level = 'M', margin = 4, label = '', doc = globalThis.document } = {}) {
  const rows = qrMatrix(text, level);
  const n = rows.length;
  const size = n + margin * 2;
  let d = '';
  for (let r = 0; r < n; r++) {
    for (let c = 0; c < n; c++) {
      if (rows[r][c]) d += 'M' + (c + margin) + ' ' + (r + margin) + 'h1v1h-1z';
    }
  }
  const svg = doc.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', '0 0 ' + size + ' ' + size);
  svg.setAttribute('shape-rendering', 'crispEdges');
  svg.setAttribute('role', 'img');
  if (label) svg.setAttribute('aria-label', label);
  svg.setAttribute('class', 'qr');
  const bg = doc.createElementNS(SVG_NS, 'rect');
  bg.setAttribute('width', String(size));
  bg.setAttribute('height', String(size));
  bg.setAttribute('fill', '#fff');
  const path = doc.createElementNS(SVG_NS, 'path');
  path.setAttribute('d', d);
  path.setAttribute('fill', '#000');
  svg.append(bg, path);
  return svg;
}
