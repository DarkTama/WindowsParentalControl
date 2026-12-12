// Values the chat page needs in one place. Server limits are enforced by the
// server; these only size the UI.
export const CHAT = Object.freeze({
  tz: 'Asia/Jakarta',
  pageSize: 50,
  messageChars: 2000,
  pollMs: 10_000,
  flushMs: 30_000,
  backoffBaseMs: 1_000,
  backoffMaxMs: 30_000,
  failedUpgradesBeforePolling: 3,
  deadAfterMs: 60_000,
  ackTimeoutMs: 8_000,
  groupGapSec: 5 * 60,
  deleteWindowSec: 15 * 60,
  observerNoticeRole: 'admin',
});
