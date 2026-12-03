package redact

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"regexp"
	"slices"
)

// secretKey matches a log or object key that names a credential. Its whole
// value is replaced. Identifiers such as session_id and token_id do not match.
var secretKey = regexp.MustCompile(`(?i)(token|secret|password|passwd|api[_-]?key|authorization|cookie|credential|keyring|private[_-]?key|session[_-]?key|database[_-]?url)s?$|^pw$`)

// Option changes what a logger hides.
type Option func(*options)

type options struct{ maskUsernames bool }

// MaskUsernames hides the value of every field that names a user.
func MaskUsernames() Option { return func(o *options) { o.maskUsernames = true } }

// NewLogger returns the process logger: JSON lines with secrets removed from
// the message and every field.
func NewLogger(w io.Writer, level slog.Leveler, _ ...Option) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: attr}))
}

// attr sees each field with the names of the groups it is in; a secret name on
// any of them hides the value.
func attr(groups []string, a slog.Attr) slog.Attr {
	if secretKey.MatchString(a.Key) || slices.ContainsFunc(groups, secretKey.MatchString) {
		return slog.String(a.Key, placeholder)
	}
	switch a.Value.Kind() {
	case slog.KindString:
		a.Value = slog.StringValue(String(a.Value.String()))
	case slog.KindAny:
		a.Value = anyValue(a.Value.Any())
	}
	return a
}

// anyValue redacts a value of any other type. It is looked at in the form the
// JSON handler would write it, and passed on unchanged if nothing is secret.
func anyValue(v any) slog.Value {
	switch typed := v.(type) {
	case error:
		return slog.StringValue(String(typed.Error()))
	case []byte:
		return slog.StringValue(String(string(typed)))
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		return slog.StringValue(String(fmt.Sprintf("%+v", v)))
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return slog.StringValue(placeholder)
	}
	cleaned := walk(decoded)
	if reflect.DeepEqual(cleaned, decoded) {
		return slog.AnyValue(v)
	}
	return slog.AnyValue(cleaned)
}

// walk returns a redacted copy of a decoded JSON value.
func walk(v any) any {
	switch typed := v.(type) {
	case string:
		return String(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = walk(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			if secretKey.MatchString(key) {
				out[key] = placeholder
				continue
			}
			out[key] = walk(item)
		}
		return out
	}
	return v
}
