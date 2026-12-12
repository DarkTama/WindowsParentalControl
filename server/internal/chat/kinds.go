package chat

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"unicode/utf8"
)

// Message is a chat_msg row. Zero SenderID means a system message; zero
// DeletedAt means not deleted.
type Message struct {
	ID        int64
	ConvID    int64
	SenderID  int64
	Kind      string
	Body      string
	Payload   json.RawMessage
	ReplyTo   int64
	ImageID   string
	ClientID  string
	CreatedAt int64
	DeletedAt int64
	DeletedBy int64
}

// Kind describes a message kind. The core stores and forwards Payload and
// knows nothing of what it means.
type Kind struct {
	Validate func(body string, payload json.RawMessage) error
	PushText func(m Message) string
}

var (
	kindsMu sync.RWMutex
	kinds   = map[string]Kind{}
)

// pushPreviewChars is the length of a text preview in a push body.
const pushPreviewChars = 80

// RegisterKind adds or replaces a message kind.
func RegisterKind(name string, k Kind) {
	kindsMu.Lock()
	kinds[name] = k
	kindsMu.Unlock()
}

// LookupKind returns a registered kind.
func LookupKind(name string) (Kind, bool) {
	kindsMu.RLock()
	k, ok := kinds[name]
	kindsMu.RUnlock()
	return k, ok
}

func init() {
	RegisterKind("text", Kind{
		Validate: func(body string, _ json.RawMessage) error {
			if strings.TrimSpace(body) == "" {
				return errors.New("empty")
			}
			if !utf8.ValidString(body) {
				return errors.New("not utf-8")
			}
			if utf8.RuneCountInString(body) > DefaultLimits().MessageChars {
				return errors.New("too long")
			}
			return nil
		},
		PushText: func(m Message) string {
			r := []rune(m.Body)
			if len(r) > pushPreviewChars {
				r = r[:pushPreviewChars]
			}
			return string(r)
		},
	})
	RegisterKind("image", Kind{
		Validate: func(body string, _ json.RawMessage) error {
			if utf8.RuneCountInString(body) > DefaultLimits().MessageChars || !utf8.ValidString(body) {
				return errors.New("bad caption")
			}
			return nil
		},
		PushText: func(Message) string { return "Foto" },
	})
}
