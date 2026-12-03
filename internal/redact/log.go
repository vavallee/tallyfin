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

const maskedName = "[masked]"

// secretKey matches a log or object key that names a credential. Its whole
// value is replaced. Identifiers such as session_id and token_id do not match.
var secretKey = regexp.MustCompile(`(?i)(token|secret|password|passwd|api[_-]?key|authorization|cookie|credential|keyring|private[_-]?key|session[_-]?key|database[_-]?url)s?$|^pw$`)

// Option changes what a logger hides.
type Option func(*options)

type options struct{ maskUsernames bool }

// MaskUsernames hides the value of every field that names a user.
// Names inside a message or an error's text are not found.
func MaskUsernames() Option { return func(o *options) { o.maskUsernames = true } }

// usernameKey matches a field naming a user, such as username or
// jellyfin_user, and not user_id. nameKey is what names the user inside a
// group or object that is already about one.
var (
	usernameKey = regexp.MustCompile(`(?i)^(\w*_)?user(_?name)?s?$`)
	nameKey     = regexp.MustCompile(`(?i)^(display_?)?name$`)
)

// masked reports whether the switch hides this field.
func (o options) masked(key string, groups []string) bool {
	return o.maskUsernames && (usernameKey.MatchString(key) ||
		nameKey.MatchString(key) && slices.ContainsFunc(groups, usernameKey.MatchString))
}

// NewLogger returns the process logger: JSON lines with secrets removed from
// the message and every field.
func NewLogger(w io.Writer, level slog.Leveler, opts ...Option) *slog.Logger {
	var o options
	for _, apply := range opts {
		apply(&o)
	}
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: o.attr}))
}

// attr sees each field with the names of the groups it is in; a secret name on
// any of them hides the value.
func (o options) attr(groups []string, a slog.Attr) slog.Attr {
	if o.masked(a.Key, groups) {
		return slog.String(a.Key, maskedName)
	}
	if secretKey.MatchString(a.Key) || slices.ContainsFunc(groups, secretKey.MatchString) {
		return slog.String(a.Key, placeholder)
	}
	switch a.Value.Kind() {
	case slog.KindString:
		a.Value = slog.StringValue(String(a.Value.String()))
	case slog.KindAny:
		a.Value = o.anyValue(a.Value.Any())
	}
	return a
}

// anyValue redacts a value of any other type. It is looked at in the form the
// JSON handler would write it, and passed on unchanged if nothing is secret.
func (o options) anyValue(v any) slog.Value {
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
	cleaned := o.walk(decoded)
	if reflect.DeepEqual(cleaned, decoded) {
		return slog.AnyValue(v)
	}
	return slog.AnyValue(cleaned)
}

// walk returns a redacted copy of a decoded JSON value.
func (o options) walk(v any) any {
	switch typed := v.(type) {
	case string:
		return String(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = o.walk(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			if secretKey.MatchString(key) {
				out[key] = placeholder
				continue
			}
			if o.masked(key, nil) {
				out[key] = maskedName
				continue
			}
			out[key] = o.walk(item)
		}
		return out
	}
	return v
}
