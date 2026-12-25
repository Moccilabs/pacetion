package httpapi

import (
	"io/fs"
	"net/http"
	"strings"
)

// WebApp serves the built web app. Unknown paths get index.html, because the
// router in the browser decides what they mean.
func WebApp(files fs.FS) http.Handler {
	server := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			NewProblem(http.StatusMethodNotAllowed, "method_not_allowed", "This method is not supported here.").Write(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if info, err := fs.Stat(files, name); err == nil && !info.IsDir() && name != "index.html" {
			if strings.HasPrefix(name, "assets/") { // names contain a hash of the content
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			server.ServeHTTP(w, r)
			return
		}
		// A missing script must not come back as a page.
		if strings.HasPrefix(name, "assets/") {
			NotFound().Write(w, r)
			return
		}
		index, err := fs.ReadFile(files, "index.html")
		if err != nil {
			NewProblem(http.StatusNotFound, "web_app_missing", "This build has no web app. Run `make web` first.").Write(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(index)
	})
}
