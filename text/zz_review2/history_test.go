package zz_review2

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/text/rope"
)

const sep = "\n=====\n"

// linear is the textbook undo model of one actor's own region.
type linear struct {
	cur        string
	undo, redo []string
}

// Two actors edit disjoint regions of one text, separated by a line of
// punctuation. Each actor's Undo/Redo must then behave exactly like a
// private linear undo stack on its own region, with no conflicts, whatever
// the other does in between.
func runHalves(t *testing.T, seed uint64, steps int, turns bool) {
	r := rand.New(rand.NewPCG(seed, 99))
	alpha := []string{"a", "b", "_", " ", "\n", "é", "(", "x1"}
	word := func() string {
		s := ""
		for range r.IntN(4) {
			s += alpha[r.IntN(len(alpha))]
		}
		return s
	}
	m := [2]*linear{{cur: "left one\n"}, {cur: "right two\n"}}
	b := buffer.New(rope.FromString(m[0].cur+sep+m[1].cur), buffer.Options{})
	h := history.New(b, history.Options{})
	defer h.Close()
	var trace []string
	check := func(what string) {
		trace = append(trace, what)
		want := m[0].cur + sep + m[1].cur
		if got := b.Snapshot().Text().String(); got != want {
			t.Fatalf("seed %d after %d ops:\n got %q\nwant %q\ntrace: %v", seed, len(trace), got, want, tail(trace, 14))
		}
	}
	runeCut := func(s string, p int) int {
		for p < len(s) && s[p]&0xC0 == 0x80 {
			p++
		}
		return p
	}
	edit := func(a int, turn buffer.TurnID) bool {
		reg := m[a].cur
		off := 0
		if a == 1 {
			off = len(m[0].cur) + len(sep)
		}
		st := runeCut(reg, r.IntN(len(reg)+1))
		en := runeCut(reg, st+r.IntN(min(4, len(reg)-st)+1))
		txt := word()
		total := len(m[0].cur) + len(sep) + len(m[1].cur)
		s := b.Snapshot()
		g := buffer.GroupNew
		res, err := b.Apply(buffer.Tx{Actor: buffer.ActorID(a + 1), Base: s.Rev(), Turn: turn, Group: g,
			Changes: mustSet(t, total, change.Replace{Start: off + st, End: off + en, Text: txt})})
		if err != nil || len(res.Conflicts) > 0 {
			t.Fatalf("edit: %v %+v", err, res)
		}
		m[a].cur = reg[:st] + txt + reg[en:]
		trace = append(trace, fmt.Sprintf("edit%d[%d,%d)%q", a+1, st, en, txt))
		return !res.Applied.IsEmpty()
	}
	for range steps {
		a := r.IntN(2)
		actor := buffer.ActorID(a + 1)
		switch op := r.IntN(10); {
		case op < 5:
			before := m[a].cur
			changed := false
			if turns && a == 1 && r.IntN(2) == 0 {
				turn := b.BeginTurn(actor)
				for range 1 + r.IntN(3) {
					if edit(a, turn) {
						changed = true
					}
				}
				if m[a].cur == before {
					// A turn that nets to nothing is TestUndoNoopTurnBlocksStack's
					// subject; keep it out of this model.
					off := len(m[0].cur) + len(sep)
					total := off + len(m[1].cur)
					s := b.Snapshot()
					if _, err := b.Apply(buffer.Tx{Actor: actor, Base: s.Rev(), Turn: turn,
						Changes: mustSet(t, total, change.Replace{Start: off, End: off, Text: "Q"})}); err != nil {
						t.Fatal(err)
					}
					m[a].cur = "Q" + m[a].cur
					changed = true
				}
				b.EndTurn(turn)
			} else {
				changed = edit(a, 0)
			}
			if changed {
				m[a].undo = append(m[a].undo, before)
				m[a].redo = nil
			}
			check("")
		case op < 8:
			res, err := h.Undo(actor)
			if len(m[a].undo) == 0 {
				if !errors.Is(err, history.ErrNothing) {
					t.Fatalf("seed %d: undo%d with empty model stack: err=%v res=%+v trace %v", seed, a+1, err, res, tail(trace, 14))
				}
				continue
			}
			if err != nil || len(res.Conflicts) > 0 {
				t.Fatalf("seed %d: undo%d: err=%v conflicts=%+v trace %v", seed, a+1, err, res.Conflicts, tail(trace, 14))
			}
			k := len(m[a].undo) - 1
			m[a].redo = append(m[a].redo, m[a].cur)
			m[a].cur, m[a].undo = m[a].undo[k], m[a].undo[:k]
			check(fmt.Sprintf("undo%d", a+1))
		default:
			res, err := h.Redo(actor)
			if len(m[a].redo) == 0 {
				if !errors.Is(err, history.ErrNothing) {
					t.Fatalf("seed %d: redo%d with empty model stack: err=%v res=%+v trace %v", seed, a+1, err, res, tail(trace, 14))
				}
				continue
			}
			if err != nil || len(res.Conflicts) > 0 {
				t.Fatalf("seed %d: redo%d: err=%v conflicts=%+v trace %v", seed, a+1, err, res.Conflicts, tail(trace, 14))
			}
			k := len(m[a].redo) - 1
			m[a].undo = append(m[a].undo, m[a].cur)
			m[a].cur, m[a].redo = m[a].redo[k], m[a].redo[:k]
			check(fmt.Sprintf("redo%d", a+1))
		}
	}
}

