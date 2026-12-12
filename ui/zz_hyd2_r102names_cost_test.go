package ui

import (
	"testing"
	"time"
)

// TestZZHyd2R102NamesFrameMarkCost: noteFrame + enterUI on every Frame/Event
// invokes runtime.Stack twice via goid() and locks/mutates the uiIn map,
// adding more than a few microseconds per frame.
func TestZZHyd2R102NamesFrameMarkCost(t *testing.T) {
	w := &Workspace{}
	w.noteFrame()
	const iters = 2000
	var bestNs int64
	for round := range 5 {
		start := time.Now()
		for range iters {
			w.noteFrame()
			leave := w.enterUI()
			leave()
		}
		ns := time.Since(start).Nanoseconds() / iters
		if round == 0 || ns < bestNs {
			bestNs = ns
		}
	}
	t.Logf("best noteFrame + enterUI/leave: %d ns/op (allocs: %.0f)", bestNs, testing.AllocsPerRun(100, func() {
		w.noteFrame()
		leave := w.enterUI()
		leave()
	}))
	if bestNs > 2000 {
		t.Fatalf("per-frame UI mark overhead = %d ns (> 2 µs); noteFrame+enterUI calls runtime.Stack twice and locks/mutates uiIn map on every Frame", bestNs)
	}
}
