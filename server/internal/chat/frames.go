package chat

import (
	"encoding/json"
	"maps"
)

const wsVersion = 1

// WebSocket frame types (spec "Real-time transport: WebSocket").
const (
	frameReady  = "ready"
	frameSend   = "send"
	frameAck    = "ack"
	frameMsg    = "msg"
	frameRead   = "read"
	frameCard   = "card"
	frameFocus  = "focus"
	framePing   = "ping"
	framePong   = "pong"
	framePerson = "person"
)

var (
	pingFrameBytes = []byte(`{"t":"ping"}`)
	pongFrameBytes = []byte(`{"t":"pong"}`)
)

type frameHead struct {
	T string `json:"t"`
}

type meView struct {
	PersonID int64  `json:"personId"`
	Role     string `json:"role"`
	Name     string `json:"name"`
	Method   string `json:"method"`
}

type readyFrame struct {
	T          string     `json:"t"`
	V          int        `json:"v"`
	Me         meView     `json:"me"`
	Convs      []convView `json:"convs"`
	ServerTime int64      `json:"serverTime"`
}

type ackErr struct {
	Code string `json:"code"`
}

type ackFrame struct {
	T         string  `json:"t"`
	ClientID  string  `json:"clientId"`
	ID        int64   `json:"id,omitempty"`
	CreatedAt int64   `json:"createdAt,omitempty"`
	Err       *ackErr `json:"err,omitempty"`
}

type msgFrame struct {
	T    string  `json:"t"`
	Conv int64   `json:"conv"`
	M    MsgView `json:"m"`
}

type readFrame struct {
	T    string `json:"t"`
	Conv int64  `json:"conv"`
	By   int64  `json:"by"`
	UpTo int64  `json:"upTo"`
}

// CardView is the payload of a card frame.
type CardView struct {
	Kind    string          `json:"kind"`
	State   string          `json:"state"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// CardFrame broadcasts a state change on a request card message.
type CardFrame struct {
	T     string   `json:"t"`
	Conv  int64    `json:"conv"`
	MsgID int64    `json:"msgId"`
	Card  CardView `json:"card"`
}

type focusFrame struct {
	Visible bool `json:"visible"`
}

func marshalFrame(v any) ([]byte, error) {
	switch b := v.(type) {
	case []byte:
		return b, nil
	case json.RawMessage:
		return b, nil
	default:
		return json.Marshal(v)
	}
}

func marshalReady(rf readyFrame, extra map[string]any) ([]byte, error) {
	if len(extra) == 0 {
		return json.Marshal(rf)
	}
	m := make(map[string]any, len(extra)+5)
	maps.Copy(m, extra)
	m["t"] = rf.T
	m["v"] = rf.V
	m["me"] = rf.Me
	m["convs"] = rf.Convs
	m["serverTime"] = rf.ServerTime
	return json.Marshal(m)
}
