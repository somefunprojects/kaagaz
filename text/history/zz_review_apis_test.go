package history

// Adversarial review of PreviewTop (commit ce8fcab). Each test states what
// PreviewTop promises; a failure is a finding. No fixes here.

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// A harsher differential than TestPreviewTopPredictsUndoRedo: deletions,
// replacements, agent turns (including delete-and-rewrite no-op turns),
// both policies (so partial undos stay on the stack), UndoGroup out of
// order, three actors. After every PreviewTop, Undo/Redo with the same
// policy must do what it said: ErrNothing alike; the predicted text; and
// conflicts reported iff previewed.
func TestZZReviewAPIsPreviewTopDifferential(t *testing.T) {
	const third buffer.ActorID = 3
	actors := []buffer.ActorID{human, agent, third}
	words := []string{"a", "Z", " ", "\n", "x_", "foo", "é"}
	for seed := range uint64(400) {
		rng := rand.New(rand.NewPCG(seed, 99))
		b, h, c := setup("hello world\nsecond line\n")
		for step := range 60 {
			actor := actors[rng.IntN(3)]
			c.tick(time.Duration(rng.IntN(2)) * time.Second)
			cur := text(b)
			n := len(cur)
			pos := func() int {
				for {
					p := rng.IntN(n + 1)
					if p == n || (cur[p]&0xC0) != 0x80 {
						return p
					}
				}
			}
			switch k := rng.IntN(8); {
			case k < 2 || n == 0:
				edit(t, b, actor, ins(pos(), words[rng.IntN(len(words))]))
			case k == 2:
				x, y := pos(), pos()
				if x > y {
					x, y = y, x
				}
				edit(t, b, actor, change.Replace{Start: x, End: y, Text: words[rng.IntN(len(words))]})
			case k == 3:
				// A turn: sometimes a delete-and-rewrite (no-op net), sometimes real.
				turn := b.BeginTurn(agent)
				x, y := pos(), pos()
				if x > y {
					x, y = y, x
				}
				seg := cur[x:y]
				editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, del(x, y))
				w := seg
				if rng.IntN(2) == 0 {
					w = words[rng.IntN(len(words))]
				}
				editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(x, w))
				b.EndTurn(turn)
			case k == 4:
				if u, _ := h.Groups(actor); len(u) > 0 {
					h.UndoGroup(u[rng.IntN(len(u))].ID)
				}
			default:
				redo := rng.IntN(2) == 0
				id, p, perr := h.PreviewTop(actor, redo)
				before := text(b)
				var want string
				if perr == nil {
					want = predicted(t, b, p)
				}
				op := h.Undo
				if redo {
					op = h.Redo
				}
				res, err := op(actor)
				where := fmt.Sprintf("seed %d step %d actor %d redo %v group %d", seed, step, actor, redo, id)
				switch {
				case errors.Is(perr, ErrNothing):
					if !errors.Is(err, ErrNothing) || text(b) != before {
						t.Fatalf("%s: preview said nothing, revert: %v %q -> %q", where, err, before, text(b))
					}
				case perr != nil || err != nil:
					t.Fatalf("%s: preview %v, revert %v", where, perr, err)
				case (len(p.Conflicts) > 0) != (len(res.Conflicts) > 0):
					t.Fatalf("%s: previewed %d conflicts, revert reported %d (%q -> %q)", where, len(p.Conflicts), len(res.Conflicts), before, text(b))
				case len(p.Conflicts) > 0:
					if text(b) != before {
						t.Fatalf("%s: AllOrNothing conflict changed text %q -> %q", where, before, text(b))
					}
				default:
					if text(b) != want {
						t.Fatalf("%s: predicted %q, got %q (from %q)", where, want, text(b), before)
					}
				}
			}
		}
		h.Close()
	}
}

// PreviewTop must not mutate history state nor race with edits, undos and
// redos on other goroutines (run with -race).
func TestZZReviewAPIsPreviewTopConcurrent(t *testing.T) {
	b, h, _ := setup("abc def ghi\n")
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for _, a := range []buffer.ActorID{human, agent} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				h.PreviewTop(a, false)
				h.PreviewTop(a, true)
			}
		}()
	}
	for i := range 400 {
		a := []buffer.ActorID{human, agent}[i%2]
		s := b.Snapshot()
		cs, _ := change.New(s.Text().Len(), ins(i%(s.Text().Len()+1), "q"))
		b.Apply(buffer.Tx{Actor: a, Base: s.Rev(), Changes: cs, Group: buffer.GroupNew})
		if i%5 == 0 {
			h.Undo(a)
		}
		if i%7 == 0 {
			h.Redo(a)
		}
	}
	close(stop)
	wg.Wait()
	h.Close()
}

// PreviewTop must not change stacks or what a later Undo does: calling it
// any number of times leaves Groups and the subsequent Undo identical to a
// history where it was never called.
func TestZZReviewAPIsPreviewTopNoSideEffect(t *testing.T) {
	run := func(preview bool) (string, [2][]GroupInfo) {
		b, h, c := setup("ab cd\n")
		edit(t, b, human, ins(2, "X"))
		c.tick(time.Second)
		turn := b.BeginTurn(agent)
		editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, del(0, 3))
		editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(0, "abX"))
		b.EndTurn(turn)
		edit(t, b, human, ins(1, "Y"))
		if preview {
			for range 3 {
				h.PreviewTop(human, false)
				h.PreviewTop(agent, false)
				h.PreviewTop(human, true)
			}
		}
		h.Undo(human)
		h.Undo(agent)
		return text(b), stacksOfInfo(h, human)
	}
	t1, s1 := run(false)
	t2, s2 := run(true)
	if t1 != t2 || !equalStacks(s1, s2) {
		t.Fatalf("preview changed behaviour: %q %+v vs %q %+v", t1, s1, t2, s2)
	}
}

// Undo refuses inside a buffer subscriber (ErrInSubscriber); PreviewTop,
// which promises to predict what Undo would do, answers instead, from a
// history that may not yet have recorded the event being delivered.
func TestZZReviewAPIsPreviewTopInSubscriber(t *testing.T) {
	b, h, _ := setup("x")
	edit(t, b, human, ins(1, "a"))
	var perr, uerr error
	var called bool
	unsub := b.Subscribe(func(ev buffer.Event) {
		if called {
			return
		}
		called = true
		_, _, perr = h.PreviewTop(human, false)
		_, uerr = h.Undo(human)
	})
	defer unsub()
	edit(t, b, agent, ins(0, "b"))
	if !called {
		t.Skip("subscriber not called synchronously")
	}
	if errors.Is(uerr, ErrInSubscriber) && !errors.Is(perr, ErrInSubscriber) {
		t.Fatalf("Undo in subscriber: %v; PreviewTop answered %v instead of predicting the refusal", uerr, perr)
	}
}
