package mbuf

import (
	"strings"
	"testing"
)

// Reviewer (rev-undo): rebind is by unique WHOLE-line anchors, never a
// guess. comments.Place finds the quote as a substring, so a bound line
// "x = 1" is found inside another line "max = 1" (unique there as a
// substring) and the excerpt is attached to that other line, from the
// middle of it. A whole-line anchor must match only at a line start
// (and end at a line end): here the item is to be Gone (quote-not-found).
func TestZZRevUndoRebindMidLine(t *testing.T) {
	cases := []struct {
		name, before, after string
		first, last         int
	}{
		{"inside a longer line", "a\nx = 1\nb\n", "a\nmax = 1\nb\n", 2, 2},
		{"last line, no newline, inside a longer line", "a\nkey", "a\nmonkey\n", 2, 2},
		{"two lines, inside longer ones", "a\nx = 1\ny = 2\nb\n", "a\nmax = 1\ny = 2\nb\n", 2, 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fd := newDisk(map[string]string{"a": c.before, "b": "b\n"})
			m := New(closingDisk{fd})
			defer m.Close()
			es := []Entry{code("x", "a", c.first, c.last)}
			m.Set(es)
			m.Set([]Entry{code("y", "b", 1, 1)}) // a is let go and closed
			if fd.docs["a"] != nil {
				t.Fatal("a is still open")
			}
			fd.texts["a"] = c.after
			m.Set(es)
			if got := state(m, "x"); !strings.HasPrefix(got, "gone") {
				it := m.Snapshot().Item(0)
				text := it.Text.Doc.Buf.Snapshot().Text().String()
				t.Fatalf("state %q: the excerpt was rebound to other text (shows %q of %q); a whole-line anchor matched mid-line",
					got, shown(t, m, 0), text)
			}
		})
	}
}

// Held (checked): trailing whitespace changed, the file emptied, or the
// line moved leave the item Gone or bound to exactly the same line.
func TestZZRevUndoRebindHeld(t *testing.T) {
	cases := []struct {
		name, before, after, want string
	}{
		{"trailing space added", "a\nkey line\nb\n", "a\nkey line  \nb\n", "gone"},
		{"file emptied", "a\nkey line\nb\n", "", "gone"},
		{"moved", "a\nkey line\nb\n", "z\nz\na\nkey line\nb\n", "live"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fd := newDisk(map[string]string{"a": c.before, "b": "b\n"})
			m := New(closingDisk{fd})
			defer m.Close()
			es := []Entry{code("x", "a", 2, 2)}
			m.Set(es)
			m.Set([]Entry{code("y", "b", 1, 1)})
			fd.texts["a"] = c.after
			m.Set(es)
			got := state(m, "x")
			if !strings.HasPrefix(got, c.want) {
				t.Fatalf("state %q, want %s", got, c.want)
			}
			if c.want == "live" && shown(t, m, 0) != "key line\n" {
				t.Fatalf("shows %q", shown(t, m, 0))
			}
		})
	}
}
