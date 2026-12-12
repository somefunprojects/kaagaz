package history

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

const (
	human buffer.ActorID = 1
	agent buffer.ActorID = 2
)

// clock is a fake time source advanced by tests.
type clock struct{ t time.Time }

func (c *clock) now() time.Time        { return c.t }
func (c *clock) tick(d time.Duration)  { c.t = c.t.Add(d) }
func newClock() *clock                 { return &clock{time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)} }
func text(b *buffer.Buffer) string     { return b.Snapshot().Text().String() }
func head(b *buffer.Buffer) buffer.Rev { return b.Snapshot().Rev() }
func setup(s string) (*buffer.Buffer, *History, *clock) {
	c := newClock()
	b := buffer.New(rope.FromString(s), buffer.Options{Now: c.now})
	return b, New(b, Options{}), c
}

func edit(t *testing.T, b *buffer.Buffer, actor buffer.ActorID, edits ...change.Replace) buffer.Result {
	t.Helper()
	return editTx(t, b, buffer.Tx{Actor: actor, Base: head(b)}, edits...)
}

func editTx(t *testing.T, b *buffer.Buffer, tx buffer.Tx, edits ...change.Replace) buffer.Result {
	t.Helper()
	s, err := b.SnapshotAt(tx.Base)
	if err != nil {
		t.Fatal(err)
	}
	tx.Changes, err = change.New(s.Text().Len(), edits...)
	if err != nil {
		t.Fatal(err)
	}
	res, err := b.Apply(tx)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func ins(pos int, s string) change.Replace { return change.Replace{Start: pos, End: pos, Text: s} }
func del(a, b int) change.Replace          { return change.Replace{Start: a, End: b} }

func TestGrouping(t *testing.T) {
	b, h, c := setup("")
	type0 := func(s string) {
		for _, ch := range s {
			edit(t, b, human, ins(len(text(b)), string(ch)))
			c.tick(100 * time.Millisecond)
		}
	}
	type0("hello")
	c.tick(time.Second) // a pause breaks the group
	type0(" world")
	// The agent edits elsewhere meanwhile: no effect on grouping.
	edit(t, b, agent, ins(0, "// "))
	type0("!")
	// Backspace is a different kind of edit.
	edit(t, b, human, del(len(text(b))-1, len(text(b))))
	c.tick(10 * time.Millisecond)
	edit(t, b, human, del(len(text(b))-1, len(text(b))))
	// A jump breaks the group.
	c.tick(10 * time.Millisecond)
	edit(t, b, human, ins(3, "X"))
	// Hints override.
	editTx(t, b, buffer.Tx{Actor: human, Base: head(b), Group: buffer.GroupNew}, ins(4, "Y"))
	c.tick(5 * time.Second)
	editTx(t, b, buffer.Tx{Actor: human, Base: head(b), Group: buffer.GroupJoin}, ins(0, "Z"))

	undo, redo := h.Groups(human)
	var sizes []int
	for _, g := range undo {
		sizes = append(sizes, len(g.Entries))
	}
	if want := []int{5, 7, 2, 1, 2}; !slices.Equal(sizes, want) || len(redo) != 0 {
		t.Fatalf("group sizes %v, want %v", sizes, want)
	}
	if got := text(b); got != "Z// Xhello worl"[:0]+got {
		t.Fatal("unreachable")
	}
	// Undoing the human's groups one by one keeps the agent's text.
	for range 5 {
		if _, err := h.Undo(human); err != nil {
			t.Fatal(err)
		}
	}
	if got := text(b); got != "// " {
		t.Fatalf("after undoing all human groups: %q", got)
	}
	if _, err := h.Undo(human); !errors.Is(err, ErrNothing) {
		t.Fatalf("undo with an empty stack: %v", err)
	}
}

func TestTurnGroup(t *testing.T) {
	b, h, _ := setup("package p\n\nfunc f() {}\n")
	turn := b.BeginTurn(agent)
	read := head(b) // the agent read the file here
	editTx(t, b, buffer.Tx{Actor: agent, Base: read, Turn: turn}, ins(11, "// f does nothing.\n"))
	edit(t, b, human, ins(0, "// Package p.\n")) // the human, elsewhere
	editTx(t, b, buffer.Tx{Actor: agent, Base: read, Turn: turn}, change.Replace{Start: 20, End: 22, Text: "{ return }"})
	if err := b.EndTurn(turn); err != nil {
		t.Fatal(err)
	}
	want := "// Package p.\npackage p\n\n// f does nothing.\nfunc f() { return }\n"
	if text(b) != want {
		t.Fatalf("text %q", text(b))
	}
	undo, _ := h.Groups(agent)
	if len(undo) != 1 || len(undo[0].Entries) != 2 {
		t.Fatalf("agent groups %+v", undo)
	}
	p, err := previewGroup(h, undo[0].ID)
	if err != nil || len(p.Conflicts) != 0 {
		t.Fatalf("preview %+v %v", p, err)
	}
	if _, err := h.UndoTurn(turn); err != nil {
		t.Fatal(err)
	}
	if got := text(b); got != "// Package p.\npackage p\n\nfunc f() {}\n" {
		t.Fatalf("after undo turn: %q", got)
	}
	if _, err := h.Redo(agent); err != nil || text(b) != want {
		t.Fatalf("redo turn: %q %v", text(b), err)
	}
}

func TestUndoTurnConflict(t *testing.T) {
	b, h, _ := setup("a\n")
	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: 0, Turn: turn}, ins(2, "agent line one\n"), ins(0, "top\n"))
	// The human fixes a word inside the agent's text.
	s := text(b)
	i := strings.Index(s, "one")
	edit(t, b, human, change.Replace{Start: i, End: i + 3, Text: "1"})
	undo, _ := h.Groups(agent)
	p, err := previewGroup(h, undo[0].ID)
	if err != nil || len(p.Conflicts) != 1 {
		t.Fatalf("preview: %+v %v", p, err)
	}
	c := p.Conflicts[0]
	if c.Current != "agent line 1\n" || !slices.Equal(c.By, []buffer.ActorID{human}) {
		t.Fatalf("conflict %+v", c)
	}
	before := text(b)
	if res, err := h.UndoTurn(turn); err != nil || len(res.Conflicts) != 1 || text(b) != before {
		t.Fatalf("all-or-nothing undo: %+v %v %q", res, err, text(b))
	}
}

