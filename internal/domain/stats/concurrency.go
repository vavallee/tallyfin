package stats

import (
	"container/heap"
	"time"
)

// Interval is one stream from its start to its end, of a decision class.
type Interval struct {
	Start, End time.Time
	Class      string
}

// Peak is the most streams at once, and when that was first reached.
type Peak struct {
	Count int
	At    time.Time
}

// Level is the most streams at once during a bucket.
type Level struct {
	All     int
	Classes map[string]int
}

// Concurrency is what a Meter measured (L16).
type Concurrency struct {
	Peak    Peak
	Classes map[string]Peak
	Buckets []Level
}

// ends is a heap of the times at which running streams stop.
type ends []time.Time

func (e ends) Len() int           { return len(e) }
func (e ends) Less(i, j int) bool { return e[i].Before(e[j]) }
func (e ends) Swap(i, j int)      { e[i], e[j] = e[j], e[i] }
func (e *ends) Push(x any)        { *e = append(*e, x.(time.Time)) }
func (e *ends) Pop() any {
	old := *e
	last := old[len(old)-1]
	*e = old[:len(old)-1]
	return last
}

func (e *ends) stopBy(t time.Time) {
	for e.Len() > 0 && !(*e)[0].After(t) {
		heap.Pop(e)
	}
}

// Meter counts concurrent streams from intervals given in order of their
// start. It holds only those running, however many it is given.
type Meter struct {
	from    time.Time
	starts  []time.Time // of the buckets, ascending
	next    int         // the first bucket not yet entered
	all     ends
	classes map[string]*ends
	result  Concurrency
}

// NewMeter measures from a time on, in buckets beginning at starts.
func NewMeter(from time.Time, starts []time.Time) *Meter {
	m := &Meter{
		from: from, starts: starts, classes: map[string]*ends{},
		result: Concurrency{Classes: map[string]Peak{}, Buckets: make([]Level, len(starts))},
	}
	for i := range m.result.Buckets {
		m.result.Buckets[i].Classes = map[string]int{}
	}
	return m
}

// enter begins each bucket that starts by t with what is then running.
func (m *Meter) enter(t time.Time) {
	for m.next < len(m.starts) && !m.starts[m.next].After(t) {
		at := m.starts[m.next]
		m.all.stopBy(at)
		level := &m.result.Buckets[m.next]
		level.All = m.all.Len()
		for class, running := range m.classes {
			running.stopBy(at)
			level.Classes[class] = running.Len()
		}
		m.next++
	}
}

// Add counts a stream that starts no earlier than those before it.
func (m *Meter) Add(i Interval) {
	if i.Start.Before(m.from) {
		i.Start = m.from
	}
	if !i.End.After(i.Start) {
		return
	}
	m.enter(i.Start)
	running := m.classes[i.Class]
	if running == nil {
		running = &ends{}
		m.classes[i.Class] = running
	}
	for _, e := range []*ends{&m.all, running} {
		e.stopBy(i.Start)
		heap.Push(e, i.End)
	}
	if m.all.Len() > m.result.Peak.Count {
		m.result.Peak = Peak{m.all.Len(), i.Start}
	}
	if running.Len() > m.result.Classes[i.Class].Count {
		m.result.Classes[i.Class] = Peak{running.Len(), i.Start}
	}
	if m.next > 0 {
		level := &m.result.Buckets[m.next-1]
		level.All = max(level.All, m.all.Len())
		level.Classes[i.Class] = max(level.Classes[i.Class], running.Len())
	}
}

// Result is what was measured. No stream can be added after it.
func (m *Meter) Result() Concurrency {
	if len(m.starts) > 0 {
		m.enter(m.starts[len(m.starts)-1])
	}
	return m.result
}
