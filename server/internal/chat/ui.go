package chat

import (
	"embed"
	"io/fs"
)

//go:embed ui/assets
var uiFS embed.FS

// Assets returns the embedded chat shell files (JS, CSS, icons, i18n),
// rooted at ui/assets. Task 3 and Task 15 add files there.
func Assets() fs.FS {
	sub, err := fs.Sub(uiFS, "ui/assets")
	if err != nil {
		panic(err)
	}
	return sub
}
