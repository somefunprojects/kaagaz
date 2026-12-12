package history

import (
	"math/rand/v2"
	"runtime"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// Restates TestSimflakeMarkerCheckedBeforeRecorded and TestSimflakeMarkerStampedLate
// (zz_simflake_markermodel_test.go): those tests inlined the old unlocked, late-stamped
// humanBot code and asserted that it failed. These tests exercise the fixed humanBot.step
// under the same setup and forced interleavings.

// TestSimflakeRestatedMarkerCheckedBeforeRecorded verifies that a checker taking
// a snapshot right after AddMarker waits on w.mu until humanBot records the marker,
// so the marker set and model never disagree.
func TestSimflakeRestatedMarkerCheckedBeforeRecorded(t *testing.T) {
	w := newWorld(0, time.Now)
	reader := checker{w: w, text: w.init}
	s0 := w.b.Snapshot()
	start := s0.Text().LineStart(1)

	added, snapped := make(chan struct{}), make(chan struct{})
	hb := &humanBot{
		w: w,
		c: checker{w: w, text: w.init},
		afterAddMarker: func() {
			close(added)
			<-snapped
		},
	}

	r := markerRand(t, s0.Text().Len(), start)
	done := make(chan error, 1)
	go func() {
		done <- hb.step(r)
	}()

	<-added
	s := w.b.Snapshot()
	if s.Markers().Len() != 1 {
		close(snapped)
		t.Fatalf("snapshot after AddMarker has %d markers, want 1", s.Markers().Len())
	}

	checkStarted := make(chan struct{})
	checkDone := make(chan error, 1)
	go func() {
		close(checkStarted)
		checkDone <- reader.checkMarkers(s, "reader")
	}()
	<-checkStarted
	select {
	case err := <-checkDone:
		close(snapped)
		t.Fatalf("checkMarkers completed while afterAddMarker held w.mu (err=%v)", err)
	case <-time.After(20 * time.Millisecond):
	}

	close(snapped)
	if err := <-checkDone; err != nil {
		t.Fatalf("checked between AddMarker and recording it: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("human step: %v", err)
	}
	if err := reader.check("reader"); err != nil {
		t.Fatalf("after recording: %v", err)
	}
}

// TestSimflakeRestatedMarkerStampedLate verifies that when an agent commits
// between AddMarker and humanBot reading the marker's stamp, humanBot still
// records the stamp revision from the buffer rather than the newer head revision.
func TestSimflakeRestatedMarkerStampedLate(t *testing.T) {
	w := newWorld(0, time.Now)
	reader := checker{w: w, text: w.init}
	s0 := w.b.Snapshot()
	start := s0.Text().LineStart(1)
	end0 := s0.Text().LineEnd(0)

	cs, err := change.New(s0.Text().Len(), change.Replace{Start: end0, End: end0, Text: " // 3"})
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	hb := &humanBot{
		w: w,
		c: checker{w: w, text: w.init},
		afterAddMarker: func() {
			// Apply commits rev 1 to Snapshot() before blocking on w.mu in onApply.
			go func() {
				_, err := w.b.Apply(buffer.Tx{Actor: agentB, Base: s0.Rev(), Changes: cs})
				done <- err
			}()
			for deadline := time.Now().Add(5 * time.Second); w.b.Snapshot().Rev() != 1; runtime.Gosched() {
				if time.Now().After(deadline) {
					t.Fatal("agent commit never became visible")
				}
			}
		},
	}

	r := markerRand(t, s0.Text().Len(), start)
	if err := hb.step(r); err != nil {
		t.Fatalf("human step: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := reader.check("reader"); err != nil {
		t.Fatalf("reader check after concurrent commit: %v", err)
	}

	w.mu.Lock()
	if len(w.markers) != 1 {
		w.mu.Unlock()
		t.Fatalf("recorded %d markers, want 1", len(w.markers))
	}
	for id, sm := range w.markers {
		if sm.rev != s0.Rev() {
			w.mu.Unlock()
			t.Fatalf("recorded stamp rev %d, want %d", sm.rev, s0.Rev())
		}
		if got, ok := w.b.Snapshot().Marker(id); !ok || got.Start != start+5 {
			w.mu.Unlock()
			t.Fatalf("buffer: Marker = %+v,%v; want start %d", got, ok, start+5)
		}
	}
	w.mu.Unlock()
}

// markerRand finds a rand whose first humanBot.step is a marker op (op 9..10)
// starting at target in a text of n bytes (target must be a rune start) with
// a valid OnDelete mode (< 2).
func markerRand(t *testing.T, n, target int) *rand.Rand {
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
	t.Fatalf("no seed adds marker at %d of %d", target, n)
	return nil
}
