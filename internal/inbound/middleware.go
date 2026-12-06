package inbound

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"regexp"
	"runtime/debug"
	"strings"
)

type contextKey int

const (
	requestIDKey contextKey = iota
	clientKey
	subjectKey
	principalKey
)

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// RequestID returns the id of the request ctx belongs to.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

// statusWriter remembers whether, and with what status, a response started.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(status int) {
	if s.status == 0 {
		s.status = status
	}
	s.ResponseWriter.WriteHeader(status)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the connection.
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func started(w http.ResponseWriter) int {
	if s, ok := w.(*statusWriter); ok {
		return s.status
	}
	return 0
}

// requestID keeps a well-formed X-Request-Id or makes one.
func (rt *Router) requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if !requestIDPattern.MatchString(id) {
			id = rand.Text()
		}
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(&statusWriter{ResponseWriter: w}, r.WithContext(context.WithValue(r.Context(), requestIDKey, id)))
	})
}

// hostName is a Host value reduced to what the allowlist compares.
func hostName(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	return strings.ToLower(strings.TrimSuffix(host, "."))
}

// host refuses a name this server was not told about, which defeats DNS
// rebinding while nothing else would stop the request (B34).
func (rt *Router) host(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !rt.hostAllowed(r) {
			rt.fail(w, r, &Problem{
				Status: http.StatusMisdirectedRequest, Code: "host_not_allowed",
				Detail: "This server does not answer to that host name. " +
					"Set TALLYFIN_PUBLIC_URL, or add the name to TALLYFIN_ALLOWED_HOSTS.",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (rt *Router) hostAllowed(r *http.Request) bool {
	if rt.match(r).AnyHost || rt.cfg.CredentialLess != nil && !rt.cfg.CredentialLess(r.Context()) {
		return true
	}
	// X-Forwarded-Host is only still here if a trusted proxy sent it.
	forwarded := lastValue(r.Header, "X-Forwarded-Host")
	return rt.hosts[hostName(r.Host)] && (forwarded == "" || rt.hosts[hostName(forwarded)])
}

// recoverPanics turns a panic into a problem document and a log line.
func (rt *Router) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			value := recover()
			if value == nil {
				return
			}
			if err, ok := value.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(value) // net/http's way to abandon a response
			}
			rt.cfg.Logger.Error("stack of a panic", "request_id", RequestID(r.Context()), "stack", string(debug.Stack()))
			rt.fail(w, r, fmt.Errorf("panic: %v", value))
		}()
		next.ServeHTTP(w, r)
	})
}

const (
	contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
		"connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; " +
		"frame-ancestors 'none'"
	permissionsPolicy = "accelerometer=(), camera=(), display-capture=(), geolocation=(), gyroscope=(), " +
		"magnetometer=(), microphone=(), midi=(), payment=(), usb=()"
)

func (rt *Router) securityHeaders(next http.Handler) http.Handler {
	headers := map[string]string{
		"Content-Security-Policy":      contentSecurityPolicy,
		"Permissions-Policy":           permissionsPolicy,
		"X-Content-Type-Options":       "nosniff",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "same-origin",
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Cache-Control":                "no-store",
	}
	if rt.cfg.HSTS {
		headers["Strict-Transport-Security"] = "max-age=31536000"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for name, value := range headers {
			w.Header().Set(name, value)
		}
		next.ServeHTTP(w, r)
	})
}

func (rt *Router) bodyCap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := rt.match(r).BodyCap
		if limit == 0 {
			limit = DefaultBodyCap
		}
		if r.ContentLength > limit {
			rt.fail(w, r, tooLarge())
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}

// contentType requires JSON of any body. A page on another origin cannot send
// it without a preflight, which nothing here answers.
func (rt *Router) contentType(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if carriesBody(r) {
			mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || mediaType != "application/json" {
				rt.fail(w, r, &Problem{
					Status: http.StatusUnsupportedMediaType, Code: "unsupported_media_type",
					Detail: "The request body must be application/json.",
				})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func carriesBody(r *http.Request) bool {
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return r.ContentLength != 0 || r.Header.Get("Content-Type") != ""
	}
	return false
}

func (rt *Router) deadline(route Route, next http.Handler) http.Handler {
	if route.Stream {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), rt.cfg.Deadline)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// Annotate adds to what the audit event of this request will say. Zero fields
// leave what is there. It does nothing on a route that is not audited.
func Annotate(ctx context.Context, s Subject) {
	noted, ok := ctx.Value(subjectKey).(*Subject)
	if !ok {
		return
	}
	noted.AccountID = cmp.Or(s.AccountID, noted.AccountID)
	noted.Method = cmp.Or(s.Method, noted.Method)
	noted.Target = cmp.Or(s.Target, noted.Target)
}

// audit reports each call to a route that declares an action, including one
// that panicked.
func (rt *Router) audit(route Route, next http.Handler) http.Handler {
	action := route.Audit
	if action == "" || rt.cfg.Audit == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status := http.StatusInternalServerError
		subject := &Subject{}
		r = r.WithContext(context.WithValue(r.Context(), subjectKey, subject))
		defer func() {
			rt.cfg.Audit(context.WithoutCancel(r.Context()), AuditEvent{
				Action: action, Status: status, RequestID: RequestID(r.Context()), Client: ClientFrom(r.Context()),
				Subject: *subject,
			})
		}()
		next.ServeHTTP(w, r)
		if status = started(w); status == 0 {
			status = http.StatusOK
		}
	})
}
