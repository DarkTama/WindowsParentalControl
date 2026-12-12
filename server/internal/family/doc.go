// Package family is the parental adapter on top of the generic chat core
// (internal/chat). It is the only place that knows both sides: it builds the
// identity (Principal) from admin sessions and linked devices, adds the
// admin-reads-everything policy, request/turn/link cards, snapshots, quick
// actions, PC sessions and the phone-link rules. Nothing imports it except
// cmd/pcserver.
package family
