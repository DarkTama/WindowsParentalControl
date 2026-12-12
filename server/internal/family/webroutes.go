package family

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"sort"
	"strings"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/chat"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
	"github.com/darktama/parentalcontrol/server/internal/web"
)

// famTree is the family UI's own folder (its assets are served at
// /v/assets/fam/). The family UI task fills it.
//
//go:embed ui/assets
var famTree embed.FS

const (
	chatAssetPrefix = "/v/assets/chat/"
	famAssetPrefix  = "/v/assets/fam/"
)

// webSources is everything the chat routes serve. Production fills it from the
// embedded trees; tests pass their own.
type webSources struct {
	chatAssets fs.FS // rooted at the chat assets folder
	famAssets  fs.FS // rooted at the family assets folder
	chatPage   func() ([]byte, bool)
	pcPage     http.HandlerFunc
	identify   func(r *http.Request) app.Identity
}

func defaultWebSources() webSources {
	fam, err := fs.Sub(famTree, "ui/assets")
	if err != nil {
		panic(err)
	}
	return webSources{
		chatAssets: chat.Assets(),
		famAssets:  fam,
		chatPage:   func() ([]byte, bool) { return chat.Page("chat.html") },
		pcPage:     web.Page("pc.html"),
		identify: func(r *http.Request) app.Identity {
			if tunnel.Identify != nil {
				return tunnel.Identify(r)
			}
			return app.Identity{Role: tunnel.RoleAnon}
		},
	}
}

// webRoutes serves the chat app, the PC-session page, the service worker, the
// manifest and the two asset trees. Everything here is served by the VPS and
// never forwarded to the PC.
type webRoutes struct {
	src      webSources
	shell    []string // precache list, sorted
	version  string   // hash of the shell contents
	swSource []byte   // sw.js with imports, the list and the version filled in
	manifest []byte
}

func registerWeb(mux *http.ServeMux) *webRoutes {
	return mountWeb(mux, defaultWebSources())
}

func mountWeb(mux *http.ServeMux, src webSources) *webRoutes {
	wr := &webRoutes{src: src}
	wr.build()
	mux.HandleFunc("GET /chat", wr.serveChat)
	mux.HandleFunc("GET /pc", src.pcPage)
	mux.HandleFunc("GET /sw.js", wr.serveSW)
	mux.HandleFunc("GET /manifest.webmanifest", wr.serveManifest)
	mux.HandleFunc("GET "+chatAssetPrefix+"{path...}", wr.assetHandler(src.chatAssets))
	mux.HandleFunc("GET "+famAssetPrefix+"{path...}", wr.assetHandler(src.famAssets))
	return wr
}

// build walks the embedded trees once, at init: the shell list and its hash.
func (wr *webRoutes) build() {
	var list []string
	h := sha256.New()
	add := func(root fs.FS, prefix string) {
		if root == nil {
			return
		}
		fs.WalkDir(root, ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !shellFile(p) {
				return nil
			}
			b, err := fs.ReadFile(root, p)
			if err != nil {
				return nil
			}
			list = append(list, prefix+p)
			h.Write([]byte(prefix + p))
			h.Write(b)
			return nil
		})
	}
	add(wr.src.chatAssets, chatAssetPrefix)
	add(wr.src.famAssets, famAssetPrefix)
	sort.Strings(list)
	wr.shell = list
	wr.version = hex.EncodeToString(h.Sum(nil))[:12]

	if b, err := fs.ReadFile(wr.src.chatAssets, "manifest.webmanifest"); err == nil {
		wr.manifest = b
	}
	if b, err := fs.ReadFile(wr.src.chatAssets, "sw.js"); err == nil {
		wr.swSource = renderSW(b, list, wr.version)
	}
}

// shellFile says whether an embedded file belongs in the precache: not the
// worker itself, not a placeholder and not a vendored licence text.
func shellFile(p string) bool {
	switch path.Base(p) {
	case "sw.js", "placeholder.txt":
		return false
	}
	if strings.HasSuffix(p, ".LICENSE.txt") {
		return false // licence texts are served but the app never needs them offline
	}
	return !strings.HasPrefix(p, ".")
}

// PrecacheList is the list the worker is given (tests read it).
func (wr *webRoutes) PrecacheList() []string { return append([]string(nil), wr.shell...) }

// renderSW makes the module worker work from the root: its relative imports
// become absolute asset URLs, and the shell list and version are filled in.
func renderSW(src []byte, list []string, version string) []byte {
	s := string(src)
	s = strings.ReplaceAll(s, "from './js/", "from '"+chatAssetPrefix+"js/")
	lst, _ := json.Marshal(list)
	if list == nil {
		lst = []byte("[]")
	}
	s = strings.Replace(s, "const PRECACHE = [];", "const PRECACHE = "+string(lst)+";", 1)
	s = strings.Replace(s, "const VERSION = 'dev';", "const VERSION = '"+version+"';", 1)
	return []byte(s)
}

func (wr *webRoutes) serveSW(w http.ResponseWriter, r *http.Request) {
	if wr.swSource == nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/javascript; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Service-Worker-Allowed", "/")
	w.Write(wr.swSource)
}

func (wr *webRoutes) serveManifest(w http.ResponseWriter, r *http.Request) {
	if wr.manifest == nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/manifest+json")
	h.Set("Cache-Control", "no-cache")
	w.Write(wr.manifest)
}

// serveChat serves the one chat page to a recognised visitor. Someone nobody
// recognises goes to the unlinked page, which also has the parent's sign-in.
func (wr *webRoutes) serveChat(w http.ResponseWriter, r *http.Request) {
	id := wr.src.identify(r)
	if id.Role != tunnel.RoleAdmin && !(id.Role == tunnel.RoleChild && id.ChildSid != "") {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/v/unlinked.html", http.StatusFound)
		return
	}
	b, ok := wr.src.chatPage()
	if !ok {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.Write(b)
}

func (wr *webRoutes) assetHandler(root fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := path.Clean("/" + r.PathValue("path"))[1:]
		if root == nil || p == "" || !shellFile(p) && path.Base(p) != "sw.js" {
			http.NotFound(w, r)
			return
		}
		b, err := fs.ReadFile(root, p)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		sum := sha256.Sum256(b)
		etag := `"` + hex.EncodeToString(sum[:8]) + `"`
		h := w.Header()
		h.Set("ETag", etag)
		h.Set("Cache-Control", "no-cache")
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		h.Set("Content-Type", assetType(p))
		w.Write(b)
	}
}

func assetType(p string) string {
	switch path.Ext(p) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".webmanifest":
		return "application/manifest+json"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".ico":
		return "image/x-icon"
	case ".woff2":
		return "font/woff2"
	case ".txt":
		return "text/plain; charset=utf-8"
	}
	return "application/octet-stream"
}
