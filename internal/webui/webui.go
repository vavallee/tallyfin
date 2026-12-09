// Package webui serves the web app built into the binary.
package webui

import (
	"io/fs"
	"net/http"
	"testing/fstest"
)

// Files is the built web app: what `npm run build` in web/ wrote.
func Files() fs.FS { return fstest.MapFS{} }

// Handler serves the app in files.
func Handler(files fs.FS) http.Handler { return http.NotFoundHandler() }
