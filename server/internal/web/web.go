// Package web embeds the pages and assets the VPS serves itself under /v/.
// Pages are pages/*.html (served at /v/<name>.html); everything else is under
// assets/ (served at /v/assets/...). Later tasks only add files here.
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed pages assets
var files embed.FS

// FS exposes the embedded tree (tests and the sync check read it).
func FS() fs.FS { return files }

// Mount registers GET /v/{name} for pages and GET /v/assets/{path...}.
func Mount(mux *http.ServeMux) {
	mux.HandleFunc("GET /v/assets/{path...}", serveAsset)
	mux.HandleFunc("GET /v/{name}", func(w http.ResponseWriter, r *http.Request) {
		Page(r.PathValue("name"))(w, r)
	})
}

// Page serves one page by file name (for example "login.html") with no caching.
func Page(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(name, ".html") || strings.ContainsAny(name, "/\\") {
			http.NotFound(w, r)
			return
		}
		b, err := files.ReadFile("pages/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "no-store")
		w.Write(b)
	}
}

func serveAsset(w http.ResponseWriter, r *http.Request) {
	p := path.Clean("/" + r.PathValue("path"))[1:]
	b, err := files.ReadFile("assets/" + p)
	if err != nil || p == "" {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", contentType(p))
	h.Set("Cache-Control", "public, max-age=3600")
	w.Write(b)
}

func contentType(p string) string {
	switch path.Ext(p) {
	case ".css":
		return "text/css; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	}
	return "application/octet-stream"
}
