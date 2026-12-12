package zz_review2

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Documented: History methods must not be called from a subscriber. This
// records what happens if one is: not an error, a goroutine blocked for
// good (and with it every later event delivery).
func TestDocumentedUndoFromSubscriberHangs(t *testing.T) {
	b := buffer.New(rope.FromString("abc"), buffer.Options{})
	h := history.New(b, history.Options{})
	b.Apply(buffer.Tx{Actor: 1, Changes: mustSet(t, 3, change.Replace{Start: 3, End: 3, Text: "d"})})
	b.Subscribe(func(ev buffer.Event) {
		if ev.Entry.Actor == 2 {
			h.Undo(1)
		}
	})
	done := make(chan struct{})
	go func() {
		b.Apply(buffer.Tx{Actor: 2, Base: 1, Changes: mustSet(t, 4, change.Replace{Text: "x"})})
		close(done)
	}()
	select {
	case <-done:
		t.Log("returned (no hang)")
	case <-time.After(2 * time.Second):
		t.Log("as documented: Undo from a subscriber never returns; the applying goroutine hangs with no error (this test leaks it)")
	}
}

// The glue heuristic only knows letters, digits and '_'. A combining mark
// appended by another actor to the human's letter is left behind by the
// human's undo, attached to whatever precedes it, with no conflict.
func TestGlueMissesCombiningMark(t *testing.T) {
	b := buffer.New(rope.FromString("a \n"), buffer.Options{})
	h := history.New(b, history.Options{})
	defer h.Close()
	b.Apply(buffer.Tx{Actor: 1, Base: 0, Changes: mustSet(t, 3, change.Replace{Start: 2, End: 2, Text: "e"})}) // "a e\n"
	b.Apply(buffer.Tx{Actor: 2, Base: 1, Changes: mustSet(t, 4, change.Replace{Start: 3, End: 3, Text: "́"})}) // "a é\n" (e + combining acute)
	res, err := h.Undo(1)
	got := b.Snapshot().Text().String()
	t.Logf("undo: err=%v conflicts=%d text=%q", err, len(res.Conflicts), got)
	if len(res.Conflicts) == 0 && got == "a ́\n" {
		t.Errorf("undoing the human's %q left the agent's combining accent on the space (%q) with no conflict", "e", got)
	}
}
