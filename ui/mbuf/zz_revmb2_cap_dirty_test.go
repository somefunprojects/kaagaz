package mbuf

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// Reviewer R42 (multibuffer step 2), LOW; found by an independent reviewer,
// re-run and kept. Not an edit fork: the copy is
// locked, and in the window a copy in view turns live at the next frame
// (Seen). What the person sees: their dirty file's excerpt, past the cap,
// shows the disk text without their edits, "not live", until painted.
//
// A file already open with unsaved edits is one of the files the cap keeps
// live ("those held with unsaved edits first", DECISIONS step 2 item 4).
// Even before any excerpt of it was built, its document must be acquired;
// otherwise the multibuffer makes a second, read-only Document from the
// disk and shows text the person has already changed.
func TestZZDSCapHidesAnUnsavedDocument(t *testing.T) {
	d := newDisk(map[string]string{"a": five, "b": five})
	b := d.docs["b"]
	if b == nil {
		b = view.NewDocument(five, buffer.Options{})
		d.docs["b"] = b
	}
	cur := b.Buf.Snapshot()
	cs, err := change.New(cur.Text().Len(), change.Replace{Start: 0, End: 0, Text: "Z"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Buf.Apply(buffer.Tx{Actor: view.Human, Base: cur.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
	if !b.Modified() {
		t.Fatal("b is not modified")
	}

	m := New(d)
	m.MaxFiles = 1
	m.Set([]Entry{code("x", "a", 1, 2), code("y", "b", 3, 4)})
	st, why := m.State("y")
	if st != Live {
		t.Fatalf("b has unsaved edits and is held with them, but its item is %v (%q)", st, why)
	}
	// and the item must be on b's own document, not a copy read from disk
	s := m.Snapshot()
	it := s.Item(s.Len() - 1)
	if it.Text == nil || it.Text.Doc != b {
		t.Fatalf("the excerpt of b is a second document, not the one with the edits")
	}
	m.Close()
}
