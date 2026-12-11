// Run: node tests/web/schedule-model.test.mjs
import { readFile } from 'node:fs/promises';
import assert from 'node:assert/strict';

// The model imports nothing, so it loads through a data URL without a bundler or package.json.
const source = await readFile(new URL('../../src/ParentalControl.Service/wwwroot/js/admin/schedule-model.js', import.meta.url), 'utf8');
const model = await import('data:text/javascript,' + encodeURIComponent(source));

assert.ok(model, 'schedule-model.js loads');
