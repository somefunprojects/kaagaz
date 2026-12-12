package mbuf

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// closingDisk closes a file's document when its last hold goes, as the
// workspace does for a clean file: holding it again reads it afresh.
type closingDisk struct{ *fakeDisk }

func (c closingDisk) Release(p string) {
	c.fakeDisk.Release(p)
	if d := c.docs[p]; d != nil {
		d.Close()
		delete(c.docs, p)
	}
}

// replace puts text in place of the first occurrence of old in doc's buffer.
func replace(t *testing.T, doc *view.Document, old, text string) {
	t.Helper()
	cur := doc.Buf.Snapshot()
	at := strings.Index(cur.Text().String(), old)
	if at < 0 {
		t.Fatalf("no %q in %q", old, cur.Text().String())
	}
	cs, err := change.New(cur.Text().Len(), change.Replace{Start: at, End: at + len(old), Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: cur.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
}

// shown is the text of the lines item i shows now.
func shown(t *testing.T, m *MB, i int) string {
	t.Helper()
	it := m.Snapshot().Item(i)
	f, l := window(t, it)
	text := it.Text.Doc.Buf.Snapshot().Text()
	end := text.Len()
	if l+1 < text.LineCount() {
		end = text.LineStart(l + 1)
	}
	return text.Slice(text.LineStart(f), end).String()
}

func state(m *MB, key string) string {
	s, why := m.State(key)
	if why != "" {
		return s.String() + " " + why
	}
	return s.String()
}

// Live: a focus whose text is deleted is flagged and stays at the collapse
// point; a copy of its text written elsewhere is never picked up, by a
// rebuild or by the consumer setting the same entries again.
func TestLiveDeletedIsNeverPlaced(t *testing.T) {
	d := newDisk(map[string]string{"a": "l1\nkey line\nl3\nl4\n"})
	m := New(d)
	defer m.Close()
	es := []Entry{code("x", "a", 2, 2)}
	m.Set(es)
	doc := d.docs["a"]
	replace(t, doc, "key line\n", "")
	replace(t, doc, "l4\n", "l4\nkey line\n")
	for range 2 {
		m.Rebuild()
		m.Set(es)
		if got := state(m, "x"); got != "deleted text deleted · was: key line" {
			t.Fatalf("state %q", got)
		}
		if got := shown(t, m, 0); got != "l3\n" {
			t.Fatalf("the window moved to %q: it stays at the collapse point", got)
		}
	}
}

// Let go and read again: the excerpt is found by its anchor where its text
// moved, not by its line numbers; a Deleted one too, if its text is back.
func TestRebindAfterRelease(t *testing.T) {
	fd := newDisk(map[string]string{"a": "l1\nkey line\nnext\nl4\n", "b": "b\n"})
	d := closingDisk{fd}
	m := New(d)
	defer m.Close()
	es := []Entry{code("x", "a", 2, 3)}
	m.Set(es)
	m.Set([]Entry{code("y", "b", 1, 1)})
	if fd.docs["a"] != nil {
		t.Fatal("a is still open")
	}
	fd.texts["a"] = "new\nnew\nnew\nl1\nkey line\nnext\nl4\n"
	m.Set(es)
	if got := state(m, "x"); got != "live" {
		t.Fatalf("state %q", got)
	}
	if got := shown(t, m, 0); got != "key line\nnext\n" {
		t.Fatalf("shows %q, want the moved text", got)
	}
	if a := m.Anchors("x"); len(a) != 1 || a[0].Quote != "key line\nnext\n" || !a[0].Unique {
		t.Fatalf("anchors %+v", a)
	}
}

// Gone: the quote now twice, absent, or (a short line) not unique when
// first bound though unique now: never the other copy. A Gone item is not
// placed again by a rebuild on the same buffer, only at the next Set.
func TestRebindGone(t *testing.T) {
	fd := newDisk(map[string]string{
		"twice":  "a\nonce\nb\n",
		"absent": "a\nhere\nb\n",
		"short":  "f {\n}\ng {\n}\n",
		"b":      "b\n",
	})
	d := closingDisk{fd}
	m := New(d)
	defer m.Close()
	es := []Entry{code("t", "twice", 2, 2), code("a", "absent", 2, 2), code("s", "short", 2, 2)}
	m.Set(es)
	m.Set([]Entry{code("y", "b", 1, 1)})
	fd.texts["twice"] = "a\nonce\nb\nonce\n"
	fd.texts["absent"] = "a\nb\n"
	fd.texts["short"] = "f {\ng {\n}\n" // the bound "}" deleted; the other kept
	m.Set(es)
	for key, want := range map[string]string{
		"t": "gone quote-ambiguous", "a": "gone quote-not-found", "s": "gone quote-ambiguous",
	} {
		if got := state(m, key); got != want {
			t.Errorf("%s: %q, want %q", key, got, want)
		}
	}
	if it := m.Snapshot().Item(0); it.Head == nil || !strings.Contains(it.Head.Cells[0].Text, "was: once") {
		t.Fatalf("a gone item shows its quote: %+v", it)
	}
	// one copy taken out: a rebuild does not place it; the next Set does
	replace(t, fd.docs["twice"], "b\nonce\n", "b\n")
	m.Rebuild()
	if got := state(m, "t"); got != "gone quote-ambiguous" {
		t.Fatalf("rebuild placed a Gone item: %q", got)
	}
	m.Set(es)
	if got := state(m, "t"); got != "live" {
		t.Fatalf("after Set: %q", got)
	}
}

// A consumer keeps the anchors with its source (MB.Anchors) and hands them
// back to another multibuffer (Code.Anchors): found by them, not by the
// lines, which point elsewhere now.
func TestAnchorsFromSource(t *testing.T) {
	fd := newDisk(map[string]string{"a": "l1\nkey line\nl3\n"})
	m := New(closingDisk{fd})
	m.Set([]Entry{code("x", "a", 2, 2)})
	an := m.Anchors("x")
	m.Close()
	fd.texts["a"] = "l0\nl1\nl3\nkey line\n"
	m2 := New(closingDisk{fd})
	defer m2.Close()
	e := code("x", "a", 2, 2)
	e.Code.Anchors = an
	m2.Set([]Entry{e})
	if got := shown(t, m2, 0); got != "key line\n" {
		t.Fatalf("shows %q, want the anchored line", got)
	}
	// the anchors of the first bind are kept, not stamped again
	if a := m2.Anchors("x"); len(a) != 1 || a[0].Anchor != an[0].Anchor {
		t.Fatalf("anchors %+v", a)
	}
	// a short line not unique when stamped is never found
	bad := an[0]
	bad.Unique = false
	if _, why, q := rebind(&bound{anchors: []Anchor{bad}, quote: []string{"key line"}}, "key line\n"); why != comments.ReasonQuoteAmbiguous || q != "key line" {
		t.Fatalf("not unique at bind: %q %q", why, q)
	}
}
