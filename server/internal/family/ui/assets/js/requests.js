// The request history of the Waktu / Keluarga tab. The list comes from GET /api/fam/requests
// (the VPS keeps every ask as a card, including one queued while the PC was off), so it works
// with the chat switched off. This file only shapes it for the screen; no DOM here.

// historyItems turns the API lines into card payloads for renderCard, newest first.
// An ask that waits for the PC (state "queued") is shown as pending, with queued: true so the
// screen can say why it has not been answered.
export function historyItems(requests) {
  const list = Array.isArray(requests) ? requests : [];
  return list
    .filter((r) => r && r.kind !== 'link' && Number(r.cardId) > 0)
    .map((r) => {
      const queued = r.state === 'queued';
      return {
        queued,
        when: Number(r.updatedAt) || Number(r.createdAt) || 0,
        created: Number(r.createdAt) || 0,
        childName: typeof r.childName === 'string' ? r.childName : '',
        payload: {
          ...(r.payload && typeof r.payload === 'object' ? r.payload : {}),
          cardId: r.cardId,
          kind: r.kind,
          state: queued ? 'pending' : r.state,
          childSid: r.childSid || '',
        },
      };
    })
    .sort((a, b) => b.created - a.created || b.payload.cardId - a.payload.cardId);
}

// pendingCount: how many of the lines still wait for an answer.
export function pendingCount(requests) {
  return historyItems(requests).filter((x) => x.payload.state === 'pending').length;
}

// pollDue says whether the tab should ask the VPS again: it is shown, the page is visible, and the
// last fetch is older than the interval. Used by the 30 s timer and on visibilitychange.
export function pollDue({ shown, visible, lastAt, now, everyMs = 30000 }) {
  return Boolean(shown && visible && now - lastAt >= everyMs);
}
