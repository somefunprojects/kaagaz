package history

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
)

// TestZZSimrevMarkerRestampBetweenAddAndRecord replays a race that remains in
// the fixed humanBot.step (sim_test.go:265-277) whenever a concurrent commit
// crosses buffer's restampEvery (1024) boundary between AddMarker and
// w.b.Snapshot().Markers().Stamp(mk.ID).
//
// AddMarker stamps the marker at rev 1023 and publishes that snapshot. A
// concurrent reader taking s := w.b.Snapshot() sees rev 1023 with the marker
// and waits on w.mu in checkMarkers. Before humanBot reads Stamp(mk.ID), an
// agent commits rev 1024 (Apply commits and launches maybeRestamp before
// blocking on w.mu in onApply), and maybeRestamp (which only takes b.mu)
// rewrites mk's stamp in b.cur to rev 1024 with its shifted offsets.
// humanBot then records {rev: 1024, shiftedMark} in w.markers instead of the
// creation stamp at rev 1023, causing checkMarkers on the rev-1023 snapshot
// to fail with a model mismatch.
func TestZZSimrevMarkerRestampBetweenAddAndRecord(t *testing.T) {
	w := newWorld(0, time.Now)
	reader := checker{w: w, text: w.init}

	// Advance to rev 1023 with zero markers so maybeRestamp has not run yet
	// (lastRestamp == 0, restampEvery == 1024).
	for range 1023 {
		s := w.b.Snapshot()
		n := s.Text().Len()
		cs, err := change.New(n, change.Replace{Start: n, End: n, Text: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.b.Apply(buffer.Tx{Actor: agentA, Base: s.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
	}

	s1023Before := w.b.Snapshot()
	if s1023Before.Rev() != 1023 {
		t.Fatalf("rev = %d, want 1023", s1023Before.Rev())
	}
	start := s1023Before.Text().LineStart(1)
	end0 := s1023Before.Text().LineEnd(0)

	cs1024, err := change.New(s1023Before.Text().Len(), change.Replace{Start: end0, End: end0, Text: " // 3"})
	if err != nil {
		t.Fatal(err)
	}

	var snap1023 *buffer.Snapshot
	var mkID marker.ID
	var restampTimedOut bool
	applyDone := make(chan error, 1)

	hb := &humanBot{
		w: w,
		c: checker{w: w, text: w.init},
		afterAddMarker: func() {
			// A concurrent checker takes its snapshot right after AddMarker
			// (at rev 1023, containing the new marker) before waiting on w.mu.
			snap1023 = w.b.Snapshot()
			for _, m := range snap1023.Markers().Stamps() {
				mkID = m.ID
			}

			// An agent commits rev 1024 before humanBot reads Stamp(mk.ID).
			// Apply commits rev 1024 and spawns maybeRestamp before blocking
			// on w.mu in onApply.
			go func() {
				_, err := w.b.Apply(buffer.Tx{Actor: agentB, Base: s1023Before.Rev(), Changes: cs1024})
				applyDone <- err
			}()

			// Wait for maybeRestamp (which only takes b.mu) to restamp mkID to 1024.
			deadline := time.Now().Add(5 * time.Second)
			for {
				if rev, _, ok := w.b.Snapshot().Markers().Stamp(mkID); ok && rev == 1024 {
					return
				}
				if time.Now().After(deadline) {
					restampTimedOut = true
					return
				}
				time.Sleep(time.Millisecond)
			}
		},
	}

	r := validMarkerRand(t, s1023Before.Text().Len(), start)
	if err := hb.step(r); err != nil {
		t.Fatalf("human step: %v", err)
	}
	if snap1023 == nil {
		t.Fatal("afterAddMarker did not run (AddMarker returned an error)")
	}
	if err := <-applyDone; err != nil {
		t.Fatal(err)
	}
	if restampTimedOut {
		t.Fatal("maybeRestamp did not restamp marker at rev 1024 within 5s")
	}
	if snap1023.Rev() != 1023 {
		t.Fatalf("snap1023 rev = %d, want 1023", snap1023.Rev())
	}

	// The reader that snapshotted at rev 1023 right after AddMarker now
	// acquires w.mu and runs checkMarkers; it must agree with the model.
	if err := reader.checkMarkers(snap1023, "reader"); err != nil {
		t.Errorf("checkMarkers on rev-1023 snapshot after rev-1024 restamp: %v", err)
	}
	if err := reader.check("reader"); err != nil {
		t.Errorf("reader check at head after rev-1024 restamp: %v", err)
	}
}

// validMarkerRand finds a rand whose first humanBot.step is a marker op
// starting at target with a valid OnDelete mode (0 or 1; sim_test.go draws
// r.IntN(3) which fails AddMarker with ErrSpec when 2).
func validMarkerRand(t *testing.T, n, target int) *rand.Rand {
	t.Helper()
	for seed := range uint64(5_000_000) {
		r := rand.New(rand.NewPCG(seed, 0))
		if op := r.IntN(100); op < 9 || op >= 11 {
			continue
		}
		if r.IntN(n+1) != target {
			continue
		}
		_ = r.IntN(20) // End delta
		_ = r.IntN(2)  // Layer
		_ = r.IntN(4)  // Stick
		if r.IntN(3) < 2 {
			return rand.New(rand.NewPCG(seed, 0))
		}
	}
	t.Fatalf("no seed adds valid marker at %d of %d", target, n)
	return nil
}
