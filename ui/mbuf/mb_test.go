package mbuf

import (
	"errors"
	"path"
	"slices"
	"sort"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/view"
)

// fakeDisk is a host of scratch documents that counts holds.
type fakeDisk struct {
	texts  map[string]string
	docs   map[string]*view.Document
	held   map[string]bool
	copied []string
	tabs   map[string]bool  // files open in a tab (Open)
	sess   *history.Session // its own: tests may run side by side (history.Session)
}

func newDisk(texts map[string]string) *fakeDisk {
	return &fakeDisk{texts: texts, docs: map[string]*view.Document{}, held: map[string]bool{}, tabs: map[string]bool{}}
}

func (f *fakeDisk) Acquire(p string) (*view.Document, error) {
	t, ok := f.texts[p]
	if !ok {
		return nil, errors.New("no such file")
	}
	if f.docs[p] == nil {
		f.docs[p] = view.NewDocument(t, buffer.Options{})
		if f.sess == nil {
			f.sess = history.NewSession()
		}
		f.docs[p].Hist.SetSession(f.sess)
	}
	f.held[p] = true
	return f.docs[p], nil
}

func (f *fakeDisk) Release(p string) { delete(f.held, p) }

func (f *fakeDisk) Name(p string) (string, error) { return path.Clean(p), nil }

// Open is a document the person has open (Buffers.Open): one marked open
// in a tab, or with unsaved edits.
func (f *fakeDisk) Open(p string) *view.Document {
	if d := f.docs[p]; d != nil && (f.tabs[p] || d.Modified()) {
		return d
	}
	return nil
}

// Two spellings of one file are one file: one hold, and dropping the entry
// of one spelling keeps the hold of the other's live excerpt.
func TestSpellingsAreOneFile(t *testing.T) {
	d := newDisk(map[string]string{"a": five})
	m := New(d)
	m.Set([]Entry{code("x", "a", 1, 2), code("y", "./a", 3, 3)})
	if got := m.Files(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("files %v, want [a]", got)
	}
	m.Set([]Entry{code("x", "a", 1, 2)})
	if !d.held["a"] || !m.Shows(d.docs["a"]) {
		t.Fatalf("the live excerpt of a lost its hold: held %v", d.holds())
	}
	if it := m.Snapshot().Item(0); it.Text == nil || it.Text.Path != "a" {
		t.Fatalf("item path is not the file's name: %+v", it.Text)
	}
	m.Close()
	if len(d.holds()) != 0 {
		t.Fatalf("held after Close: %v", d.holds())
	}
}

func (f *fakeDisk) Copy(p string) (string, error) {
	f.copied = append(f.copied, p)
	return f.texts[p], nil
}

