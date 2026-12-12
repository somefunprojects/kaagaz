package comments

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

func mustCS(t *testing.T, n, start, end int, text string) change.Set {
	t.Helper()
	cs, err := change.New(n, change.Replace{Start: start, End: end, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// Ghost-comment review at the Book: a sent comment and a draft on long names; the
// person backspaces ten bytes off each one's end, key by key, then undoes.
// The text is as it was, so both are Current on all of it, and what is
// sealed for the harness says so (not Changed with a shorter text).
func TestZZFableGhostBookBackspaceTailUndo(t *testing.T) {
	const name = "computeTotalWithDiscounts"
	src := "package a\n\nvar a = " + name + "\n"
	b, buf, h := ghostSetup(t, src)
	i := strings.Index(src, name)
	draft := must(b.Add("a.go", sel(buf, i, i+len(name)), "rename?", Human))(t)
	for k := range 10 {
		end := i + len(name) - k
		edit(t, buf, end-1, end, "")
	}
	for range 10 {
		if str(buf) == src {
			break
		}
		must(hUndo(h)(1))(t)
	}
	if str(buf) != src {
		t.Fatalf("undo left %q", str(buf))
	}
	if got, want := status(t, b, draft.ID, buf), `current "`+name+`"`; got != want {
		t.Errorf("after backspaces and undo: %s, want %s", got, want)
	}
	bt := must(b.Seal(SealOptions{}))(t)
	if it := bt.Items[0]; it.Status != Current || it.NowText != "" {
		t.Errorf("sealed for the harness: status %s, text now %q; the file has %q unchanged", it.Status, it.NowText, name)
	}
}

// A draft made on a stale selection: the person selected "old text" at a
// revision, the agent deleted that line before the comment was added (born
// orphaned), and the agent's turn is then undone: the very bytes the person
// selected are back. The draft is on them again (promise 1: every view).
func TestZZFableGhostBookStaleSelectionAgentUndo(t *testing.T) {
	t.Skip("listed limit (manager): draft born orphaned on a stale selection stays orphaned")
	src := "aa\nold text\nbb\n"
	b, buf, h := ghostSetup(t, src)
	seen := sel(buf, 3, 11)
	turn := buf.BeginTurn(2)
	snap := buf.Snapshot()
	cs := mustCS(t, snap.Text().Len(), 3, 12, "")
	if _, err := buf.Apply(buffer.Tx{Actor: 2, Turn: turn, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	buf.EndTurn(turn)
	c := must(b.Add("a.go", seen, "why?", Human))(t)
	if got := status(t, b, c.ID, buf); got != "orphaned" {
		t.Fatalf("born: %s", got)
	}
	if _, err := h.UndoTurn(turn); err != nil {
		t.Fatal(err)
	}
	if str(buf) != src {
		t.Fatalf("undo turn left %q", str(buf))
	}
	if got := status(t, b, c.ID, buf); got != `current "old text"` {
		t.Errorf("after the agent's turn is undone: %s, want current \"old text\"", got)
	}
}
