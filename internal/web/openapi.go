package web

import (
	_ "embed"
	"encoding/json"
	"net/http"

	"github.com/vavallee/tallyfin/internal/inbound"
)

// openapiDocument is written by hand and checked against the route table and
// the handlers' responses by the tests (B42).
//
//go:embed openapi.json
var openapiDocument []byte

func openAPI(w http.ResponseWriter, _ *http.Request) error {
	return inbound.WriteJSON(w, http.StatusOK, json.RawMessage(openapiDocument))
}
