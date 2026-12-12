package history

import (
	"strings"
	"testing"
	"time"
)

// Fix round 2 attacks: one end of a comment deleted key by key, n times,
// in one undo group and in n groups; both ends in turn; past the ghost
// bound; a re-stamp in the middle. Undo brings it back whole, or (past the
// bound) leaves it detached: never attached on a shorter range.
func TestGhostDepthOneEnd(t *testing.T) {
	for _, n := range []int{1, 8, 9, 50, 300} {
		for _, groups := range []bool{false, true} {
			for _, head := range []bool{false, true} {
				word := strings.Repeat("abcdefghij", 31)[:310]
				b, h, c := setup("x " + word + " y\n")
				id := addComment(t, b, word)
				for k := range n {
					at := strings.Index(text(b), " y") - 1
					if head {
						at = 2
					}
					edit(t, b, human, del(at, at+1))
					c.tick(map[bool]time.Duration{false: 50 * time.Millisecond, true: time.Second}[groups])
					_ = k
				}
				c.tick(time.Second)
				undos := 1
				if groups {
					undos = n
				}
				for range undos {
					gUndo(h, human)
				}
				if text(b) != "x "+word+" y\n" || on(t, b, id) != word {
					t.Errorf("n=%d groups=%v head=%v: %q, on %q", n, groups, head, text(b), on(t, b, id))
				}
				gRedo(h, human)
				gUndo(h, human)
				if on(t, b, id) != word {
					t.Errorf("n=%d groups=%v head=%v, redo and undo: on %q", n, groups, head, on(t, b, id))
				}
			}
		}
	}
}

func TestGhostDepthBothEndsInTurn(t *testing.T) {
	word := strings.Repeat("0123456789", 10)
	b, h, c := setup("x " + word + " y\n")
	id := addComment(t, b, word)
	for k := range 60 {
		at := 2
		if k%2 == 1 {
			at = strings.Index(text(b), " y") - 1
		}
		edit(t, b, human, del(at, at+1))
		c.tick(50 * time.Millisecond)
	}
	c.tick(time.Second)
	// Edits at two places do not join one group: undo until the text is back,
	// each state on the way the one just before the edit undone.
	for k := 0; text(b) != "x "+word+" y\n" && k < 60; k++ {
		gUndo(h, human)
		if got := on(t, b, id); got == "" || !strings.Contains(word, got) {
			t.Fatalf("undo %d: on %q", k+1, got)
		}
	}
	if got := on(t, b, id); got != word {
		t.Fatalf("on %q", got)
	}
}

// Past the bound the oldest ghosts are gone: undo must not attach the
// comment on less than it had.
func TestGhostDepthPastTheBound(t *testing.T) {
	word := strings.Repeat("abcdefghij", 120)
	b, h, c := setup("x " + word + " y\n")
	id := addComment(t, b, word)
	for range 1100 {
		at := strings.Index(text(b), " y") - 1
		edit(t, b, human, del(at, at+1))
		c.tick(50 * time.Millisecond)
	}
	c.tick(time.Second)
	gUndo(h, human)
	if text(b) != "x "+word+" y\n" {
		t.Fatal("premise: one undo did not give the text back")
	}
	if got := on(t, b, id); got != "" {
		t.Fatalf("past the bound: attached on %d bytes of %d, want detached (its oldest ghosts are gone)", len(got), len(word))
	}
	gRedo(h, human)
	gUndo(h, human)
	if got := on(t, b, id); got != "" {
		t.Fatalf("redo, undo: attached on %d bytes of %d", len(got), len(word))
	}
}

// A re-stamp between the deletions and the undo carries every ghost.
func TestGhostDepthAcrossARestamp(t *testing.T) {
	word := strings.Repeat("abcdefghij", 6)
	b, h, c := setup("x " + word + " y\n" + strings.Repeat("\n", 10))
	id := addComment(t, b, word)
	for range 40 {
		at := strings.Index(text(b), " y") - 1
		edit(t, b, human, del(at, at+1))
		c.tick(50 * time.Millisecond)
	}
	c.tick(time.Second)
	end := len(text(b))
	for i := range 1100 { // another actor, far away: re-stamps
		edit(t, b, agent, ins(end+i, "z"))
	}
	if !waitRestamp(b, id) {
		t.Fatal("no re-stamp")
	}
	gUndo(h, human)
	if got := on(t, b, id); got != word {
		t.Fatalf("on %q", got)
	}
}
