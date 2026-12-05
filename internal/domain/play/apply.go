package play

import "time"

// DefaultSettings are the defaults of docs/SCOPE.md 5.2.
func DefaultSettings() Settings { return Settings{} }

// Apply is the lifecycle of plays on one server: what the state becomes when in
// happens at now, and which plays changed. It does not modify state.
func Apply(state State, in Input, now time.Time, settings Settings) (State, []Event) {
	return state, nil
}
