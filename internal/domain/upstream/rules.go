package upstream

import "time"

func Classify(Answer, time.Time) Verdict { return Verdict{} }

func RetryDelay(int, time.Duration, float64) time.Duration { return 0 }

func (*Breaker) Allow(time.Time) bool                  { return true }
func (*Breaker) Success()                              {}
func (*Breaker) Failure(Policy, time.Time)             {}
func (*Breaker) Abandon()                              {}
func (Breaker) State(time.Time) BreakerState           { return Closed }
func PolicyFor(string, []byte, uint16) (Policy, error) { return Policy{}, nil }
