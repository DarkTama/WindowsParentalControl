package chat

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The chat shell carries its own copy of the shared stylesheets so the offline
// page works from the precache alone. Like the VPS pages, it must not drift.
func TestChatAssetCopiesMatchWebAssets(t *testing.T) {
	for _, name := range []string{"tokens.css", "base.css"} {
		want, err := os.ReadFile(filepath.Join("..", "web", "assets", "css", name))
		if err != nil {
			t.Fatalf("read web copy %s: %v", name, err)
		}
		got, err := fs.ReadFile(Assets(), "css/"+name)
		if err != nil {
			t.Fatalf("read chat copy %s: %v", name, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("css/%s differs from internal/web/assets/css/%s; copy it again", name, name)
		}
	}
}

func TestChatShellFilesAreEmbedded(t *testing.T) {
	for _, name := range []string{"sw.js", "offline.html", "manifest.webmanifest", "css/chat.css", "i18n/id.json", "i18n/en.json", "js/app.js", "js/brand.js"} {
		if _, err := fs.Stat(Assets(), name); err != nil {
			t.Errorf("missing embedded asset %s: %v", name, err)
		}
	}
	page := string(PageHTML())
	if !strings.Contains(page, "/v/assets/chat/js/app.js") || !strings.Contains(page, `rel="manifest"`) {
		t.Fatalf("chat.html does not load the app and the manifest")
	}
	if strings.Contains(page, "onerror=") || strings.Contains(page, "onclick=") || strings.Contains(page, "<script>") {
		t.Fatalf("chat.html must not use inline script (CSP)")
	}
}
