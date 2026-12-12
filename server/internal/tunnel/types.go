// Package tunnel holds the wire protocol between the VPS and the home PC.
// Every message is one JSON text frame with a "type" discriminator and the
// protocol version constant below. The golden files in testdata/protocol are
// the contract: the .NET side tests against the same files.
package tunnel

import (
	"encoding/json"

	"github.com/darktama/parentalcontrol/server/internal/app"

	_ "github.com/coder/websocket" // pinned here; the server (Task 3) imports it for real
)

// Version is the wire protocol version ("v": 1).
const Version = 1

// Limits fixed by the protocol (spec "Tunnel protocol").
const (
	MaxMessageBytes = 6 << 20
	MaxBodyBytes    = 4 << 20
	CloseReplaced   = 4000 // close code sent to a tunnel that a newer connection replaced
)

// Message type names.
const (
	TypeHello   = "hello"
	TypePing    = "ping" // PC to VPS keep-alive, answered with TypePong; lets the PC notice a dead VPS
	TypePong    = "pong"
	TypeWelcome = "welcome"
	TypeReq     = "req"
	TypeRes     = "res"
	TypeCall    = "call"
	TypeReply   = "reply"
	TypeQueue   = "queue"
	TypeAck     = "ack"
)

// Roles carried in Identity.
const (
	RoleAdmin = "admin"
	RoleChild = "child"
	RoleAnon  = "anon"
)

// Ack results.
const (
	AckApplied = "applied"
	AckDropped = "dropped"
)

// RPC ops. PC to VPS:
const (
	OpLinkCreate     = "link.create"
	OpDevicesList    = "devices.list"
	OpDevicesRevoke  = "devices.revoke"
	OpPasskeysList   = "passkeys.list"
	OpPasskeysRemove = "passkeys.remove"
	OpEnrollCreate   = "enroll.create"
	// VPS to PC:
	OpDeviceLinked        = "device.linked"
	OpDeviceRevoked       = "device.revoked"
	OpAdminSessionStarted = "admin.session.started"
)

// Child is one entry of Hello.Children.
type Child struct {
	Sid  string `json:"sid"`
	Name string `json:"name"`
}

// Identity is who the VPS says is calling (defined in app so auth and devices
// can build one without importing tunnel). Only the VPS creates it.
type Identity = app.Identity

// Hello is PC to VPS, first message and again whenever the children change.
type Hello struct {
	Type       string  `json:"type"`
	V          int     `json:"v"`
	AppVersion string  `json:"appVersion"`
	Children   []Child `json:"children"`
}

// Welcome is VPS to PC, the answer to Hello.
type Welcome struct {
	Type       string `json:"type"`
	V          int    `json:"v"`
	ServerTime int64  `json:"serverTime"` // unix seconds
	Queued     int    `json:"queued"`
}

// Req is VPS to PC: one HTTP request to replay on the PC's loopback.
type Req struct {
	Type     string            `json:"type"`
	ID       string            `json:"id"`
	Method   string            `json:"method"`
	Path     string            `json:"path"`
	Query    string            `json:"query"`
	Headers  map[string]string `json:"headers"`
	Body     []byte            `json:"body"` // base64 on the wire
	Identity Identity          `json:"identity"`
}

// Res is PC to VPS: the answer to a Req with the same ID.
type Res struct {
	Type    string            `json:"type"`
	ID      string            `json:"id"`
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    []byte            `json:"body"`
}

// Call is an RPC request in either direction.
type Call struct {
	Type string          `json:"type"`
	ID   string          `json:"id"`
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args"`
}

// Reply answers a Call with the same ID.
type Reply struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error string          `json:"error"`
}

// Queue is VPS to PC: one queued child request, delivered in Seq order.
type Queue struct {
	Type      string          `json:"type"`
	Seq       int64           `json:"seq"`
	ChildSid  string          `json:"childSid"`
	Kind      string          `json:"kind"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt int64           `json:"createdAt"` // unix seconds
}

// Ack is PC to VPS: the PC finished one Queue frame. Idempotent on Seq.
type Ack struct {
	Type   string `json:"type"`
	Seq    int64  `json:"seq"`
	Result string `json:"result"` // applied | dropped
	Code   string `json:"code,omitempty"`
}