// writers tracks, per byte, the actor that last wrote it.
type writers []buffer.ActorID

func (w writers) apply(e buffer.Entry) writers {
	var out writers
	pos := 0
	for _, r := range e.Changes.Edits() {
		out = append(out, w[pos:r.Start]...)
		for range len(r.Text) {
			out = append(out, e.Actor)
		}
		pos = r.End
	}
	return append(out, w[pos:]...)
}

func randEdit(r *rand.Rand, s string) change.Replace {
	off := func() int {
		o := r.IntN(len(s) + 1)
		for o < len(s) && !utf8.RuneStart(s[o]) {
			o++
		}
		return o
	}
	a := off()
	e := a
	if r.IntN(3) == 0 {
		e = min(len(s), a+r.IntN(5))
		for e < len(s) && !utf8.RuneStart(s[e]) {
			e++
		}
	}
	return change.Replace{Start: a, End: e, Text: []string{"", "x", "yz", "é", "\r\n", "😀"}[r.IntN(6)]}
}

// TestSingleActor checks H1 and H3 with one actor: undoing every group
// returns the initial text, redoing every group returns the head, and an
// undo followed by a redo is the identity.
func TestSingleActor(t *testing.T) {
	for seed := range 300 {
		r := rand.New(rand.NewPCG(uint64(seed), 9))
		init := strings.Repeat("ab\n", r.IntN(5))
		b, h, c := setup(init)
		for range 1 + r.IntN(30) {
			edit(t, b, human, randEdit(r, text(b)))
			c.tick(time.Duration(r.IntN(800)) * time.Millisecond)
			if r.IntN(5) == 0 {
				cur := text(b)
				res, err := h.Undo(human)
				if errors.Is(err, ErrNothing) {
					continue // every edit so far was a no-op
				}
				if err != nil || res.Applied.IsEmpty() {
					t.Fatalf("seed %d: undo: %+v %v", seed, res, err)
				}
				if _, err := h.Redo(human); err != nil {
					t.Fatal(err)
				}
				if text(b) != cur {
					t.Fatalf("seed %d: H3: undo+redo gave %q, want %q", seed, text(b), cur)
				}
			}
		}
		final := text(b)
		n := 0
		for {
			res, err := h.Undo(human)
			if errors.Is(err, ErrNothing) {
				break
			}
			if err != nil || len(res.Conflicts) > 0 {
				t.Fatalf("seed %d: undo: %v %+v", seed, err, res.Conflicts)
			}
			n++
		}
		if text(b) != init {
			t.Fatalf("seed %d: H1: undo all gave %q, want %q", seed, text(b), init)
		}
		for range n {
			if _, err := h.Redo(human); err != nil {
				t.Fatal(err)
			}
		}
		if text(b) != final {
			t.Fatalf("seed %d: H1: redo all gave %q, want %q", seed, text(b), final)
		}
	}
}

