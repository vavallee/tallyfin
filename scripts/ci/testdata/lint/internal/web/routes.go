// Package web must declare routes in the table, not register them itself.
package web

import (
	"net/http"

	"github.com/go-chi/chi/v5" // want "depguard"
)

var (
	_ = chi.NewRouter
	_ = http.NewServeMux      // want "forbidigo"
	_ = http.HandleFunc       // want "forbidigo"
	_ = http.Handle           // want "forbidigo"
	_ = http.DefaultServeMux  // want "forbidigo"
	_ = &http.ServeMux{}      // want "forbidigo"
	_ = http.HandlerFunc(nil) // a handler is not a registration
)
