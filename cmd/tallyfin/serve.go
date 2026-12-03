package main

import "context"

// component is one part of the service. start returns once it is running.
type component struct {
	name  string
	start func(context.Context) error
	stop  func(context.Context) error
}

type parts struct{ database, jobs, ingest, http component }

func lifecycle(context.Context, parts, <-chan error) error { return nil }
