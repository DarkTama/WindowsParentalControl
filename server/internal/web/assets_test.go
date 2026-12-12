package web

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The VPS pages reuse the PC stylesheets. scripts/sync-assets.ps1 copies them;
// this test fails when someone edits one side and forgets to copy.
func TestAssetCopiesMatchPCSource(t *testing.T) {
	for _, name := range []string{"tokens.css", "base.css"} {
		src := filepath.Join("..", "..", "..", "src", "ParentalControl.Service", "wwwroot", "css", name)
		want, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("read PC source %s: %v (run from server/internal/web)", name, err)
		}
		got, err := os.ReadFile(filepath.Join("assets", "css", name))
		if err != nil {
			t.Fatalf("read asset copy %s: %v", name, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s differs from the PC source; run server/scripts/sync-assets.ps1", name)
		}
	}
}
