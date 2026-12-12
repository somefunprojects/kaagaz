package mbuf

import (
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// An Own entry is the consumer's text, never a file's: whatever path it
// says, its item has none, and nothing of it is held, capped or read.
func TestOwnEntryIsNoFile(t *testing.T) {
	d := newDisk(map[string]string{"a": five})
	m := New(d)
	m.MaxFiles = 1
	doc := view.NewDocument("old\ntext\n", buffer.Options{})
	m.Set([]Entry{{Key: "own", Own: &view.TextItem{Doc: doc, Path: "a", Locked: "old version"}}, code("x", "a", 1, 2)})
	s := m.Snapshot()
	if s.Len() != 2 {
		t.Fatalf("%d items", s.Len())
	}
	own := s.Item(0)
	if own.Text == nil || own.Text.Doc != doc || own.Text.Path != "" || own.Text.Locked == "" || own.EstLines != 3 {
		t.Fatalf("own item: %+v", own.Text)
	}
	if m.PathOf(own.ID) != "" {
		t.Error("PathOf names a file")
	}
	if _, _, ok := m.TargetOf(own.ID); ok {
		t.Error("TargetOf has a target")
	}
	if _, ok := m.Enter(own.ID); ok {
		t.Error("entered as a file")
	}
	if st, _ := m.State("x"); st != Live {
		t.Errorf("the one file under a cap of 1 is %v: the own entry took its place", st)
	}
	if got := d.holds(); !slices.Equal(got, []string{"a"}) {
		t.Errorf("held %v", got)
	}
	if live, copies := m.Counts(); live != 1 || copies != 0 {
		t.Errorf("counts %d live %d copies", live, copies)
	}
	m.Close()
}