func tail(s []string, n int) []string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func TestUndoDisjointActorsSingleEdits(t *testing.T) {
	for seed := range uint64(1500) {
		runHalves(t, seed, 120, false)
	}
}

func TestUndoDisjointActorsWithTurns(t *testing.T) {
	for seed := range uint64(1500) {
		runHalves(t, seed, 120, true)
	}
}

// A turn that deletes text and writes the same text back is one group whose
// inverse rewrites text with itself. Undoing it applies nothing; the group
// must then leave the stack, or the actor's older groups can never be
// undone with Undo.
func TestUndoNoopTurnBlocksStack(t *testing.T) {
	b := buffer.New(rope.FromString("abc def"), buffer.Options{})
	h := history.New(b, history.Options{})
	defer h.Close()
	ap := func(turn buffer.TurnID, e change.Replace) {
		s := b.Snapshot()
		if _, err := b.Apply(buffer.Tx{Actor: 2, Base: s.Rev(), Turn: turn, Group: buffer.GroupNew, Changes: mustSet(t, s.Text().Len(), e)}); err != nil {
			t.Fatal(err)
		}
	}
	ap(0, change.Replace{Start: 7, End: 7, Text: " old"}) // an older group
	turn := b.BeginTurn(2)
	ap(turn, change.Replace{Start: 0, End: 3})
	ap(turn, change.Replace{Start: 0, End: 0, Text: "abc"})
	b.EndTurn(turn)
	for i := range 3 {
		res, err := h.Undo(2)
		t.Logf("undo %d: err=%v applied=%v conflicts=%d text=%q", i, err, res.Applied, len(res.Conflicts), b.Snapshot().Text().String())
	}
	if got := b.Snapshot().Text().String(); got != "abc def" {
		u, _ := h.Groups(2)
		t.Errorf("after three undos the text is %q, want %q: the no-op turn stays on the undo stack (%d groups) and Undo reports success without doing anything", got, "abc def", len(u))
	}
}

// The undo note travels in Entry.Note, which every subscriber and every
// reader of the log can see. Submitting it again marks an arbitrary edit as
// an undo.
func TestUndoNoteReplay(t *testing.T) {
	b := buffer.New(rope.FromString("hello"), buffer.Options{})
	h := history.New(b, history.Options{})
	defer h.Close()
	ap := func(actor buffer.ActorID, note any, e change.Replace) buffer.Result {
		s := b.Snapshot()
		res, err := b.Apply(buffer.Tx{Actor: actor, Base: s.Rev(), Group: buffer.GroupNew, Note: note, Changes: mustSet(t, s.Text().Len(), e)})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	ap(1, nil, change.Replace{Start: 5, End: 5, Text: " world"})
	res, err := h.Undo(1)
	if err != nil {
		t.Fatal(err)
	}
	e, _ := b.Snapshot().Entry(res.Rev)
	stolen := e.Note
	// Actor 2 makes an ordinary edit carrying the stolen note.
	ap(2, stolen, change.Replace{Start: 0, End: 0, Text: "EVIL "})
	time.Sleep(10 * time.Millisecond)
	undo2, redo2 := h.Groups(2)
	t.Logf("actor 2 stacks after forged entry: undo=%+v redo=%+v", undo2, redo2)
	if len(undo2) != 1 || undo2[0].Kind != history.KindEdit {
		t.Errorf("an ordinary edit carrying a replayed note was recorded as %+v / %+v, not as an edit on actor 2's undo stack: undo bookkeeping can still be forged", undo2, redo2)
	}
}

// A subscriber that exits its goroutine (runtime.Goexit, as t.Fatal does)
// must not stop delivery for good.
func TestSubscriberGoexit(t *testing.T) {
	b := buffer.New(rope.FromString(""), buffer.Options{})
	seen := 0
	first := true
	b.Subscribe(func(ev buffer.Event) {
		if first {
			first = false
			runtime.Goexit()
		}
		seen++
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.Apply(buffer.Tx{Actor: 1, Changes: mustSet(t, 0, change.Replace{Text: "a"})})
	}()
	<-done
	for i := range 3 {
		s := b.Snapshot()
		b.Apply(buffer.Tx{Actor: 1, Base: s.Rev(), Changes: mustSet(t, s.Text().Len(), change.Replace{Text: fmt.Sprint(i)})})
	}
	if seen != 3 {
		t.Errorf("after a subscriber's goroutine exited mid-delivery, %d of 3 later events were delivered", seen)
	}
}
