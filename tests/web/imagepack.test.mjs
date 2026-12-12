import { test } from 'node:test';
import assert from 'node:assert/strict';
import { planSize, qualityStep, chooseMime, LIMITS } from '../../server/internal/chat/ui/assets/js/imagepack.js';

test('planSize keeps the aspect ratio and caps the longest side', () => {
  assert.deepEqual(planSize(4000, 3000), { w: 1600, h: 1200 });
  assert.deepEqual(planSize(3000, 4000), { w: 1200, h: 1600 });
});

test('planSize never upscales', () => {
  assert.deepEqual(planSize(800, 600), { w: 800, h: 600 });
  assert.deepEqual(planSize(1600, 100), { w: 1600, h: 100 });
});

test('planSize keeps at least one pixel', () => {
  assert.deepEqual(planSize(10000, 1), { w: 1600, h: 1 });
});

test('qualityStep walks down from the start and stops at the floor', () => {
  const big = LIMITS.targetBytes + 1;
  let q = LIMITS.startQuality;
  const seen = [q];
  for (let i = 0; i < 10; i++) {
    q = qualityStep(big, q);
    seen.push(q);
  }
  assert.equal(seen[seen.length - 1], 0.5);
  assert.equal(seen[seen.length - 2], 0.5);
  assert.ok(seen.every((v, i) => i === 0 || v <= seen[i - 1]), 'never goes back up');
});

test('qualityStep leaves the quality alone when the size already fits', () => {
  assert.equal(qualityStep(LIMITS.targetBytes, 0.78), 0.78);
  assert.equal(qualityStep(1024, 0.6), 0.6);
});

test('chooseMime falls back to JPEG when the browser did not produce WebP', () => {
  assert.equal(chooseMime('image/png'), 'image/jpeg');
  assert.equal(chooseMime('image/webp'), 'image/webp');
  assert.equal(chooseMime('IMAGE/WEBP'), 'image/webp');
});

test('the target size is 300 KB', () => {
  assert.equal(LIMITS.targetBytes, 300 * 1024);
});
