package history

import (
	"strings"
	"testing"
	"time"
)

// Ghost-comment review: a comment on a long name; the person backspaces n bytes off
// its end, one key at a time (one undo group of n entries), leaving the
// rest. One undo must put the comment back on all of the text it was on.
// Each backspace takes the comment's last byte, so the end has n ghosts.
func TestZZFableGhostBackspaceTailThenUndo(t *testing.T) {
	for _, n := range []int{3, 8, 9, 10, 14} {
		const word = "abcdefghijklmnopqrst"
		b, h, c := setup("x " + word + " y\n")
		id := addComment(t, b, word)
		end := strings.Index(text(b), " y")
		for k := range n {
			edit(t, b, human, del(end-k-1, end-k))
			c.tick(50 * time.Millisecond)
		}
		if got := on(t, b, id); got != word[:len(word)-n] {
			t.Fatalf("n=%d after backspace: on %q", n, got)
		}
		c.tick(time.Second)
		gUndo(h, human)
		if text(b) != "x "+word+" y\n" {
			t.Fatalf("n=%d: undo left %q", n, text(b))
		}
		if got := on(t, b, id); got != word {
			t.Errorf("n=%d backspaces off the comment's end, one undo: comment on %q, want %q", n, got, word)
		}
	}
}

// The same from the front: forward delete n bytes off the comment's start.
func TestZZFableGhostDeleteHeadThenUndo(t *testing.T) {
	for _, n := range []int{3, 9, 14} {
		const word = "abcdefghijklmnopqrst"
		b, h, c := setup("x " + word + " y\n")
		id := addComment(t, b, word)
		at := strings.Index(text(b), word)
		for range n {
			edit(t, b, human, del(at, at+1))
			c.tick(50 * time.Millisecond)
		}
		c.tick(time.Second)
		gUndo(h, human)
		if got := on(t, b, id); got != word {
			t.Errorf("n=%d forward deletes off the comment's start, one undo: comment on %q, want %q (text %q)", n, got, word, text(b))
		}
	}
}

// Separate undo groups: n cuts, each taking the comment's last word, then n
// undos. After all of them the text is as it was and so must the comment be.
func TestZZFableGhostManyCutsManyUndos(t *testing.T) {
	for _, n := range []int{4, 9, 12} {
		var words []string
		for k := range n + 2 {
			words = append(words, strings.Repeat(string(rune('a'+k)), 3))
		}
		quote := strings.Join(words, " ")
		b, h, c := setup("x " + quote + " y\n")
		id := addComment(t, b, quote)
		for k := range n {
			c.tick(time.Second)
			cut(t, b, " "+words[len(words)-1-k])
		}
		c.tick(time.Second)
		for range n {
			gUndo(h, human)
		}
		if text(b) != "x "+quote+" y\n" {
			t.Fatalf("n=%d: undos left %q", n, text(b))
		}
		if got := on(t, b, id); got != quote {
			t.Errorf("n=%d cuts off the comment's end, n undos: comment on %q, want %q", n, got, quote)
		}
	}
}
