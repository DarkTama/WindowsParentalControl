// Receipts under my own messages. Only participants count; observers (the
// "reads everything" role) never produce or count as a reader.
//
// Returns { state: 'sent' | 'read', key, n, m }:
//   direct chat or everyone read it            -> key 'chat.read'       ("Dibaca")
//   group, some of the others read it          -> key 'chat.read_n'     ("Dibaca n/m")
//   nobody yet                                  -> state 'sent' (a tick)
export function receipt({ msg, members, reads, meId }) {
  const others = (members || []).filter((p) => p.personId !== meId && p.personId !== msg.sender && (p.mode || 'participant') === 'participant');
  const total = others.length;
  if (total === 0) return { state: 'sent', key: null, n: 0, m: 0 };
  const n = others.filter((p) => (reads[p.personId] || 0) >= msg.id).length;
  if (n === 0) return { state: 'sent', key: null, n, m: total };
  if (n === total) return { state: 'read', key: 'chat.read', n, m: total };
  return { state: 'read', key: 'chat.read_n', n, m: total };
}
