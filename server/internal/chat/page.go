package chat

import (
	_ "embed"
)

//go:embed ui/chat.html
var pageHTML []byte

// PageHTML returns the chat app shell (chat.html). The route that serves it
// at /chat lives with the web routes, not here.
func PageHTML() []byte { return append([]byte(nil), pageHTML...) }
