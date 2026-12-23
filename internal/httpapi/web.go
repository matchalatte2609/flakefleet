package httpapi

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// WithWeb serves the built web page from files, as in os.DirFS("web/dist"), on
// every path that the API does not take. It lists no directories.
func WithWeb(files fs.FS) Option {
	return func(a *api) { a.web = files }
}

func webHandler(files fs.FS) http.Handler {
	serve := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" {
			name = "."
		} else if info, err := fs.Stat(files, name); err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		header := w.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("Content-Security-Policy",
			"default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		// Vite names the files under assets/ after their content.
		if strings.HasPrefix(name, "assets/") {
			header.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			header.Set("Cache-Control", "no-cache")
		}
		serve.ServeHTTP(w, r)
	})
}
