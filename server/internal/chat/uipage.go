package chat

import (
	"embed"
	"path"
	"strings"
)

// uiTree embeds the whole ui folder, so the page next to assets/ (chat.html)
// is served without the embed failing while that file does not exist yet.
//
//go:embed ui
var uiTree embed.FS

// Page returns a top-level page of the chat shell by file name, for example
// "chat.html". The second result is false when there is no such page.
func Page(name string) ([]byte, bool) {
	if name == "" || strings.ContainsAny(name, "/\\") || !strings.HasSuffix(name, ".html") {
		return nil, false
	}
	b, err := uiTree.ReadFile(path.Join("ui", name))
	return b, err == nil
}
