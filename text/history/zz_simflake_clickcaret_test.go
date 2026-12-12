package history

import (
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// TestSimflakeClickBeforeSubscriber replays, in a fixed order, the
// interleaving behind TestSimulationConcurrent's "offset N is inside a
// UTF-8 sequence" failure.
//
// The human's click (humanBot.step, op 6..8) sets w.sel to an offset of
// the head snapshot but leaves w.selRev alone. A commit stores the new
// head (buffer.go commit) before its event reaches the subscriber
// (Apply publishes after unlocking, and deliveries go in log order), so
// the click can read revision N+1 while the subscriber has only seen N.
// The subscriber then maps the click's caret, already at N+1, through
// entry N+1 a second time. An agent's insert of " // 3" on the line
// above moves it 5 bytes on, into the middle of the 😀 on the human's
// line, and the human's next key is refused by Apply.
//
// The order is forced with a second subscriber that holds the delivery of
// revision 1; revision 2 commits and waits behind it, exactly as a slow
// subscriber would make it wait in the concurrent run.
func TestSimflakeClickBeforeSubscriber(t *testing.T) {
	w := newWorld(0, time.Now)
	hb := &humanBot{w: w, c: checker{w: w, text: w.init}}

	held, release := make(chan struct{}), make(chan struct{})
	w.b.Subscribe(func(ev buffer.Event) {
		if ev.Entry.Rev == 1 {
			close(held)
			<-release
		}
	})

	s0 := w.b.Snapshot()
	t0 := s0.Text()
	// Revision 1: agent A appends at the very end (moves nothing before it).
	done1 := make(chan error, 1)
	go func() {
		cs, err := change.New(t0.Len(), change.Replace{Start: t0.Len(), End: t0.Len(), Text: "z"})
		if err == nil {
			_, err = w.b.Apply(buffer.Tx{Actor: agentA, Base: 0, Changes: cs})
		}
		done1 <- err
	}()
	<-held // the subscriber (onApply) has seen revision 1; delivery is held after it

	// Revision 2: agent B appends " // 3" to line 0. It commits, and its
	// event waits for revision 1's delivery to finish.
	s1 := w.b.Snapshot()
	end0 := s1.Text().LineEnd(0)
	done2 := make(chan error, 1)
	go func() {
		cs, err := change.New(s1.Text().Len(), change.Replace{Start: end0, End: end0, Text: " // 3"})
		if err == nil {
			_, err = w.b.Apply(buffer.Tx{Actor: agentB, Base: 1, Changes: cs})
		}
		done2 <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); w.b.Snapshot().Rev() != 2; runtime.Gosched() {
		if time.Now().After(deadline) {
			t.Fatal("revision 2 never committed")
		}
	}
	w.mu.Lock()
	if w.selRev != 1 {
		w.mu.Unlock()
		t.Fatalf("subscriber at %d, want 1 (the head is 2, its event not delivered)", w.selRev)
	}
	w.mu.Unlock()

	// The click, at an offset of revision 2: three bytes before line 1's 😀.
	s2 := w.b.Snapshot()
	text2 := s2.Text().String()
	emoji := s2.Text().LineStart(1) + strings.Index(text2[s2.Text().LineStart(1):], "😀")
	target := emoji - 3
	r := clickRand(t, s2.Text().Len(), target)
	if err := hb.step(r); err != nil {
		t.Fatalf("click: %v", err)
	}
	w.mu.Lock()
	if got := w.sel.Main().Head; got != target {
		w.mu.Unlock()
		t.Fatalf("click put the caret at %d, want %d (the seed search is off)", got, target)
	}
	w.mu.Unlock()

	close(release)
	if err := <-done1; err != nil {
		t.Fatal(err)
	}
	if err := <-done2; err != nil {
		t.Fatal(err)
	}

	// The promise the simulation relies on: the human's caret is an offset
	// of the head text on a rune boundary, so the next key fits.
	head := w.b.Snapshot()
	w.mu.Lock()
	caret := w.sel.Main().Head
	w.mu.Unlock()
	if caret > head.Text().Len() || !utf8.RuneStart(head.Text().String()[caret]) {
		t.Errorf("caret %d (clicked at %d of revision 2, then mapped again over revision 2's own entry) is inside a UTF-8 sequence of the head", caret, target)
	}
	if err := hb.key(rand.New(rand.NewPCG(1, 1))); err != nil {
		t.Errorf("the human's next key: %v", err)
	}
}

// clickRand finds a rand whose first humanBot.step is a click (op 6..8)
// at offset target of a text of n bytes (target must be a rune start).
func clickRand(t *testing.T, n, target int) *rand.Rand {
	t.Helper()
	for seed := range uint64(5_000_000) {
		r := rand.New(rand.NewPCG(seed, 0))
		if op := r.IntN(100); op < 6 || op >= 9 {
			continue
		}
		if r.IntN(n+1) == target {
			return rand.New(rand.NewPCG(seed, 0))
		}
	}
	t.Fatalf("no seed clicks at %d of %d", target, n)
	return nil
}
