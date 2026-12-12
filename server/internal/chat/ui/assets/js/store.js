// Chat state, free of the DOM so node can test it.
//
// Two kinds of thread items:
//   server messages  { id > 0, ... }  sorted by id, de-duplicated by id
//   local items      { local: true, clientId, state, ... } the offline outbox made
//                    visible: they sit after the server messages, in send order,
//                    and are replaced (never doubled) when the message arrives,
//                    matched by clientId.
//
// Local item states: pending (clock) | sending | acked (tick, waiting for the
// msg frame) | failed ("Gagal terkirim") | needs-confirm ("Kirim ulang?").

export function localFromRecord(rec) {
  return {
    local: true,
    id: 0,
    clientId: rec.clientId,
    conv: rec.conv,
    kind: rec.kind,
    body: rec.body || '',
    payload: rec.payload || null,
    replyTo: rec.replyTo || 0,
    blob: rec.blob || null,
    seq: rec.seq,
    createdAt: rec.createdAt, // ms
    state: rec.state === 'sending' ? 'sending' : rec.state,
    error: rec.error || null,
  };
}

export function createStore({ outbox = null } = {}) {
  const convs = new Map();
  const listeners = new Set();
  const noticeListeners = new Set();
  let me = null;
  let meta = {};
  let batch = 0;
  let dirty = false;

  const emit = () => {
    if (batch > 0) {
      dirty = true;
      return;
    }
    for (const fn of [...listeners]) fn();
  };
  const batched = (fn) => {
    batch += 1;
    try {
      return fn();
    } finally {
      batch -= 1;
      if (batch === 0 && dirty) {
        dirty = false;
        emit();
      }
    }
  };

  function ensure(id) {
    let c = convs.get(id);
    if (!c) {
      c = { id, kind: '', title: '', members: [], unread: 0, lastMsgId: 0, myRead: 0, msgs: [], locals: [], more: null, reads: {}, loaded: false };
      convs.set(id, c);
    }
    return c;
  }

  function takeReads(c, members) {
    for (const m of members || []) {
      const v = m.lastRead ?? m.lastReadId;
      if (typeof v === 'number' && v > (c.reads[m.personId] || 0)) c.reads[m.personId] = v;
    }
  }

  function applyConvList(list) {
    for (const v of list || []) {
      const c = ensure(v.id);
      c.kind = v.kind ?? c.kind;
      c.title = v.title ?? c.title;
      c.members = Array.isArray(v.members) ? v.members : c.members;
      c.unread = v.unread ?? 0;
      c.lastMsgId = Math.max(c.lastMsgId, v.lastMsgId || 0);
      takeReads(c, v.members);
    }
  }

  function removeLocal(c, clientId) {
    const i = c.locals.findIndex((l) => l.clientId === clientId);
    if (i >= 0) c.locals.splice(i, 1);
    return i >= 0;
  }

  // Inserts or updates server messages, keeping id order and one row per id.
  function mergeInto(c, list) {
    for (const m of list) {
      if (m.clientId) removeLocal(c, m.clientId);
      let lo = 0;
      let hi = c.msgs.length;
      while (lo < hi) {
        const mid = (lo + hi) >> 1;
        if (c.msgs[mid].id < m.id) lo = mid + 1;
        else hi = mid;
      }
      if (c.msgs[lo] && c.msgs[lo].id === m.id) {
        const old = c.msgs[lo];
        const next = { ...old, ...m };
        if (!m.deleted && old.deleted) next.deleted = true; // a tombstone is never undone by an older copy
        c.msgs[lo] = next;
      } else {
        c.msgs.splice(lo, 0, { ...m });
      }
      if (m.id > c.lastMsgId) c.lastMsgId = m.id;
    }
  }

  const store = {
    subscribe(fn) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    onNotice(fn) {
      noticeListeners.add(fn);
      return () => noticeListeners.delete(fn);
    },
    me: () => me,
    meta: () => meta,
    conv: (id) => convs.get(id) || null,
    convList: () => [...convs.values()].sort((a, b) => a.id - b.id),
    batched,

    applyReady(frame) {
      batched(() => {
        me = frame.me || me;
        const { t, v, me: _me, convs: list, ...rest } = frame; // eslint-disable-line no-unused-vars
        meta = rest;
        applyConvList(list);
        emit();
      });
    },
    applyMe(body) {
      batched(() => {
        me = { personId: body.personId, role: body.role, name: body.name, method: body.method };
        if (body.meta && typeof body.meta === 'object') meta = { ...meta, ...body.meta };
        applyConvList(body.convs);
        emit();
      });
    },

    // `older` = a page loaded with before=; `more` is the server's flag for it.
    applyMsgs(convId, list, { more, older = false } = {}) {
      batched(() => {
        const c = ensure(convId);
        mergeInto(c, list);
        c.loaded = true;
        if (typeof more === 'boolean' && (older || c.more === null)) c.more = more;
        emit();
      });
    },

    // One live message. Counts it as unread when it is from someone else.
    applyMsg(convId, view) {
      batched(() => {
        const c = ensure(convId);
        const known = c.msgs.some((m) => m.id === view.id);
        mergeInto(c, [view]);
        const mine = me && view.sender === me.personId;
        const part = !me || (c.members.find((m) => m.personId === me.personId) || { mode: 'participant' }).mode === 'participant';
        if (!known && !mine && !view.deleted && part && view.sender !== 0 && view.id > c.myRead) c.unread += 1;
        if (!known && view.sender === 0 && !view.deleted && part && view.id > c.myRead) c.unread += 1;
        emit();
      });
    },

    applyRead(frame) {
      batched(() => {
        const c = ensure(frame.conv);
        if (frame.upTo > (c.reads[frame.by] || 0)) c.reads[frame.by] = frame.upTo; // never back
        if (me && frame.by === me.personId) {
          if (frame.upTo > c.myRead) c.myRead = frame.upTo;
          if (c.myRead >= c.lastMsgId) c.unread = 0;
        }
        emit();
      });
    },

    // A person's display name changed (the admin renamed themselves).
    applyPerson(frame) {
      batched(() => {
        if (me && me.personId === frame.personId) me = { ...me, name: frame.name };
        for (const c of convs.values()) {
          for (const m of c.members) if (m.personId === frame.personId) m.name = frame.name;
        }
        emit();
      });
    },

    applyCard(frame) {
      const c = convs.get(frame.conv);
      if (!c) return;
      const m = c.msgs.find((x) => x.id === frame.msgId);
      if (!m) return;
      m.card = frame.card;
      emit();
    },

    // The caller reads the open conversation: returns the id to report, or 0.
    markRead(convId) {
      const c = convs.get(convId);
      if (!c) return 0;
      const mem = me && c.members.find((m) => m.personId === me.personId);
      if (mem && mem.mode === 'observer') return 0;
      const had = c.unread;
      c.unread = 0;
      let upTo = 0;
      if (c.lastMsgId > c.myRead) {
        c.myRead = c.lastMsgId;
        upTo = c.lastMsgId;
      }
      if (had || upTo) emit();
      return upTo;
    },

    totalUnread() {
      let n = 0;
      for (const c of convs.values()) {
        const mem = me && c.members.find((m) => m.personId === me.personId);
        if (mem && mem.mode === 'observer') continue;
        n += c.unread;
      }
      return n;
    },

    newestId(convId) {
      const c = convs.get(convId);
      return c && c.msgs.length ? c.msgs[c.msgs.length - 1].id : 0;
    },
    oldestId(convId) {
      const c = convs.get(convId);
      return c && c.msgs.length ? c.msgs[0].id : 0;
    },
    find(convId, id) {
      const c = convs.get(convId);
      return (c && c.msgs.find((m) => m.id === id)) || null;
    },
    thread(convId) {
      const c = convs.get(convId);
      return c ? [...c.msgs, ...c.locals] : [];
    },

    // ---- outbox ----

    hydrate(records) {
      batched(() => {
        for (const c of convs.values()) c.locals = c.locals.filter((l) => l.state === 'acked');
        for (const rec of records) {
          if (rec.state === 'expired') continue;
          const c = ensure(rec.conv);
          removeLocal(c, rec.clientId);
          c.locals.push(localFromRecord(rec));
          c.locals.sort((a, b) => a.seq - b.seq);
        }
        emit();
      });
    },

    // Enqueue first (so a crash cannot lose it), show at once, return the local item.
    async send({ conv, kind, body = '', replyTo = 0, blob = null, payload = null }) {
      if (!outbox) throw new Error('no outbox');
      const rec = await outbox.enqueue({ conv, kind, body, replyTo, blob, payload });
      const c = ensure(conv);
      const item = localFromRecord(rec);
      c.locals.push(item);
      c.locals.sort((a, b) => a.seq - b.seq);
      emit();
      return item;
    },

    setLocalState(clientId, state, error = null) {
      for (const c of convs.values()) {
        const l = c.locals.find((x) => x.clientId === clientId);
        if (l) {
          l.state = state;
          l.error = error;
          emit();
          return;
        }
      }
    },

    // The server has the item. `msg` is the stored message when the answer carried it.
    delivered(clientId, convId, msg) {
      batched(() => {
        const c = ensure(convId);
        if (msg) {
          mergeInto(c, [{ ...msg, clientId }]); // also drops the local row
        } else {
          removeLocal(c, clientId);
        }
        emit();
      });
    },
    // Acknowledged over the socket: the tick shows, the msg frame replaces the row.
    acked(clientId, convId, ack) {
      const c = convs.get(convId);
      const l = c && c.locals.find((x) => x.clientId === clientId);
      if (!l) return;
      l.state = 'acked';
      l.id = ack.id || 0;
      emit();
    },

    // Pulls the outbox back into view after a flush (states, expiry notices).
    async refreshLocals() {
      if (!outbox) return;
      const recs = await outbox.list();
      const expired = recs.filter((r) => r.state === 'expired');
      for (const r of expired) {
        await outbox.discard(r.clientId);
        for (const fn of noticeListeners) fn({ type: 'ask_expired', conv: r.conv });
      }
      store.hydrate(recs);
    },

    async retry(clientId) {
      if (!outbox) return;
      await outbox.resend(clientId);
      await store.refreshLocals();
    },
    async discard(clientId) {
      if (outbox) await outbox.discard(clientId);
      batched(() => {
        for (const c of convs.values()) removeLocal(c, clientId);
        emit();
      });
    },
    // Logout, revoke and PIN lock: unsent text and photos must not stay on the phone.
    async clearOutbox() {
      if (outbox) await outbox.clear();
      batched(() => {
        for (const c of convs.values()) c.locals = [];
        emit();
      });
    },
    // Drops everything in memory too (used with clearOutbox on logout / lock).
    reset() {
      convs.clear();
      me = null;
      meta = {};
      emit();
    },
  };
  return store;
}

// Catches a conversation up from its newest known message, page by page.
// Safe to call on every connect and on visibilitychange: merging is by id.
export async function syncAfter(api, store, convId, { maxPages = 20 } = {}) {
  let after = store.newestId(convId);
  if (!after) {
    const first = await api.msgs(convId, {});
    store.applyMsgs(convId, first.msgs || [], { more: Boolean(first.more) });
    return;
  }
  for (let i = 0; i < maxPages; i += 1) {
    const page = await api.msgs(convId, { after });
    store.applyMsgs(convId, page.msgs || []);
    const next = store.newestId(convId);
    if (!page.more || next <= after) break;
    after = next;
  }
}

export async function loadOlder(api, store, convId) {
  const c = store.conv(convId);
  if (!c || c.more === false) return false;
  const before = store.oldestId(convId);
  if (!before) return false;
  const page = await api.msgs(convId, { before });
  store.applyMsgs(convId, page.msgs || [], { more: Boolean(page.more), older: true });
  return true;
}
