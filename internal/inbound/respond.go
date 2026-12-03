package inbound

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPageSize = 50
	maxPageSize     = 500
)

// FieldError locates one bad input.
type FieldError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Problem is an error to send to the caller as an RFC 9457 document. Code is
// the stable identifier; Detail is prose and must hold no internal text.
type Problem struct {
	Status int
	Code   string
	Detail string
	Errors []FieldError
	// RetryAfter, when set, is sent as the Retry-After header.
	RetryAfter time.Duration
}

func (p *Problem) Error() string { return p.Code }

type problemDocument struct {
	Type      string       `json:"type"`
	Title     string       `json:"title"`
	Status    int          `json:"status"`
	Detail    string       `json:"detail,omitempty"`
	Code      string       `json:"code"`
	RequestID string       `json:"requestId"`
	Errors    []FieldError `json:"errors,omitempty"`
}

func tooLarge() *Problem {
	return &Problem{Status: http.StatusRequestEntityTooLarge, Code: "body_too_large", Detail: "The request body is too large."}
}

// problemFor chooses what to tell the caller, and reports whether err is one
// nobody planned for.
func problemFor(ctx context.Context, err error) (*Problem, bool) {
	var problem *Problem
	var overCap *http.MaxBytesError
	switch {
	case errors.As(err, &problem):
		return problem, false
	case errors.As(err, &overCap):
		return tooLarge(), false
	case errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil:
		return &Problem{Status: http.StatusServiceUnavailable, Code: "deadline_exceeded", Detail: "The request took too long."}, true
	}
	return &Problem{
		Status: http.StatusInternalServerError, Code: "internal_error",
		Detail: "The request could not be completed. Quote the request id when reporting this.",
	}, true
}

// fail answers with the problem for err. The text of an unplanned error is
// logged, never sent.
func (rt *Router) fail(w http.ResponseWriter, r *http.Request, err error) {
	problem, unplanned := problemFor(r.Context(), err)
	if unplanned {
		rt.cfg.Logger.Error("request failed", "request_id", RequestID(r.Context()),
			"method", r.Method, "path", r.URL.Path, "error", err)
	}
	if started(w) != 0 {
		return // the status line has gone; appending would corrupt the body
	}
	if problem.RetryAfter > 0 {
		w.Header().Set("Retry-After", retryAfterSeconds(problem.RetryAfter))
	}
	writeErr := write(w, problem.Status, "application/problem+json", problemDocument{
		Type: "about:blank", Title: http.StatusText(problem.Status), Status: problem.Status,
		Detail: problem.Detail, Code: problem.Code, RequestID: RequestID(r.Context()), Errors: problem.Errors,
	})
	if writeErr != nil {
		rt.cfg.Logger.Debug("response not written", "request_id", RequestID(r.Context()), "error", writeErr)
	}
}

func (rt *Router) refuse(status int, code string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rt.fail(w, r, &Problem{Status: status, Code: code})
	}
}

func write(w http.ResponseWriter, status int, contentType string, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, err = w.Write(append(body, '\n'))
	return err
}

// WriteJSON sends v with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) error {
	return write(w, status, "application/json", v)
}

// DecodeJSON reads one JSON value from the body into v, refusing unknown
// fields and anything after the value.
func DecodeJSON(r *http.Request, v any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(v)
	if err == nil {
		if err = decoder.Decode(&struct{}{}); errors.Is(err, io.EOF) {
			return nil
		}
	}
	var overCap *http.MaxBytesError
	if errors.As(err, &overCap) {
		return tooLarge()
	}
	return &Problem{Status: http.StatusBadRequest, Code: "invalid_body", Detail: "The body is not the JSON this request takes."}
}

// List is the one envelope for a list.
type List[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor,omitempty"`
}

// NewList wraps items; nil becomes an empty array.
func NewList[T any](items []T, nextCursor string) List[T] {
	if items == nil {
		items = []T{}
	}
	return List[T]{Items: items, NextCursor: nextCursor}
}

// EncodeCursor makes an opaque cursor from the position a page ended at.
func EncodeCursor[T any](position T) (string, error) {
	body, err := json.Marshal(position)
	return base64.RawURLEncoding.EncodeToString(body), err
}

// DecodeCursor reads a cursor. The caller can write any position, so what a
// caller may see must never depend on it.
func DecodeCursor[T any](cursor string) (position T, err error) {
	body, err := base64.RawURLEncoding.DecodeString(cursor)
	if err == nil {
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.DisallowUnknownFields()
		err = decoder.Decode(&position)
	}
	if err != nil {
		return position, &Problem{Status: http.StatusBadRequest, Code: "invalid_cursor", Detail: "The cursor is not one this list gave."}
	}
	return position, nil
}

// Page is which part of a list a request asks for.
type Page struct {
	Limit  int
	Cursor string
}

// PageRequest reads limit and cursor. A parameter that is not those or in
// filters, is repeated or is out of range is refused, never ignored or
// corrected.
func PageRequest(r *http.Request, filters ...string) (Page, error) {
	query := r.URL.Query()
	page := Page{Limit: defaultPageSize, Cursor: query.Get("cursor")}
	var bad []FieldError
	reject := func(name, message string) {
		bad = append(bad, FieldError{Field: "?" + name, Code: "invalid_parameter", Message: message})
	}
	for name, values := range query {
		switch {
		case name != "limit" && name != "cursor" && !slices.Contains(filters, name):
			reject(name, "this endpoint does not accept it")
		case len(values) > 1 && !slices.Contains(filters, name):
			reject(name, "given more than once")
		case name == "limit":
			n, err := strconv.Atoi(values[0])
			if err != nil || n < 1 || n > maxPageSize {
				reject(name, "must be a number from 1 to "+strconv.Itoa(maxPageSize))
			}
			page.Limit = n
		}
	}
	if len(bad) > 0 {
		slices.SortFunc(bad, func(a, b FieldError) int { return strings.Compare(a.Field, b.Field) })
		return Page{}, &Problem{Status: http.StatusBadRequest, Code: "invalid_parameter", Errors: bad}
	}
	return page, nil
}
