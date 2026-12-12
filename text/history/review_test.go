package history

import (
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// Findings of the independent review, kept as regression tests.

// An undo restoring text in front of a word someone replaced puts it in
// front of the replacement (the truth table of change.Map).
func TestUndoBeforeReplacedWord(t *testing.T) {
	b, h, c := setup("f(x, a)")
	edit(t, b, human, del(2, 5))
	c.tick(time.Second)
	edit(t, b, agent, change.Replace{Start: 2, End: 3, Text: "b"})
	res, err := h.Undo(human)
	if err != nil || len(res.Conflicts) != 0 || text(b) != "f(x, b)" {
		t.Fatalf("undo gave %q, conflicts %+v, err %v; want %q", text(b), res.Conflicts, err, "f(x, b)")
	}
}

// An agent extending the human's word: the human's undo must not silently
// leave the agent's half of the word.
func TestUndoGluedToForeignText(t *testing.T) {
	b, h, c := setup("\n")
	edit(t, b, human, ins(0, "foo"))
	c.tick(time.Second)
	editTx(t, b, buffer.Tx{Actor: agent, Base: head(b)}, change.Replace{Start: 0, End: 3, Text: "fooBar"})
	res, err := h.Undo(human)
	if err != nil || len(res.Conflicts) != 1 || text(b) != "fooBar\n" {
		t.Fatalf("undo gave %q, conflicts %+v, err %v", text(b), res.Conflicts, err)
	}
	if c := res.Conflicts[0]; c.Current != "fooBar" || !slices.Equal(c.By, []buffer.ActorID{agent}) {
		t.Fatalf("conflict %+v", c)
	}
	// Separated text is independent: undo applies.
	b, h, c = setup("\n")
	edit(t, b, human, ins(0, "foo"))
	c.tick(time.Second)
	edit(t, b, agent, ins(3, " // bar"))
	if res, err := h.Undo(human); err != nil || len(res.Conflicts) != 0 || text(b) != " // bar\n" {
		t.Fatalf("undo next to separated text gave %q, %+v, %v", text(b), res.Conflicts, err)
	}
}

// A turn whose undo conflicts stays on the stack, unchanged, and undoes
// whole once the conflict is gone.
func TestConflictedUndoKeepsTurn(t *testing.T) {
	b, h, _ := setup("a\n")
	turn := b.BeginTurn(agent)
	editTx(t, b, buffer.Tx{Actor: agent, Base: 0, Turn: turn}, ins(2, "AAAA\n"), ins(0, "BBBB\n"))
	i := strings.Index(text(b), "AAAA")
	edit(t, b, human, ins(i+2, "h"))
	for try := range 2 {
		if res, err := h.UndoTurn(turn); err != nil || len(res.Conflicts) != 1 || text(b) != "BBBB\na\nAAhAA\n" {
			t.Fatalf("conflicted undo %d: %q %+v %v", try, text(b), res.Conflicts, err)
		}
	}
	i = strings.Index(text(b), "h")
	edit(t, b, human, del(i, i+1))
	if res, err := h.UndoTurn(turn); err != nil || len(res.Conflicts) != 0 || text(b) != "a\n" {
		t.Fatalf("after the human removed their edit: %q %+v %v", text(b), res.Conflicts, err)
	}
	if undo, _ := h.Groups(agent); len(undo) != 0 {
		t.Fatalf("turn still on the stack after a full undo: %+v", undo)
	}
	if _, err := h.Redo(agent); err != nil || text(b) != "BBBB\na\nAAAA\n" {
		t.Fatalf("redo: %q %v", text(b), err)
	}
}

// Only the history can mark an entry as an undo.
func TestForgedUndoIsAnEdit(t *testing.T) {
	b, h, c := setup("abc")
	edit(t, b, human, ins(3, "def"))
	c.tick(time.Second)
	editTx(t, b, buffer.Tx{Actor: human, Base: head(b), Note: &note{g: &group{}}}, ins(0, "Z"))
	undo, redo := h.Groups(human)
	if len(undo) != 2 || len(redo) != 0 {
		t.Fatalf("an edit with someone else's note changed the stacks: undo %+v redo %+v", undo, redo)
	}
	if _, err := h.Undo(human); err != nil || text(b) != "abcdef" {
		t.Fatalf("undo of the forged entry: %q %v", text(b), err)
	}
}

// Undo after Close is refused; a Redo-kind group can be undone again.
func TestCloseAndRedoGroups(t *testing.T) {
	b, h, c := setup("")
	edit(t, b, human, ins(0, "a"))
	c.tick(time.Second)
	h.Undo(human)
	h.Redo(human)
	undo, _ := h.Groups(human)
	if len(undo) != 1 || undo[0].Kind != KindRedo {
		t.Fatalf("after undo+redo: %+v", undo)
	}
	if _, err := h.Undo(human); err != nil || text(b) != "" {
		t.Fatalf("undo of a redo: %q %v", text(b), err)
	}
	if _, err := h.UndoGroup(undo[0].ID); !errors.Is(err, ErrNothing) {
		t.Fatalf("undo of a retired group: %v", err)
	}
	h.Close()
	if _, err := h.Redo(human); !errors.Is(err, ErrClosed) {
		t.Fatalf("redo after close: %v", err)
	}
	if _, err := h.UndoGroup(1); !errors.Is(err, ErrClosed) {
		t.Fatalf("undo group after close: %v", err)
	}
	edit(t, b, human, ins(0, "z"))
	if u, r := h.Groups(human); len(u) != 0 || len(r) != 1 {
		t.Fatalf("closed history still records: %+v %+v", u, r)
	}
}

// Stacks are bounded and forgotten groups leave the indexes.
func TestMaxGroups(t *testing.T) {
	c := newClock()
	b := buffer.New(rope.FromString(""), buffer.Options{Now: c.now})
	h := New(b, Options{MaxGroups: 3})
	for i := range 10 {
		edit(t, b, human, ins(i, "x"))
		c.tick(time.Second)
	}
	undo, _ := h.Groups(human)
	h.mu.Lock()
	n := len(h.groups)
	h.mu.Unlock()
	if len(undo) != 3 || n != 3 || undo[0].Entries[0] != 8 {
		t.Fatalf("undo %+v, %d groups indexed", undo, n)
	}
}

// TestKeystrokeDuringPreview checks, by construction and counting rather
// than by timing, that previewing an undo far back does not hold the
// history's lock while it walks the log. It used to, and every Apply needs
// that lock to deliver its event to the history: keystrokes stalled 16.5 ms
// at 10k entries (DECISIONS item 4).
//
// carryHook runs at every step of the walk, on the goroutine walking. The
// test is single-threaded, so TryLock failing there means the walk itself
// holds the lock. Where it is free a keystroke is typed from the hook, as
// if at that moment: it must commit and be recorded by the history (its
// event delivered, which takes the lock) before the walk goes on, and it
// must not walk anything itself. Two previews: the first walks the group
// and the 10k entries after it, the second starts from the cache and walks
// the run after it again, with the keystrokes typed during the first.
func TestKeystrokeDuringPreview(t *testing.T) {
	buf := buffer.New(rope.FromString(benchText(1<<20)), buffer.Options{})
	h := New(buf, Options{})
	turn := buf.BeginTurn(agent)
	for i := range 20 {
		cs, _ := change.New(buf.Snapshot().Text().Len(), change.Replace{Start: 1000 + i*5000, End: 1000 + i*5000 + 10, Text: "agentcode()"})
		buf.Apply(buffer.Tx{Actor: agent, Base: buf.Snapshot().Rev(), Turn: turn, Changes: cs})
	}
	r := rand.New(rand.NewPCG(3, 4))
	key := func() {
		s := buf.Snapshot()
		p := 200_000 + r.IntN(500_000)
		cs, _ := change.New(s.Text().Len(), change.Replace{Start: p, End: p, Text: "y"})
		if _, err := buf.Apply(buffer.Tx{Actor: human, Base: s.Rev(), Changes: cs}); err != nil {
			t.Errorf("keystroke: %v", err)
		}
	}
	const typed = 10_000
	for range typed {
		key()
	}
	var (
		walked, locked, keys int
		inKey                bool
	)
	hook := func(n int) {
		if inKey {
			t.Errorf("a keystroke walked %d entries of the history", n)
			return
		}
		if !h.mu.TryLock() {
			locked += n + 1 // a step with nothing to map still runs under the lock
			return
		}
		h.mu.Unlock()
		walked += n
		inKey = true
		key()
		inKey = false
		keys++
		head := buf.Snapshot().Rev()
		h.mu.Lock()
		rec := h.rev
		h.mu.Unlock()
		if rec != head {
			t.Errorf("a keystroke typed during the preview committed revision %d, the history has recorded %d", head, rec)
		}
	}
	carryHook.Store(&hook)
	defer carryHook.Store(nil)

	undo, _ := h.Groups(agent)
	for i := range 2 {
		walked, locked = 0, 0
		if id, _, err := h.PreviewTop(agent, false); err != nil || id != undo[0].ID {
			t.Fatal(id, err)
		}
		if locked != 0 {
			t.Errorf("preview %d walked %d entries holding the history's lock", i, locked)
		}
		if walked < typed {
			t.Errorf("preview %d walked %d entries without the lock, want at least the %d typed after the group", i, walked, typed)
		}
	}
	if keys < 2 {
		t.Fatalf("only %d keystrokes typed during the previews", keys)
	}
}

// Undo from a subscriber is refused with an error instead of waiting for
// its own entry forever.
func TestUndoFromSubscriberRefused(t *testing.T) {
	b, h, _ := setup("abc")
	edit(t, b, human, ins(3, "d"))
	errs := make(chan error, 1)
	b.Subscribe(func(ev buffer.Event) {
		if ev.Entry.Actor == agent {
			_, err := h.Undo(human)
			errs <- err
		}
	})
	done := make(chan struct{})
	go func() { edit(t, b, agent, ins(0, "x")); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Undo from a subscriber hangs")
	}
	if err := <-errs; !errors.Is(err, ErrInSubscriber) {
		t.Fatalf("Undo from a subscriber: %v", err)
	}
	if _, err := h.Undo(human); err != nil || text(b) != "xabc" {
		t.Fatalf("Undo afterwards: %q %v", text(b), err)
	}
}
