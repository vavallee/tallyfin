package inbound

import "time"

// Limit allows an account a number of calls to one route in a period. The zero
// Limit allows any number.
type Limit struct {
	Requests int
	Per      time.Duration
}
