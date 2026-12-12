package history

import (
	"errors"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
)

// predicted is the text PreviewTop says Undo or Redo would give.
func predicted(t *testing.T, b *buffer.Buffer, p Preview) string {
	t.Helper()
	s, err := b.SnapshotAt(p.Base)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := p.Changes.Apply(s.Text())
	return r.String()
}

func stacksOfInfo(h *History, a buffer.ActorID) [2][]GroupInfo {
	u, r := h.Groups(a)
	return [2][]GroupInfo{u, r}
}

// PreviewTop names the group Undo or Redo reverts next and predicts the
// text, for both stacks, and changes nothing itself.
func TestPreviewTopUndoAndRedo(t *testing.T) {
	b, h, c := setup("x")
	for _, redo := range []bool{false, true} {
		if _, _, err := h.PreviewTop(human, redo); !errors.Is(err, ErrNothing) {
			t.Fatalf("empty stack (redo=%v): %v", redo, err)
		}
	}
	edit(t, b, human, ins(1, "a"))
	c.tick(time.Second)
	edit(t, b, human, ins(2, " b"))

	before := stacksOfInfo(h, human)
	id, p, err := h.PreviewTop(human, false)
	if err != nil || len(p.Conflicts) != 0 {
		t.Fatalf("preview undo: %v %+v", err, p)
	}
	if id != before[0][len(before[0])-1].ID {
		t.Fatalf("preview named group %d, top is %+v", id, before[0])
	}
	if after := stacksOfInfo(h, human); !equalStacks(before, after) || text(b) != "xa b" {
		t.Fatalf("preview changed something: %+v %q", after, text(b))
	}
	want := predicted(t, b, p)
	if _, err := h.Undo(human); err != nil || text(b) != want || want != "xa" {
		t.Fatalf("undo gave %q, preview said %q (%v)", text(b), want, err)
	}

	_, redo := h.Groups(human)
	id, p, err = h.PreviewTop(human, true)
	if err != nil || len(p.Conflicts) != 0 || id != redo[len(redo)-1].ID {
		t.Fatalf("preview redo: %d %+v %v (redo stack %+v)", id, p, err, redo)
	}
	want = predicted(t, b, p)
	if _, err := h.Redo(human); err != nil || text(b) != want || want != "xa b" {
		t.Fatalf("redo gave %q, preview said %q (%v)", text(b), want, err)
	}
	if _, _, err := h.PreviewTop(agent, false); !errors.Is(err, ErrNothing) {
		t.Fatalf("other actor's stack: %v", err)
	}
	h.Close()
	if _, _, err := h.PreviewTop(human, false); !errors.Is(err, ErrClosed) {
		t.Fatalf("after close: %v", err)
	}
}

func equalStacks(a, b [2][]GroupInfo) bool {
	for k := range a {
		if len(a[k]) != len(b[k]) {
			return false
		}
		for i := range a[k] {
			if a[k][i].ID != b[k][i].ID || a[k][i].Kind != b[k][i].Kind || !slices.Equal(a[k][i].Entries, b[k][i].Entries) {
				return false
			}
		}
	}
	return true
}

// A redo glued to an agent's later insertion is previewed as a conflict,
// and Redo with AllOrNothing then refuses it.
func TestPreviewTopRedoConflict(t *testing.T) {
	b, h, _ := setup("x")
	edit(t, b, human, ins(1, "foo"))
	h.Undo(human)
	edit(t, b, agent, ins(1, "Bar"))
	_, p, err := h.PreviewTop(human, true)
	if err != nil || len(p.Conflicts) == 0 {
		t.Fatalf("expected a conflict: %+v %v", p, err)
	}
	res, err := h.Redo(human)
	if err != nil || len(res.Conflicts) == 0 || text(b) != "xBar" {
		t.Fatalf("redo: %q %+v %v", text(b), res, err)
	}
}

// A group whose undo changes nothing is passed over, as Undo passes over
// it, but PreviewTop does not retire it.
func TestPreviewTopSkipsNoOpGroup(t *testing.T) {
	b, h, c := setup("ab")
	edit(t, b, agent, ins(2, "c"))
	c.tick(time.Second)
	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, del(0, 2))
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b), Turn: turn}, ins(0, "ab"))
	b.EndTurn(turn)
	undo, _ := h.Groups(agent)
	if len(undo) != 2 {
		t.Fatalf("want two groups, got %+v", undo)
	}
	id, p, err := h.PreviewTop(agent, false)
	if err != nil || id != undo[0].ID {
		t.Fatalf("want the first group %d, got %d %v", undo[0].ID, id, err)
	}
	if u, _ := h.Groups(agent); len(u) != 2 {
		t.Fatalf("preview retired a group: %+v", u)
	}
	want := predicted(t, b, p)
	if _, err := h.Undo(agent); err != nil || text(b) != want || want != "ab" {
		t.Fatalf("undo gave %q, preview said %q (%v)", text(b), want, err)
	}
}

// On random edits, undos and redos by two actors, PreviewTop always names
// what Undo or Redo (AllOrNothing) then does: the text it predicts when
// it reports no conflict, no change when it does, and ErrNothing alike.
func TestPreviewTopPredictsUndoRedo(t *testing.T) {
	for seed := range uint64(200) {
		rng := rand.New(rand.NewPCG(seed, 7))
		b, h, c := setup("hello world")
		for step := range 40 {
			actor := []buffer.ActorID{human, agent}[rng.IntN(2)]
			c.tick(time.Duration(rng.IntN(2)) * time.Second)
			n := len(text(b))
			switch k := rng.IntN(4); {
			case k < 2 || n == 0:
				pos := rng.IntN(n + 1)
				edit(t, b, actor, ins(pos, []string{"a", "Z", " ", "\n", "x_"}[rng.IntN(5)]))
			default:
				redo := k == 3
				id, p, perr := h.PreviewTop(actor, redo)
				before := text(b)
				var want string
				if perr == nil && len(p.Conflicts) == 0 {
					want = predicted(t, b, p)
				}
				op := h.Undo
				if redo {
					op = h.Redo
				}
				res, err := op(actor)
				switch {
				case errors.Is(perr, ErrNothing):
					if !errors.Is(err, ErrNothing) || text(b) != before {
						t.Fatalf("seed %d step %d: preview said nothing, revert: %v %q -> %q", seed, step, err, before, text(b))
					}
				case perr != nil || err != nil:
					t.Fatalf("seed %d step %d: %v %v", seed, step, perr, err)
				case len(p.Conflicts) > 0:
					if len(res.Conflicts) == 0 || text(b) != before {
						t.Fatalf("seed %d step %d: group %d previewed conflicts, revert gave %q", seed, step, id, text(b))
					}
				default:
					if text(b) != want {
						t.Fatalf("seed %d step %d: group %d predicted %q, got %q", seed, step, id, want, text(b))
					}
				}
			}
		}
		h.Close()
	}
}
