package inbound_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/vavallee/tallyfin/internal/inbound"
)

type position struct {
	At int64 `json:"at"`
	ID int64 `json:"id"`
}

func TestCursor_RoundTripAndRefusal(t *testing.T) {
	want := position{At: 12, ID: 3}

	encoded, err := inbound.EncodeCursor(want)
	got, decodeErr := inbound.DecodeCursor[position](encoded)

	if err != nil || decodeErr != nil || got != want {
		t.Errorf("round trip = %+v, %v, %v", got, err, decodeErr)
	}
	for _, bad := range []string{"!!!", "bm90IGpzb24", "eyJvdGhlciI6MX0"} { // the last is {"other":1}
		var problem *inbound.Problem
		if _, err := inbound.DecodeCursor[position](bad); !errors.As(err, &problem) || problem.Code != "invalid_cursor" {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestList_EmptyIsAnArray(t *testing.T) {
	body, err := json.Marshal(inbound.NewList[int](nil, ""))

	if err != nil || string(body) != `{"items":[]}` {
		t.Errorf("list = %s, %v", body, err)
	}
}

func page(query string, allowed ...string) (inbound.Page, error) {
	return inbound.PageRequest(httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x"+query, nil), allowed...)
}

func TestPageRequest(t *testing.T) {
	defaults, err1 := page("")
	given, err2 := page("?limit=500&cursor=abc&type=movie", "type")

	if err1 != nil || defaults != (inbound.Page{Limit: 50}) {
		t.Errorf("defaults = %+v, %v", defaults, err1)
	}
	if err2 != nil || given != (inbound.Page{Limit: 500, Cursor: "abc"}) {
		t.Errorf("given = %+v, %v", given, err2)
	}
}

func TestPageRequest_RefusesRatherThanCorrects(t *testing.T) {
	for query, field := range map[string]string{
		"?limit=0": "?limit", "?limit=501": "?limit", "?limit=ten": "?limit", "?limt=10": "?limt",
		"?limit=1&limit=2": "?limit",
	} {
		_, err := page(query)

		var problem *inbound.Problem
		if !errors.As(err, &problem) || problem.Status != http.StatusBadRequest ||
			problem.Code != "invalid_parameter" || len(problem.Errors) != 1 || problem.Errors[0].Field != field {
			t.Errorf("%s: %v %+v", query, err, problem)
		}
	}
}
