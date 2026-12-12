package history

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/selection"
)

// TestZZSimrevOnApplyDetectsDuplicateAndSkippedEvents checks that world.onApply
// still enforces subscriber delivery order (sim_test.go:95: "subscriber saw rev
// %d after %d") after the click fix. Overloading w.selRev for both the
// selection's revision and the subscriber's last delivered revision causes
// `if e.Rev <= w.selRev { return }` to silently swallow duplicate/out-of-order
// events and dropped events bridged by a click.
func TestZZSimrevOnApplyDetectsDuplicateAndSkippedEvents(t *testing.T) {
	t.Run("duplicate event", func(t *testing.T) {
		w := newWorld(0, time.Now)
		s0 := w.b.Snapshot()
		cs, err := change.New(s0.Text().Len(), change.Replace{Start: 0, End: 0, Text: "a"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.b.Apply(buffer.Tx{Actor: agentA, Base: 0, Changes: cs}); err != nil {
			t.Fatal(err)
		}
		s1 := w.b.Snapshot()
		e1, ok := s1.Entry(1)
		if !ok {
			t.Fatal("missing entry 1")
		}

		// Deliver rev 1 a second time: onApply must flag a subscriber ordering bug.
		w.onApply(buffer.Event{Before: s0, After: s1, Entry: e1})

		w.mu.Lock()
		bad := w.bad
		w.mu.Unlock()
		if bad == "" {
			t.Fatal("onApply silently ignored duplicate rev 1 delivery; want w.bad set")
		}
	})

	t.Run("dropped rev bridged by click", func(t *testing.T) {
		w := newWorld(0, time.Now)
		// Construct three synthetic entries without invoking w.onApply yet
		// (e.g., subscriber is still at rev 0 while a click advances w.selRev to 2).
		s0 := w.b.Snapshot()
		cs, err := change.New(s0.Text().Len(), change.Replace{Start: 0, End: 0, Text: "a"})
		if err != nil {
			t.Fatal(err)
		}

		// Click places w.sel at rev 2 while subscriber has never seen rev 1.
		w.mu.Lock()
		w.sel, _ = selection.New(0, selection.Caret(0))
		w.selRev = 2
		w.mu.Unlock()

		// Subscriber drops rev 1 completely, delivers rev 2, then rev 3.
		w.onApply(buffer.Event{Entry: buffer.Entry{Rev: 2, Actor: agentA, Changes: cs}})
		w.onApply(buffer.Event{Entry: buffer.Entry{Rev: 3, Actor: agentA, Changes: cs}})

		w.mu.Lock()
		bad := w.bad
		w.mu.Unlock()
		if bad == "" {
			t.Fatal("onApply silently missed dropped rev 1 after click set w.selRev=2; want w.bad set")
		}
	})
}
