// Package webui serves the web app built into the binary.
package webui

import (
	"bytes"
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

const (
	indexName = "index.html"
	// hashedDir holds files whose names carry a hash of their contents.
	hashedDir = "assets"

	keepForGood = "public, max-age=31536000, immutable"
	askEachTime = "no-cache"
)

//go:embed all:dist
var embedded embed.FS

// Files is the built web app: what `npm run build` in web/ wrote. A binary
// built without it holds only the placeholder.
func Files() fs.FS {
	files, err := fs.Sub(embedded, "dist")
	if err != nil {
		panic(err) // the directory is named by the embed directive above
	}
	return files
}

// Handler serves the app in files: a file by its name, and the page for any
// path that is not a file's, which the app routes itself.
func Handler(files fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := fs.Stat(files, indexName); err != nil {
			http.Error(w, "The web app was not built into this binary.", http.StatusServiceUnavailable)
			return
		}
		name, found := resolve(files, strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/"))
		if !found {
			http.NotFound(w, r)
			return
		}
		body, err := fs.ReadFile(files, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		header := w.Header()
		header.Set("Cache-Control", askEachTime)
		if strings.HasPrefix(name, hashedDir+"/") {
			header.Set("Cache-Control", keepForGood)
		}
		header.Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(body))
	})
}

// resolve is the file that answers for a cleaned path. A path that looks like
// a file's and names none is not found, and nor is a hidden file.
func resolve(files fs.FS, name string) (string, bool) {
	switch {
	case name == "":
		return indexName, true
	case strings.HasPrefix(name, ".") || strings.Contains(name, "/."):
		return "", false
	}
	if info, err := fs.Stat(files, name); err == nil && !info.IsDir() {
		return name, true
	}
	if path.Ext(name) != "" || name == hashedDir || strings.HasPrefix(name, hashedDir+"/") {
		return "", false
	}
	return indexName, true
}
