package api

import (
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

var staticFS fs.FS

// SetStaticFS serves the web app from an embedded filesystem instead of ../frontend/dist.
func SetStaticFS(fsys fs.FS) { staticFS = fsys }

func registerStatic(mux *http.ServeMux) {
	files := staticFS
	if files == nil {
		for _, dir := range []string{filepath.Join("..", "frontend", "dist"), filepath.Join("frontend", "dist")} {
			if _, err := os.Stat(filepath.Join(dir, "index.html")); err == nil {
				files = os.DirFS(dir)
				break
			}
		}
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "API route not found: "+r.URL.Path)
			return
		}
		if files == nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, "The API is running, but the web app has not been built. Run `make frontend`.\n")
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		if name == "" || !serveFile(w, r, files, name) {
			w.Header().Set("Cache-Control", "no-cache")
			serveFile(w, r, files, "index.html")
		}
	})
}

func serveFile(w http.ResponseWriter, r *http.Request, files fs.FS, name string) bool {
	if !fs.ValidPath(name) {
		return false
	}
	f, err := files.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return false
	}
	content, ok := f.(io.ReadSeeker)
	if !ok {
		return false
	}
	http.ServeContent(w, r, name, info.ModTime(), content)
	return true
}
