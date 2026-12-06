package ingest

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/vavallee/tallyfin/internal/redact"
)

// Rules say what is taken out of a session document before it is stored.
type Rules struct {
	KeepAddresses bool
	// ExcludedUsers are removed from AdditionalUsers.
	ExcludedUsers map[string]bool
}

// withheld are the members of a session that name other items than the one
// played, which may be in an excluded library, or hold more than the analysis
// reads (docs/ARCHITECTURE.md 4.3).
var withheld = []string{"NowPlayingQueue", "NowPlayingQueueFullItems", "NowViewingItem"}

// secretNames are the names of redact.Names a key may merely end with, as in
// smtp_password. The shortest names are matched whole.
var secretNames = func() (all []string) {
	for _, name := range redact.Names() {
		if len(name) > 3 {
			all = append(all, name)
		}
	}
	return all
}()

func secret(key string) bool {
	key = strings.ToLower(key)
	return slices.Contains(redact.Names(), key) || slices.ContainsFunc(secretNames, func(n string) bool {
		return strings.HasSuffix(key, n)
	})
}

// Clean returns a session document fit to store: without the device profile,
// what names other items, secrets by name and by look, NUL characters (which
// PostgreSQL does not store), and, as the rules say, addresses and excluded
// users. Keys come out in order, so equal documents are equal bytes.
func Clean(raw json.RawMessage, rules Rules) (json.RawMessage, error) {
	doc, err := object(raw)
	if err != nil {
		return nil, err
	}
	for _, key := range withheld {
		delete(doc, key)
	}
	if capabilities, ok := doc["Capabilities"].(map[string]any); ok {
		delete(capabilities, "DeviceProfile")
	}
	if !rules.KeepAddresses {
		delete(doc, "RemoteEndPoint")
	}
	if users, ok := doc["AdditionalUsers"].([]any); ok {
		doc["AdditionalUsers"] = slices.DeleteFunc(users, func(u any) bool {
			user, _ := u.(map[string]any)
			id, _ := user["UserId"].(string)
			return rules.ExcludedUsers[id]
		})
	}
	return json.Marshal(scrub(doc, true))
}

// WithoutNUL returns raw with no NUL character in any string, which is how a
// client could otherwise stop every write.
func WithoutNUL(raw json.RawMessage) (json.RawMessage, error) {
	if !bytes.Contains(raw, []byte(`\u0000`)) {
		return raw, nil
	}
	doc, err := object(raw)
	if err != nil {
		return nil, err
	}
	return json.Marshal(scrub(doc, false))
}

func object(raw json.RawMessage) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var doc map[string]any
	if err := decoder.Decode(&doc); err != nil {
		return nil, err
	}
	if doc == nil || decoder.More() {
		return nil, errors.New("a session is one JSON object")
	}
	return doc, nil
}

// scrub removes NUL characters and, when secrets is set, secrets.
func scrub(v any, secrets bool) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, value := range v {
			if key = noNUL(key); !secrets || !secret(key) {
				out[key] = scrub(value, secrets)
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, value := range v {
			out[i] = scrub(value, secrets)
		}
		return out
	case string:
		v = noNUL(v)
		// A title is left alone; a link or a header may carry a credential.
		if secrets && (strings.Contains(v, "://") || strings.Contains(v, "=")) {
			return redact.String(v)
		}
		return v
	}
	return v
}

func noNUL(s string) string { return strings.ReplaceAll(s, "\x00", "") }