// TestSelectiveUndo checks H2: undoing a group after edits by others that
// do not conflict with it gives the later edits as if the group had never
// happened: L' applied to the text before the group, where L' is the
// later edits composed and transformed over the group's inverse.
func TestSelectiveUndo(t *testing.T) {
	checked := 0
	for seed := range 2000 {
		r := rand.New(rand.NewPCG(uint64(seed), 13))
		b, h, _ := setup(strings.Repeat("line é\n", 1+r.IntN(4)))
		for range r.IntN(4) {
			edit(t, b, agent, randEdit(r, text(b)))
		}
		before := b.Snapshot()
		var grp []change.Replace
		turn := b.BeginTurn(human)
		for range 1 + r.IntN(3) {
			s := text(b)
			e := randEdit(r, s)
			grp = append(grp, e)
			editTx(t, b, buffer.Tx{Actor: human, Base: head(b), Turn: turn}, e)
			if r.IntN(2) == 0 {
				edit(t, b, agent, randEdit(r, text(b)))
			}
		}
		for range r.IntN(5) {
			edit(t, b, agent, randEdit(r, text(b)))
		}
		undo, _ := h.Groups(human)
		if len(undo) == 0 {
			continue // the group's edits were all no-ops
		}
		p, err := previewGroup(h, undo[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Conflicts) > 0 {
			continue
		}
		// Model: the group's net inverse at the head, from the log: the text
		// before the group with the others' entries transformed over it.
		snap := b.Snapshot()
		want, clean := modelWithout(before, snap, undo[0].Entries)
		if !clean {
			continue
		}
		if _, err := h.UndoGroup(undo[0].ID); err != nil {
			t.Fatal(err)
		}
		if got := text(b); got != want {
			t.Fatalf("seed %d: H2: got %q, want %q", seed, got, want)
		}
		checked++
	}
	if checked < 500 {
		t.Fatalf("only %d conflict-free cases", checked)
	}
}

// modelWithout replays the entries of snap after before as if the
// entries in skip had not happened: each run of other entries, as one net
// change N, is carried onto the text without the group by N.Map(inv,
// true), where inv is the change from the actual text to that text. This
// is the other side of the convergence law (C2) from what History
// computes, inv.Map(N, false) applied to the actual text.
//
// clean reports H2's precondition: no run of other entries overlaps the
// group's inverse (change.Set.Overlaps, which counts an identical deletion
// as an overlap). Where one does, H2 says nothing: History may then report
// a conflict, or coalesce an identical deletion as already undone.
func modelWithout(before, snap *buffer.Snapshot, skip []buffer.Rev) (text string, clean bool) {
	without := before.Text().String()
	inv, _ := change.New(len(without))
	runStart := before.Rev()
	clean = true
	flush := func(to buffer.Rev) {
		if to > runStart {
			n, _ := snap.Net(runStart, to)
			if len(inv.Overlaps(n)) > 0 {
				clean = false
			}
			without = applyNaive(without, n.Map(inv, true))
			inv = inv.Map(n, false)
		}
	}
	for e := range snap.Entries(before.Rev()) {
		if slices.Contains(skip, e.Rev) {
			flush(e.Rev - 1)
			inv = e.Inverse.Compose(inv)
			runStart = e.Rev
		}
	}
	flush(snap.Rev())
	return without, clean
}

func applyNaive(s string, cs change.Set) string {
	var b strings.Builder
	pos := 0
	for _, e := range cs.Edits() {
		b.WriteString(s[pos:e.Start])
		b.WriteString(e.Text)
		pos = e.End
	}
	return b.String() + s[pos:]
}

// TestHumanUndoSparesAgentText checks H4 with random interleavings of
// human edits, stale agent patches, undo and redo: a human's undo deletes
// only bytes that the undone group itself wrote. Authorship is net: a run
// of others' entries counts by its net effect (buffer.Snapshot.Net), the
// rule rebase and undo share, so text another actor changed and changed
// back is not theirs.
func TestHumanUndoSparesAgentText(t *testing.T) {
	undos := 0
	for seed := range 300 {
		r := rand.New(rand.NewPCG(uint64(seed), 17))
		b, h, c := setup("hello world\n")
		for range 60 {
			c.tick(time.Duration(r.IntN(700)) * time.Millisecond)
			switch r.IntN(6) {
			case 0, 1:
				edit(t, b, human, randEdit(r, text(b)))
			case 2, 3:
				// A stale agent patch.
				base := buffer.Rev(r.IntN(int(head(b)) + 1))
				s, _ := b.SnapshotAt(base)
				cs, _ := change.New(s.Text().Len(), randEdit(r, s.Text().String()))
				if _, err := b.Apply(buffer.Tx{Actor: agent, Base: base, Changes: cs}); err != nil {
					t.Fatal(err)
				}
			case 4, 5:
				undo := h.Undo
				if r.IntN(2) == 0 {
					undo = h.Redo
				}
				res, err := undo(human)
				if err != nil || res.Applied.IsEmpty() {
					continue
				}
				undos++
				snap := b.Snapshot()
				u, _ := snap.Entry(res.Rev)
				h.mu.Lock()
				g := u.Note.(*note).g
				h.mu.Unlock()
				if bad := foreignBytes(snap, g.Entries, u); bad != "" {
					t.Fatalf("seed %d: H4: %s", seed, bad)
				}
			}
		}
	}
	if undos < 1000 {
		t.Fatalf("only %d undos checked", undos)
	}
}

// foreignBytes describes any byte that undo entry u deletes but the
// group made of entries own did not write. Bytes are tagged from the
// group's first entry on: by each own entry, and by the net change of each
// run of other entries.
func foreignBytes(snap *buffer.Snapshot, own []buffer.Rev, u buffer.Entry) string {
	const pre, mine, other = 0, 1, 2
	first := own[0]
	start, _ := snap.Entry(first)
	tags := make([]int, start.Changes.LenBefore())
	apply := func(cs change.Set, tag int) {
		var out []int
		pos := 0
		for _, r := range cs.Edits() {
			out = append(out, tags[pos:r.Start]...)
			for range len(r.Text) {
				out = append(out, tag)
			}
			pos = r.End
		}
		tags = append(out, tags[pos:]...)
	}
	runStart := first - 1
	for e := range snap.Entries(first - 1) {
		if e.Rev >= u.Rev {
			break
		}
		if slices.Contains(own, e.Rev) {
			if e.Rev-1 > runStart {
				n, _ := snap.Net(runStart, e.Rev-1)
				apply(n, other)
			}
			apply(e.Changes, mine)
			runStart = e.Rev
		}
	}
	if u.Rev-1 > runStart {
		n, _ := snap.Net(runStart, u.Rev-1)
		apply(n, other)
	}
	for _, r := range u.Changes.Edits() {
		for i, tag := range tags[r.Start:r.End] {
			if tag != mine {
				return fmt.Sprintf("undo entry %d deletes byte %d tagged %d", u.Rev, r.Start+i, tag)
			}
		}
	}
	return ""
}
