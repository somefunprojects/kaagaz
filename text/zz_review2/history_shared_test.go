package zz_review2

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Two actors edit the same small text over a tiny alphabet, so trimming,
// identical replacements and "already undone" detection all happen.
// Properties: an AllOrNothing undo with conflicts changes nothing; an undo
// (complete or partial) followed at once by its redo restores the text
// exactly and reports no conflict; a redo followed at once by undo too.
func TestUndoRedoRoundTripSharedText(t *testing.T) {
	alpha := []string{"a", "b", " ", "ab", "\n"}
	trips, partial := 0, 0
	defer func() { t.Logf("%d round trips checked, %d after partial undos", trips, partial) }()
	for seed := range uint64(4000) {
		r := rand.New(rand.NewPCG(seed, 5))
		b := buffer.New(rope.FromString("ab ab\nab"), buffer.Options{})
		h := history.New(b, history.Options{})
		var trace []string
		text := func() string { return b.Snapshot().Text().String() }
		fail := func(f string, a ...any) {
			t.Fatalf("seed %d: %s\ntext %q\ntrace %v", seed, fmt.Sprintf(f, a...), text(), tail(trace, 16))
		}
		for range 40 {
			actor := buffer.ActorID(1 + r.IntN(2))
			switch op := r.IntN(10); {
			case op < 5:
				s := b.Snapshot()
				cur := s.Text().String()
				st := r.IntN(len(cur) + 1)
				en := st + r.IntN(min(3, len(cur)-st)+1)
				txt := ""
				for range r.IntN(3) {
					txt += alpha[r.IntN(len(alpha))]
				}
				res, err := b.Apply(buffer.Tx{Actor: actor, Base: s.Rev(), Group: buffer.GroupNew,
					Changes: mustSet(t, len(cur), change.Replace{Start: st, End: en, Text: txt})})
				if err != nil {
					fail("apply: %v", err)
				}
				trace = append(trace, fmt.Sprintf("edit%d[%d,%d)%q->%q", actor, st, en, txt, text()))
				_ = res
			default:
				redo := op >= 8
				first, second := h.Undo, h.Redo
				name := "undo"
				if redo {
					first, second, name = h.Redo, h.Undo, "redo"
				}
				before := text()
				res, err := first(actor)
				if errors.Is(err, history.ErrNothing) {
					continue
				}
				if err != nil {
					fail("%s: %v", name, err)
				}
				trace = append(trace, fmt.Sprintf("%s%d(c%d,%v)->%q", name, actor, len(res.Conflicts), res.Applied, text()))
				if len(res.Conflicts) > 0 && text() != before {
					fail("%s with conflicts under AllOrNothing changed the text from %q", name, before)
				}
				if res.Applied.IsEmpty() {
					if text() != before {
						fail("nothing applied but text changed")
					}
					continue
				}
				if r.IntN(2) == 0 {
					continue // leave it undone
				}
				res2, err := second(actor)
				trace = append(trace, fmt.Sprintf("back%d(c%d,%v,%v)->%q", actor, len(res2.Conflicts), res2.Applied, err, text()))
				if err != nil || len(res2.Conflicts) > 0 {
					fail("%s then its reverse at once: err=%v conflicts=%+v", name, err, res2.Conflicts)
				}
				trips++
				if len(res.Conflicts) > 0 {
					partial++
				}
				if text() != before {
					fail("%s then its reverse at once gives a different text, want %q", name, before)
				}
			}
		}
		h.Close()
	}
}
