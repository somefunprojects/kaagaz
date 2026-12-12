package mbuf

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// When a read-only copy past MaxFiles is promoted to live (Seen) and its
// Acquire fails (e.g. file deleted/unreadable), the item must report the read
// failure in its place instead of keeping the stale copy forever.
func TestZZNeonPromotedCopyFailedReadSaysFailed(t *testing.T) {
	d := newDisk(map[string]string{"a": "a1\na2\n", "b": "b1\nb2\n"})
	m := New(d)
	m.MaxFiles = 1
	defer m.Close()

	m.Set([]Entry{code("a", "a", 1, 1), code("b", "b", 1, 1)})
	if st, _ := m.State("b"); st != Copy {
		t.Fatalf("initial b state = %v, want Copy", st)
	}

	// b disappears from disk before being promoted to live.
	delete(d.texts, "b")
	bid, _ := m.ID("b")
	if !m.Seen([]view.ItemID{bid}) {
		t.Fatal("Seen(b) returned false, want true")
	}
	m.Rebuild()

	st, why := m.State("b")
	if st == Copy {
		t.Fatalf("b state after failed Acquire = Copy (%q), want read failure (not stale copy)", why)
	}
	if !strings.Contains(why, "no such file") {
		t.Fatalf("b failure reason = %q, want 'no such file'", why)
	}
}

// When another view or agent inserts lines inside a folded excerpt's focus,
// Recount must rebuild so the folded head's "⋯ N lines · unfold" count matches
// the file's current text.
func TestZZNeonFoldedHiddenLinesRecount(t *testing.T) {
	d := newDisk(map[string]string{"a": "l1\nl2\nl3\nl4\nl5\n"})
	m := New(d)
	m.Edges = true
	defer m.Close()

	m.Set([]Entry{
		{Key: "ha", Head: &view.HeadRow{Kind: view.HeadFile}, Of: "a"},
		code("a", "a", 2, 3),
	})
	ha, _ := m.ID("ha")
	m.FoldHead(ha)

	headText := func() string {
		s := m.Snapshot()
		for i := range s.Len() {
			it := s.Item(i)
			if it.ID == ha && it.Head != nil {
				var parts []string
				for _, c := range it.Head.Cells {
					if c.Text != "" {
						parts = append(parts, c.Text)
					}
				}
				return strings.Join(parts, " ")
			}
		}
		return ""
	}
	if got := headText(); !strings.Contains(got, "2 lines") {
		t.Fatalf("initial folded head = %q, want 2 lines", got)
	}

	// Another view inserts 3 lines inside the focus (between l2 and l3):
	// lines above (1) and below (2) the excerpt do not change, only its own lines.
	buf := d.docs["a"].Buf
	snap := buf.Snapshot()
	off := snap.Text().LineStart(2)
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: off, End: off, Text: "n1\nn2\nn3\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}

	m.Recount()
	if got := headText(); !strings.Contains(got, "5 lines") {
		t.Fatalf("folded head after Recount = %q, want 5 lines", got)
	}
}
