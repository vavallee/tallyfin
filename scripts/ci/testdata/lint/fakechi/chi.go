// Package chi stands in for the router, so the fixtures need no download.
package chi

// Mux stands in for the router type.
type Mux struct{}

// NewRouter stands in for the constructor.
func NewRouter() *Mux { return &Mux{} }
