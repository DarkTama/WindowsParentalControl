// Package push sends Web Push notifications (VAPID, RFC 8291/8292). It is part
// of the generic chat core: it imports only the store, the webpush library and
// the standard library. It owns the chat_push table, the VAPID key pair and a
// bounded send queue; deciding who gets a push is the chat package's job.
package push
