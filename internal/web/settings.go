package web

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"

	"github.com/vavallee/tallyfin/internal/audit"
	"github.com/vavallee/tallyfin/internal/inbound"
	"github.com/vavallee/tallyfin/internal/settings"
)

// settingResponse is a setting without a secret's value: it has Configured
// instead, and the others have Value.
type settingResponse struct {
	Key        string        `json:"key"`
	Type       settings.Kind `json:"type"`
	Value      any           `json:"value,omitempty"`
	Configured *bool         `json:"configured,omitempty"`
}

func (d Deps) listSettings(w http.ResponseWriter, r *http.Request) error {
	all, err := d.Settings.List(r.Context())
	if err != nil {
		return err
	}
	items := make([]settingResponse, len(all))
	for i, item := range all {
		items[i] = settingResponse{Key: item.Key, Type: item.Kind, Value: item.Value}
		if item.Kind == settings.Secret {
			items[i].Value, items[i].Configured = nil, &item.Configured
		}
	}
	return inbound.WriteJSON(w, http.StatusOK, inbound.NewList(items, ""))
}

// patchSettings changes the settings the body names and answers with all.
func (d Deps) patchSettings(w http.ResponseWriter, r *http.Request) error {
	var patch map[string]json.RawMessage
	if err := inbound.DecodeJSON(r, &patch); err != nil {
		return err
	}
	changed, err := d.Settings.Patch(r.Context(), patch)
	if err != nil {
		return settingsProblem(err)
	}
	// The audit event names the keys and never a value.
	names := map[string]string{}
	for _, key := range changed {
		names[key] = ""
	}
	inbound.Annotate(r.Context(), inbound.Subject{Target: audit.SettingsChanged(audit.Event{}, names).Target})
	return d.listSettings(w, r)
}

func settingsProblem(err error) error {
	var invalid *settings.Invalid
	if !errors.As(err, &invalid) {
		return err
	}
	problem := &inbound.Problem{Status: http.StatusBadRequest, Code: "validation_failed", Detail: "Nothing was changed."}
	for _, key := range slices.Sorted(maps.Keys(invalid.Fields)) {
		problem.Errors = append(problem.Errors, inbound.FieldError{Field: key, Code: "invalid", Message: invalid.Fields[key]})
	}
	return problem
}
