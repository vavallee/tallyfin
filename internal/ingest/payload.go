package ingest

import (
	"encoding/json"
	"errors"
)

// Rules say what is taken out of a session document before it is stored.
type Rules struct {
	KeepAddresses bool
	// ExcludedUsers are removed from AdditionalUsers.
	ExcludedUsers map[string]bool
}

// Clean returns a session document fit to store.
func Clean(raw json.RawMessage, rules Rules) (json.RawMessage, error) {
	return nil, errors.New("not implemented")
}
