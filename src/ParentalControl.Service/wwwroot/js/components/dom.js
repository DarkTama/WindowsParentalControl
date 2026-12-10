// DOM helpers shared by the admin app and the reusable components. Imports nothing.

// el('button', { class: 'btn', onClick: save, disabled: busy }, 'Save')
// on* attributes become listeners; null/undefined/false attributes are omitted; true sets an
// empty attribute; value/checked are set as properties. String and number children become text
// nodes; null/false children are skipped and arrays are flattened.
export function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  const props = [];
  for (const [name, value] of Object.entries(attrs || {})) {
    if (value === null || value === undefined) continue;
    if (name.startsWith('on')) node.addEventListener(name.slice(2).toLowerCase(), value);
    else if (name === 'value' || name === 'checked') props.push([name, value]);
    else if (value !== false) node.setAttribute(name, value === true ? '' : value);
  }
  for (const child of children.flat(Infinity)) {
    if (child === null || child === undefined || child === false) continue;
    node.append(child instanceof Node ? child : String(child));
  }
  // After the children, so a <select> already has its options.
  for (const [name, value] of props) node[name] = value;
  return node;
}

const ICONS = {
  home: [['path', { d: 'M3 10.5 12 3l9 7.5V21h-6v-6H9v6H3z' }]],
  calendar: [['rect', { x: 3, y: 5, width: 18, height: 16, rx: 2 }], ['path', { d: 'M3 10h18M8 3v4M16 3v4' }]],
  chart: [['path', { d: 'M3 20h18M6 16v-5M11 16V6M16 16v-8' }]],
  sliders: [['path', { d: 'M4 6h10M18 6h2M4 12h4M12 12h8M4 18h12' }], ['circle', { cx: 16, cy: 6, r: 2 }],
    ['circle', { cx: 10, cy: 12, r: 2 }], ['circle', { cx: 18, cy: 18, r: 2 }]],
  lock: [['rect', { x: 5, y: 11, width: 14, height: 10, rx: 2 }], ['path', { d: 'M8 11V8a4 4 0 0 1 8 0v3' }]],
  message: [['path', { d: 'M4 5h16v11H9l-5 4z' }]],
  screen: [['rect', { x: 3, y: 4, width: 18, height: 12, rx: 2 }], ['path', { d: 'M8 20h8M12 16v4' }]],
  back: [['path', { d: 'M15 5l-7 7 7 7' }]],
  close: [['path', { d: 'M6 6l12 12M18 6 6 18' }]],
  sun: [['circle', { cx: 12, cy: 12, r: 4 }], ['path', { d: 'M12 2v2M12 20v2M2 12h2M20 12h2M5 5l1.5 1.5M17.5 17.5 19 19M5 19l1.5-1.5M17.5 6.5 19 5' }]],
  moon: [['path', { d: 'M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z' }]],
  user: [['circle', { cx: 12, cy: 8, r: 4 }], ['path', { d: 'M4 21c1-4 4.5-6 8-6s7 2 8 6' }]]
};

const SVG_NS = 'http://www.w3.org/2000/svg';

// icon(name, size): decorative inline SVG in currentColor.
export function icon(name, size = 20) {
  const svg = document.createElementNS(SVG_NS, 'svg');
  const attrs = {
    width: size, height: size, viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor',
    'stroke-width': 1.8, 'stroke-linecap': 'round', 'stroke-linejoin': 'round',
    'aria-hidden': 'true', class: `icon icon-${name}`
  };
  for (const [key, value] of Object.entries(attrs)) svg.setAttribute(key, value);
  for (const [tag, shapeAttrs] of ICONS[name] || []) {
    const shape = document.createElementNS(SVG_NS, tag);
    for (const [key, value] of Object.entries(shapeAttrs)) shape.setAttribute(key, value);
    svg.append(shape);
  }
  return svg;
}
