package docview

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/diffcore"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

func ledgerOf(t *testing.T, files map[string][2]string) *ledger.Ledger {
	t.Helper()
	cs := &changeset.ChangeSet{Base: changeset.Rev{Tree: "base1"}}
	for _, p := range []string{"a.go", "b.go", "c_test.go"} {
		pair, ok := files[p]
		if !ok || pair[0] == pair[1] {
			continue
		}
		r, err := diffcore.Diff(context.Background(), bytetext.New([]byte(pair[0])), bytetext.New([]byte(pair[1])), diffcore.Options{})
		if err != nil {
			t.Fatal(err)
		}
		f := &changeset.FileChange{Status: changeset.Modified, OldPath: p, NewPath: p, Content: changeset.Text}
		for _, h := range r.Hunks {
			f.Changes = append(f.Changes, changeset.Change{Kind: changeset.KindHunk, Path: p, Hunks: []diffcore.Hunk{h}})
		}
		cs.Files = append(cs.Files, f)
	}
	l, err := ledger.Build(cs)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestFlatSource(t *testing.T) {
	files := map[string][2]string{"a.go": {"one\n", "two\n"}, "c_test.go": {"t\n", "t\nu\n"}}
	s, err := reviewdoc.Open(reviewdoc.NewMemStore(), ledgerOf(t, files), reviewdoc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	src := NewFlat(s.Doc)
	snap := src.Current()
	if src.Current() != snap {
		t.Fatal("an unchanged document gave a new snapshot")
	}
	if snap.Len() != 1 || snap.Doc() != s.Doc() {
		t.Fatalf("%d items", snap.Len())
	}
	e := snap.Entry(0)
	text := e.Text
	for _, want := range []string{"== Code: 0 of 1 items reviewed", "== Tests: 0 of 1 items reviewed", "[ ] a.go  modified", "-one\n+two\n", "tags: test file", "+u\n"} {
		if !strings.Contains(text, want) {
			t.Fatalf("flat text lacks %q:\n%s", want, text)
		}
	}
	// Every line of the text is in the line map, at its offset, with its
	// row; the blank line between rows has none.
	off := 0
	for _, ref := range e.Lines {
		if ref.Start != off || text[off:off+len(ref.Line.Text)] != ref.Line.Text {
			t.Fatalf("line at %d (want %d): %q", ref.Start, off, ref.Line.Text)
		}
		if (ref.Row == nil) != (ref.Line.Text == "") {
			t.Fatalf("line %q at %d: row %v", ref.Line.Text, ref.Start, ref.Row)
		}
		off += len(ref.Line.Text) + 1
	}
	if off != len(text) {
		t.Fatalf("the lines end at %d of %d", off, len(text))
	}
	at := strings.Index(text, "+two")
	var found bool
	for _, ref := range e.Lines {
		if ref.Start == at {
			it, ok := ref.Row.(*reviewdoc.ItemRow)
			found = ok && ref.Line.Kind == reviewdoc.LineNew && it.Item.Header.Title == "a.go"
		}
	}
	if !found {
		t.Fatal("the line +two is not a new line of a.go's item")
	}
	// Marking moves the document on: a new snapshot with the box ticked.
	if err := s.Mark(s.Doc().Items[0].Content); err != nil {
		t.Fatal(err)
	}
	if again := src.Current(); again == snap || !strings.Contains(again.Entry(0).Text, "[x] ") {
		t.Fatalf("after a mark:\n%s", again.Entry(0).Text)
	}
	// An incomplete document says so first.
	bad, err := reviewdoc.Open(reviewdoc.NewMemStore(), ledgerOf(t, files),
		reviewdoc.Options{Lens: func(in []*reviewdoc.Item) []*reviewdoc.Item { return in[1:] }})
	if err != nil {
		t.Fatal(err)
	}
	if text := NewFlat(bad.Doc).Current().Entry(0).Text; !strings.HasPrefix(text, claim.NotCovered+"\n") {
		t.Fatalf("incomplete document starts with %q", text[:40])
	}
}
