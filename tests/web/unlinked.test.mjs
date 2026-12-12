import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, resolve } from 'node:path';
import {
  unlinkedLayout,
  installButtonAfterLink,
} from '../../server/internal/web/assets/js/unlinkedlayout.js';

const here = dirname(fileURLToPath(import.meta.url));
const web = resolve(here, '../../server/internal/web');

test('an iPhone Safari tab shows the install steps first and no scanner or code field', () => {
  const l = unlinkedLayout({ standalone: false, isIOS: true });
  assert.equal(l.iosSteps, true);
  assert.equal(l.controls, false);
  assert.deepEqual(l.order, ['iosSteps']);
});

test('the installed iPhone app shows the scanner and the code field', () => {
  const l = unlinkedLayout({ standalone: true, isIOS: true });
  assert.equal(l.iosSteps, false);
  assert.equal(l.controls, true);
});

test('Android and desktop tabs keep the scanner and the code field', () => {
  for (const isIOS of [false]) {
    const l = unlinkedLayout({ standalone: false, isIOS });
    assert.equal(l.iosSteps, false);
    assert.equal(l.controls, true);
  }
});

test('the install button after a link needs a captured prompt, no iPhone, not installed', () => {
  assert.equal(installButtonAfterLink({ hasPrompt: true, standalone: false, isIOS: false }), true);
  assert.equal(installButtonAfterLink({ hasPrompt: false, standalone: false, isIOS: false }), false);
  assert.equal(installButtonAfterLink({ hasPrompt: true, standalone: true, isIOS: false }), false);
  assert.equal(installButtonAfterLink({ hasPrompt: true, standalone: false, isIOS: true }), false);
});

test('the unlinked page puts the iOS steps before the scan controls in the document', () => {
  const html = readFileSync(resolve(web, 'unlinked.html'), 'utf8');
  const steps = html.indexOf('id="iosSteps"');
  const choose = html.indexOf('id="choose"');
  assert.ok(steps > 0 && choose > 0, 'both sections exist');
  assert.ok(steps < choose, 'steps come first');
});

test('the pages carry no inline script, style or handler', () => {
  for (const f of ['unlinked.html', 'link.html', 'pages/pc.html']) {
    const s = readFileSync(resolve(web, f), 'utf8').toLowerCase();
    assert.ok(!/<script(?:[^>]*)>\s*[^<\s]/.test(s), f);
    assert.ok(!s.includes(' style=') && !s.includes('<style') && !/\son[a-z]+=/.test(s), f);
  }
});
