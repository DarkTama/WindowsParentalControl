// Admin storage bar and retention preview. Pure, so node tests load it.
// Thresholds match the server's uploads rule: amber under 20% free, red under 10%.

export const AMBER_FREE_PERCENT = 20;
export const RED_FREE_PERCENT = 10;

// freePercent returns free space as 0..100 (one decimal), from the bytes or the server's freePercent.
export function freePercent({ diskTotal, diskFree, freePercent: given }) {
  if (Number.isFinite(Number(given))) return Math.max(0, Math.min(100, Number(given)));
  const total = Number(diskTotal);
  const free = Number(diskFree);
  if (!Number.isFinite(total) || total <= 0 || !Number.isFinite(free)) return 0;
  return Math.max(0, Math.min(100, Math.round((free / total) * 1000) / 10));
}

// storageLevel gives 'ok', 'amber' or 'red'. Red also means uploads have stopped.
export function storageLevel(input) {
  const pct = freePercent(input);
  if (pct < RED_FREE_PERCENT) return 'red';
  if (pct < AMBER_FREE_PERCENT) return 'amber';
  return 'ok';
}

// usedBarPercent is the width of the used part of the bar, 0..100 (integer).
export function usedBarPercent(input) {
  return Math.round(100 - freePercent(input));
}

// formatBytes shows a size in Indonesian style ("12,3 MB"). Input is bytes.
export function formatBytes(bytes) {
  const n = Number(bytes);
  if (!Number.isFinite(n) || n < 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let v = n;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  const shown = i === 0 ? String(Math.round(v)) : (Math.round(v * 10) / 10).toFixed(1).replace('.', ',');
  return shown + ' ' + units[i];
}

// retentionPreview gives the vars of the line "akan menghapus {messages} pesan dan {images} foto".
// The counts come from GET /api/chat/admin/retention/preview; nothing is deleted by asking.
export function retentionPreview({ messages, images }) {
  return {
    key: 'fam.storage.preview',
    vars: {
      messages: String(Math.max(0, Math.floor(Number(messages) || 0))),
      images: String(Math.max(0, Math.floor(Number(images) || 0))),
    },
  };
}

// The retention months the admin may choose; the server rejects any other value.
export const RETENTION_CHOICES = Object.freeze([1, 2, 3, 6, 12]);
