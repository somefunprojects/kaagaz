// Package work counts the work one call of the host's UI thread does
// (Frame, Event): rows built or painted, items read, lines laid out. A
// test holds those counts flat as a review grows (R102: a frame's work
// does not grow with the number of files), which no load can make flake.
// Off (the default) each count is one atomic load.
package work

import "sync/atomic"

// The kinds of work counted.
const (
	Rows   = iota // composite rows built, list rows painted
	Items         // items read (for their height, their ticks, their shape, a build's pass)
	Shaped        // lines laid out (the shape cache asked)
	Build         // the review build's ticks: its slice bounds them (ui codeStep)
	kinds
)

// Names are the kinds' names, for messages.
var Names = [kinds]string{"rows", "items", "shaped lines", "build ticks"}

// Counts is one count per kind.
type Counts [kinds]int64

var (
	on    atomic.Bool
	now   [kinds]atomic.Int64
	most  [kinds]atomic.Int64
	depth atomic.Int32 // Calls in Calls: the host's call (embed's) holds the workspace's
)

// Add counts n of kind k in the call under way (UI goroutine).
func Add(k, n int) {
	if on.Load() {
		now[k].Add(int64(n))
	}
}

func nop() {}

// Call begins one UI call's counts; the function it returns ends them and
// keeps the most of each kind any call did. A Call inside another (the
// workspace's Frame inside the host's, which first runs what the host
// asked) counts as part of it.
func Call() func() {
	if !on.Load() {
		return nop
	}
	if depth.Add(1) > 1 {
		return func() { depth.Add(-1) }
	}
	for k := range now {
		now[k].Store(0)
	}
	return func() {
		for k := range now {
			if v := now[k].Load(); v > most[k].Load() {
				most[k].Store(v)
			}
		}
		depth.Add(-1)
	}
}

// Start turns counting on, the most forgotten (tests).
func Start() {
	for k := range most {
		most[k].Store(0)
	}
	on.Store(true)
}

// Stop turns counting off and returns the most of each kind one call did
// since Start.
func Stop() Counts {
	on.Store(false)
	var c Counts
	for k := range most {
		c[k] = most[k].Load()
	}
	return c
}
