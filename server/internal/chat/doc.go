// Package chat is the generic chat core: persons, conversations, members,
// messages, media, retention and the WebSocket hub. It knows nothing about
// parental control. Who is calling comes from Env.Authenticate, what a
// conversation allows comes from Env.Policy, and extra message kinds and
// hooks are registered by an adapter (see internal/family).
//
// Boundary rule, enforced by guard_test.go: this package and internal/push
// import none of the parental packages and name none of their concepts in
// code.
package chat