func (f *fakeDisk) holds() []string {
	var out []string
	for p := range f.held {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func code(key, path string, first, last int) Entry {
	return Entry{Key: key, Code: &Code{Path: path, Ranges: []Lines{{first, last}}}}
}

func window(t *testing.T, it view.Item) (int, int) {
	t.Helper()
	if it.Kind != view.TextWindow || it.Text == nil || it.Text.Window == nil {
		t.Fatalf("item %d is not a text window: %+v", it.ID, it)
	}
	w, ok := it.Text.Window(it.Text.Doc.Buf.Snapshot())
	if !ok {
		t.Fatalf("item %d has no window", it.ID)
	}
	return w.First, w.Last
}

const five = "l1\nl2\nl3\nl4\nl5\n"

// A rebuild keeps every key's item, and a live excerpt keeps its window
// counts (the reader's own edit moved them); a file no item shows any more
// is released, and Close releases the rest.
func TestSetKeepsIdentityAndReleases(t *testing.T) {
	d := newDisk(map[string]string{"a": five, "b": five})
	m := New(d)
	head := Entry{Key: "h", Head: &view.HeadRow{Kind: view.HeadFile, Cells: []view.HeadCell{{Text: "a"}}}}
	m.Set([]Entry{head, code("x", "a", 2, 3), code("y", "b", 1, 1)})
	s := m.Snapshot()
	if s.Len() != 3 {
		t.Fatalf("%d items, want 3", s.Len())
	}
	if f, l := window(t, s.Item(1)); f != 1 || l != 2 {
		t.Fatalf("a:2-3 shows lines %d-%d (from 0), want 1-2", f, l)
	}
	if got := d.holds(); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("held %v", got)
	}
	ids := []view.ItemID{s.Item(0).ID, s.Item(1).ID, s.Item(2).ID}
	x := m.lives["x"].X
	// the reader's own edit: the window is to show lines 1-3 (from 0)
	x.OwnEdit(d.docs["a"].Buf.Snapshot(), 1, 3)

	m.Set([]Entry{head, code("x", "a", 2, 3)})
	s = m.Snapshot()
	if s.Len() != 2 || s.Item(0).ID != ids[0] || s.Item(1).ID != ids[1] {
		t.Fatalf("IDs moved: %d items, %d %d (were %v)", s.Len(), s.Item(0).ID, s.Item(1).ID, ids)
	}
	if m.lives["x"].X != x {
		t.Fatal("the excerpt was made again: its counts are lost")
	}
	if f, l := window(t, s.Item(1)); f != 1 || l != 3 {
		t.Fatalf("after the rebuild a:2-3 shows %d-%d, want the reader's 1-3", f, l)
	}
	if got := d.holds(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("b is shown by no item and still held: %v", got)
	}
	if id, ok := m.ID("y"); ok {
		t.Fatalf("y left and still has an ID: %d", id)
	}
	m.Close()
	if got := d.holds(); len(got) != 0 {
		t.Fatalf("held after Close: %v", got)
	}
}

// Past the cap, items are read-only copies of the disk text, with a row
// saying so; a copy the reader sees takes the place of the file seen least
// lately, and the excerpt edits the file's own document.
func TestCapCopiesAndSeen(t *testing.T) {
	d := newDisk(map[string]string{"a": five, "b": five})
	m := New(d)
	m.MaxFiles = 1
	m.Set([]Entry{code("x", "a", 1, 2), code("y", "b", 3, 4)})
	if st, _ := m.State("x"); st != Live {
		t.Fatalf("x is %v", st)
	}
	st, why := m.State("y")
	if st != Copy || why == "" {
		t.Fatalf("y is %v (%q), want a copy", st, why)
	}
	s := m.Snapshot()
	if s.Len() != 3 || s.Item(1).Kind != view.Header || s.Item(2).Text.Locked == "" {
		t.Fatalf("a copy is a 'not live' row and locked text: %d items", s.Len())
	}
	if f, l := window(t, s.Item(2)); f != 2 || l != 3 {
		t.Fatalf("the copy of b:3-4 shows %d-%d, want 2-3", f, l)
	}
	if got := d.holds(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("held %v, want only a (the cap)", got)
	}
	yID, _ := m.ID("y")
	if !m.Seen([]view.ItemID{yID}) {
		t.Fatal("a copy in view is not due to be live")
	}
	m.Rebuild()
	if st, _ := m.State("y"); st != Live {
		t.Fatalf("seen, y is %v", st)
	}
	if st, _ := m.State("x"); st != Copy {
		t.Fatalf("x gave its place: it is %v", st)
	}
	if got := d.holds(); !slices.Equal(got, []string{"b"}) {
		t.Fatalf("held %v, want b", got)
	}
	if m.Seen([]view.ItemID{yID}) {
		t.Fatal("seen again, a live item asks for another build")
	}
	if it := m.Snapshot().Item(m.Snapshot().Len() - 1); it.Text == nil || it.Text.Doc != d.docs["b"] {
		t.Fatal("the live excerpt of b is not on b's own document")
	}
	m.Close()
}

// A file with unsaved edits keeps its place in the cap: a copy would hide
// the edits.
func TestCapKeepsDirtyLive(t *testing.T) {
	d := newDisk(map[string]string{"a": five, "b": five})
	m := New(d)
	m.MaxFiles = 1
	m.Set([]Entry{code("x", "a", 1, 2), code("y", "b", 3, 4)})
	a := d.docs["a"]
	cur := a.Buf.Snapshot()
	cs, err := change.New(cur.Text().Len(), change.Replace{Start: 0, End: 0, Text: "Z"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Buf.Apply(buffer.Tx{Actor: view.Human, Base: cur.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil || !a.Modified() {
		t.Fatalf("the edit: %v (modified %v)", err, a.Modified())
	}
	yID, _ := m.ID("y")
	m.Seen([]view.ItemID{yID})
	m.Rebuild()
	if st, _ := m.State("x"); st != Live {
		t.Fatalf("a has unsaved edits and x is %v", st)
	}
	m.Close()
}
