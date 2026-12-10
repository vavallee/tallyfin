package jellyfinfake

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const socketRoute = "GET /socket"

// access is what a route asks of a caller.
type access int

const (
	anyone access = iota
	apiKey
	signedIn // a token from a sign-in
)

func (f *Fake) routes() http.Handler {
	mux := http.NewServeMux() //nolint:forbidigo // Jellyfin's routes, not ours: a test server
	handle := func(route string, who access, handler http.HandlerFunc) {
		mux.Handle(route, f.serve(route, who, handler))
	}
	for _, route := range []string{"GET /System/Info/Public"} {
		handle(route, anyone, f.data(route))
	}
	for _, route := range []string{
		"GET /System/Info", "GET /System/Configuration", "GET /System/Configuration/network",
		"GET /Sessions", "GET /Users", "GET /Library/VirtualFolders", "GET /Items", "GET /Items/{id}/Ancestors",
		"GET /System/ActivityLog/Entries",
	} {
		handle(route, apiKey, f.data(route))
	}
	handle("GET /Items/{id}/Images/{type}", apiKey, image)
	handle("POST /Sessions/{id}/Playing/Stop", apiKey, noContent)
	handle("POST /Sessions/{id}/Message", apiKey, noContent)
	handle("POST /Users/AuthenticateByName", anyone, f.authenticateByName)
	handle("POST /Users/AuthenticateWithQuickConnect", anyone, f.authenticateWithQuickConnect)
	handle("POST /QuickConnect/Initiate", anyone, f.initiateQuickConnect)
	handle("GET /QuickConnect/Connect", anyone, f.quickConnectState)
	handle("POST /Sessions/Logout", signedIn, f.logout)
	handle(socketRoute, apiKey, f.serveSocket)
	mux.Handle("/", f.serve("", anyone, http.NotFound))
	return mux
}

var tokenPattern = regexp.MustCompile(`Token="([^"]*)"`)

// token reads the one form of credential the fake accepts.
func token(r *http.Request) string {
	header, ok := strings.CutPrefix(r.Header.Get("Authorization"), "MediaBrowser ")
	if !ok {
		return ""
	}
	if found := tokenPattern.FindStringSubmatch(header); found != nil {
		return found[1]
	}
	return ""
}

// serve records the request, then fails it as injected, then checks the caller.
func (f *Fake) serve(route string, who access, handler http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body []byte
		if route != socketRoute {
			body, _ = io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		f.mu.Lock()
		f.requests = append(f.requests, Request{
			Route: route, Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Header: r.Header.Clone(), Body: body,
		})
		f.mu.Unlock()
		if fault, ok := f.take(route); ok {
			fail(w, fault)
			return
		}
		if who == apiKey && token(r) != APIKey || who == signedIn && !f.signIns.valid(token(r)) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler(w, r)
	})
}

// startupPage stands for what a server shows during a first-boot migration.
// Its status and body are provisional until recorded (ROADMAP.md V12).
const startupPage = "<!DOCTYPE html><html><body>Jellyfin is starting up</body></html>"

func fail(w http.ResponseWriter, fault Fault) {
	switch fault.Kind {
	case Drop:
		panic(http.ErrAbortHandler)
	case Unauthorized:
		w.WriteHeader(http.StatusUnauthorized)
	case ServerError:
		w.WriteHeader(http.StatusInternalServerError)
	case Unavailable:
		w.WriteHeader(http.StatusServiceUnavailable)
	case Redirect:
		location := fault.Location
		if location == "" {
			location = RefusedAddress
		}
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusFound)
	case StartupPage:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, startupPage)
	case Oversize:
		oversize(w, fault.Bytes)
	}
}

// oversize writes a well-formed start of a list followed by padding, so a
// caller that reads it all before looking pays for all of it.
func oversize(w http.ResponseWriter, size int) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `[{"Id":"`)
	chunk := strings.Repeat("0", 4096)
	for written := 0; written < size; written += len(chunk) {
		if _, err := io.WriteString(w, chunk); err != nil {
			return
		}
	}
	_, _ = io.WriteString(w, `"}]`)
}

func noContent(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }

// image is every item's picture, with a validator.
func image(w http.ResponseWriter, r *http.Request) {
	const modified = "Fri, 01 May 2026 12:00:00 GMT"
	w.Header().Set("Last-Modified", modified)
	if r.Header.Get("If-Modified-Since") == modified {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = io.WriteString(w, "\x89PNG\r\n\x1a\n")
}

// queryNumber is zero for a parameter that is absent or no count.
func queryNumber(query url.Values, name string) int {
	n, err := strconv.Atoi(query.Get(name))
	if err != nil || n < 0 {
		return 0
	}
	return n
}
