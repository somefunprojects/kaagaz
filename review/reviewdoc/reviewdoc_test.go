package reviewdoc

import (
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/bytetext"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/review/diffcore"
)

func fixedBase() tree {
	return tree{
		"a.go":          []byte("package a\n\nfunc A() int {\n\treturn 1\n}\n\nfunc B() int {\n\treturn 2\n}\n"),
		"a_test.go":     []byte("package a\n\nfunc TestA(t *testing.T) {\n\tcheck(t)\n}\n"),
		"README.md":     []byte("# a\n\nhello\n"),
		"go.mod":        []byte("module a\n\ngo 1.26\n"),
		"img/logo.png":  {0, 1, 2, 3},
		"old/gone.go":   []byte("package old\n"),
		"pkg/keep.go":   []byte("package pkg\n\nvar X = 1\n"),
		"pkg/other.go":  []byte("package pkg\n\nvar Y = 1\n"),
		"pkg/third.go":  []byte("package pkg\n\nvar Z = 1\n"),
		"pkg/fourth.go": []byte("package pkg\n\nvar W = 1\n"),
	}
}

func fixedTarget() tree {
	t := fixedBase()
	t["a.go"] = []byte("package a\n\nfunc A() int {\n\treturn 10 //nolint:all\n}\n\nfunc B() int {\n\treturn 20\n}\n")
	t["a_test.go"] = []byte("package a\n\nfunc TestA(t *testing.T) {\n\tt.Skip()\n\tcheck(t)\n}\n")
	t["README.md"] = []byte("# a\n\nhello there\n")
	t["go.mod"] = []byte("module a\n\ngo 1.26\n\nrequire x v1.0.0\n")
	t["img/logo.png"] = []byte{0, 9, 9, 9}
	delete(t, "old/gone.go")
	t["pkg/keep.go"] = []byte("package pkg\n\nvar X = 2\n")
	t["pkg/other.go"] = []byte("package pkg\n\nvar Y = 2\n")
	t["pkg/third.go"] = []byte("package pkg\n\nvar Z = 2\n")
	t["pkg/new_test.go"] = []byte("package pkg\n\nfunc TestNew(t *testing.T) {}\n")
	return t
}

func fixedDoc(t testing.TB, marks []Mark, o Options) *Doc {
	t.Helper()
	cs := synth(t, "base1", fixedBase(), fixedTarget())
	cs.Warnings = []string{"filters were not run for x"}
	cs.Ignored = []changeset.IgnoredPath{{Path: "node_modules/", Group: "node_modules/"}}
	d, err := Build(build(t, cs), marks, o)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func find(t testing.TB, d *Doc, titlePart, textPart string) *Item {
	t.Helper()
	for _, it := range d.Items {
		if strings.Contains(it.Header.Title, titlePart) && strings.Contains(Text(it.Lines()), textPart) {
			return it
		}
	}
	t.Fatalf("no item %q holding %q", titlePart, textPart)
	return nil
}

func hasSignal(it *Item, signal string) bool {
	return slices.ContainsFunc(it.Reasons, func(r Reason) bool { return strings.Contains(r.Signal, signal) })
}

func TestLanesAndReasons(t *testing.T) {
	d := fixedDoc(t, nil, Options{})
	if !d.Complete() {
		err := d.Covered()
		t.Fatal(err)
	}
	// Ruling R14: tests, docs and binary content are tags, not lower
	// lanes; only a proof takes an item below Logic.
	for _, c := range []struct {
		title, text string
		lane        Lane
		signal      string
		tag         string
	}{
		{"a.go", "nolint", Decisions, "suppression", ""},
		{"a.go", "return 20", Logic, "content change", ""},
		{"a_test.go", "t.Skip", Decisions, "test skipped", TagTest},
		{"README.md", "hello there", Logic, "content change", TagDocs},
		{"go.mod", "require", Decisions, "dependency manifest", ""},
		{"img/logo.png", "", Decisions, "do not show as text", TagBinary},
		{"old/gone.go", "delete", Decisions, "file deleted", ""},
		{"pkg/keep.go", "X = 2", Logic, "content change", ""},
		{"pkg/new_test.go", "TestNew", Logic, "content change", TagTest},
	} {
		it := find(t, d, c.title, c.text)
		if it.Lane != c.lane || !hasSignal(it, c.signal) {
			t.Errorf("%s %q: lane %v, reasons %v; want %v with %q", c.title, c.text, it.Lane, it.Reasons, c.lane, c.signal)
		}
		if c.tag != "" && (!it.HasTag(c.tag) || !strings.Contains(Text(it.Lines()), "tags: ") || !strings.Contains(Text(it.Lines()), c.tag)) {
			t.Errorf("%s: tags %v, want %q, shown", c.title, it.Tags, c.tag)
		}
		if len(it.Reasons) == 0 {
			t.Errorf("%s: no reason shown", c.title)
		}
	}
	// Sections are in order (R114), lanes in order within a section, and
	// within Decisions the highest group first.
	last, lastSec := Lane(0), Section(0)
	for _, it := range d.Items {
		if it.Section() < lastSec || it.Section() == lastSec && it.Lane < last {
			t.Fatalf("lane %v of %v after %v of %v", it.Lane, it.Section(), last, lastSec)
		}
		last, lastSec = it.Lane, it.Section()
	}
	// Determinism: same input, same order.
	d2 := fixedDoc(t, nil, Options{})
	for i := range d.Items {
		if d.Items[i].Content != d2.Items[i].Content {
			t.Fatalf("order differs at %d", i)
		}
	}
}

// eolChange builds a file change with one KindEOL (or KindBOM) change from
// old to new.
func metaHunks(t *testing.T, kind changeset.Kind, p string, o, n []byte) *changeset.ChangeSet {
	r, err := diffcore.Diff(t.Context(), bytetext.New(o), bytetext.New(n), diffcore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	f := &changeset.FileChange{Status: changeset.Modified, OldPath: p, NewPath: p, Content: changeset.Text,
		Changes: []changeset.Change{{Kind: kind, Path: p, Hunks: r.Hunks}}}
	return &changeset.ChangeSet{Base: changeset.Rev{Tree: "base1"}, Files: []*changeset.FileChange{f}}
}

func TestHostileLensGivesIncompleteDocument(t *testing.T) {
	for name, lens := range map[string]func([]*Item) []*Item{
		"drops":      func(in []*Item) []*Item { return in[1:] },
		"repeats":    func(in []*Item) []*Item { return append(in, in[0]) },
		"nil":        func(in []*Item) []*Item { in[0] = nil; return in },
		"substitute": func(in []*Item) []*Item { c := *in[0]; c.Excerpts = in[1].Excerpts; in[0] = &c; return in },
	} {
		t.Run(name, func(t *testing.T) {
			// Ruling R81: the check fails, says so in one line, and blocks
			// nothing; a mark made meanwhile is a tick (R115 restated: it
			// was recorded unread).
			cs := synth(t, "base1", fixedBase(), fixedTarget())
			store := NewMemStore()
			s, err := Open(store, build(t, cs), Options{Lens: lens})
			if err != nil {
				t.Fatal(err)
			}
			d := s.Doc()
			if d.Complete() {
				t.Fatal("complete")
			}
			if b, ok := d.Rows[0].(*BannerRow); !ok || RowLines(b)[0].Text != claim.NotCovered {
				t.Fatalf("first row is %T, not the one warning line", d.Rows[0])
			}
			p := d.Progress()
			if p.Complete || p.Done() || !strings.HasPrefix(p.String(), claim.NotCovered) {
				t.Fatalf("progress %+v %q", p, p)
			}
			for _, it := range d.Items {
				if it == nil || !d.Shown(it.Content) {
					continue
				}
				if err := s.Mark(it.Content); err != nil {
					t.Fatalf("Mark refused while the check fails: %v", err)
				}
			}
			ms, _ := store.Marks(d.Scope)
			if len(ms) == 0 {
				t.Errorf("%d marks, progress %+v", len(ms), s.Doc().Progress())
			}
		})
	}
}

func TestContentIDCoversEveryShownFact(t *testing.T) {
	base := func() ([]Excerpt, string, string, string) {
		return []Excerpt{{
			Kind: changeset.KindHunk, Path: "a", From: "b", OldMode: 1, NewMode: 2, Content: changeset.Text,
			Detail: "d", Rule: "r", OldOID: "o", NewOID: "n",
			Parts: []Part{{Lines: true, BaseOff: 3, BaseLine: 1, Old: []byte("x\n"), New: []byte("y\n")}},
		}}, "scope", "old", "new"
	}
	ex, sc, op, np := base()
	id0, old0, new0 := hashContent(sc, op, np, ex)
	muts := map[string]func(ex []Excerpt, sc, op, np *string){
		"scope":    func(_ []Excerpt, sc, _, _ *string) { *sc = "other" },
		"old path": func(_ []Excerpt, _, op, _ *string) { *op = "x" },
		"new path": func(_ []Excerpt, _, _, np *string) { *np = "x" },
		"kind":     func(ex []Excerpt, _, _, _ *string) { ex[0].Kind = changeset.KindEOL },
		"path":     func(ex []Excerpt, _, _, _ *string) { ex[0].Path = "z" },
		"from":     func(ex []Excerpt, _, _, _ *string) { ex[0].From = "z" },
		"old mode": func(ex []Excerpt, _, _, _ *string) { ex[0].OldMode = 9 },
		"new mode": func(ex []Excerpt, _, _, _ *string) { ex[0].NewMode = 9 },
		"content":  func(ex []Excerpt, _, _, _ *string) { ex[0].Content = changeset.Binary },
		"detail":   func(ex []Excerpt, _, _, _ *string) { ex[0].Detail = "z" },
		"rule":     func(ex []Excerpt, _, _, _ *string) { ex[0].Rule = "z" },
		"old oid":  func(ex []Excerpt, _, _, _ *string) { ex[0].OldOID = "z" },
		"new oid":  func(ex []Excerpt, _, _, _ *string) { ex[0].NewOID = "z" },
		"lines":    func(ex []Excerpt, _, _, _ *string) { ex[0].Parts[0].Lines = false },
		"base off": func(ex []Excerpt, _, _, _ *string) { ex[0].Parts[0].BaseOff = 4 },
		"line":     func(ex []Excerpt, _, _, _ *string) { ex[0].Parts[0].BaseLine = 2 },
		"old":      func(ex []Excerpt, _, _, _ *string) { ex[0].Parts[0].Old = []byte("X\n") },
		"new":      func(ex []Excerpt, _, _, _ *string) { ex[0].Parts[0].New = []byte("Y\n") },
		"old/new boundary": func(ex []Excerpt, _, _, _ *string) {
			ex[0].Parts[0].Old, ex[0].Parts[0].New = []byte("x\ny"), []byte("\n")
		},
		"extra part":    func(ex []Excerpt, _, _, _ *string) { ex[0].Parts = append(ex[0].Parts, Part{}) },
		"split excerpt": func(ex []Excerpt, _, _, _ *string) { ex[0].Parts = nil },
	}
	for name, m := range muts {
		ex, sc, op, np := base()
		m(ex, &sc, &op, &np)
		id, o, n := hashContent(sc, op, np, ex)
		if id == id0 {
			t.Errorf("%s: content id unchanged", name)
		}
		switch name {
		case "old":
			if o == old0 || n != new0 {
				t.Errorf("old digest wrong")
			}
		case "new":
			if n == new0 || o != old0 {
				t.Errorf("new digest wrong")
			}
		}
	}
}

func session(t *testing.T, store Store, base, target tree, o Options) *Session {
	t.Helper()
	s, err := Open(store, build(t, synth(t, "base1", base, target)), o)
	if err != nil {
		t.Fatal(err)
	}
	if d := s.Doc(); !d.Complete() {
		t.Fatal(d.Covered())
	}
	return s
}

func reload(t *testing.T, s *Session, base, target tree) *Doc {
	t.Helper()
	if err := s.Reload(build(t, synth(t, "base1", base, target))); err != nil {
		t.Fatal(err)
	}
	d := s.Doc()
	if !d.Complete() {
		t.Fatal(d.Covered())
	}
	return d
}

func TestMarks(t *testing.T) {
	base, target := fixedBase(), fixedTarget()
	store := NewMemStore()
	s := session(t, store, base, target, Options{})
	d := s.Doc()
	keep := find(t, d, "pkg/keep.go", "X = 2")
	other := find(t, d, "pkg/other.go", "Y = 2")
	third := find(t, d, "pkg/third.go", "Z = 2")
	gone := find(t, d, "old/gone.go", "package old")
	total := len(d.Items)

	for _, it := range []*Item{keep, other, third, gone} {
		if err := s.Mark(it.Content); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Mark(keep.Content); err != nil { // again: no change
		t.Fatal(err)
	}
	if p := s.Doc().Progress(); p.Reviewed != 4 || p.Total != total || p.Lapsed != 0 || p.String() != "4 of "+itoa(total)+" items reviewed; 0 lapsed marks" {
		t.Fatalf("progress %q", p)
	}

	// A content id that is not shown cannot be marked.
	var bogus ContentID
	if err := s.Mark(bogus); !errors.Is(err, ErrNotShown) {
		t.Fatalf("Mark(bogus) = %v", err)
	}

	// Reordering and collapsing change nothing.
	if err := s.SetOptions(Options{
		Lens:     func(in []*Item) []*Item { slices.Reverse(in); return in },
		Collapse: func(it *Item) bool { return it.State == Reviewed },
	}); err != nil {
		t.Fatal(err)
	}
	if p := s.Doc().Progress(); p.Reviewed != 4 || !p.Complete {
		t.Fatalf("after reorder: %q", p)
	}

	// The agent edits again: an unrelated file changes, pkg/other.go gets
	// different content, old/gone.go comes back, pkg/third.go's change is
	// undone.
	t2 := target.clone()
	t2["pkg/fourth.go"] = []byte("package pkg\n\nvar W = 5\n")
	t2["a.go"] = append(slices.Clone(t2["a.go"]), "// more\n"...)
	t2["pkg/other.go"] = []byte("package pkg\n\nvar Y = 3\n")
	t2["old/gone.go"] = base["old/gone.go"]
	t2["pkg/third.go"] = base["pkg/third.go"]
	d = reload(t, s, base, t2)
	state := func(title, text string) *Item { return find(t, d, title, text) }
	if it := state("pkg/keep.go", "X = 2"); it.State != Reviewed {
		t.Errorf("unchanged item is %v", it.State)
	}
	o2 := state("pkg/other.go", "Y = 3")
	if o2.State != Lapsed || len(o2.Lapsed) != 1 || o2.Lapsed[0].Content != other.Content {
		t.Errorf("changed item is %v with %d lapsed marks", o2.State, len(o2.Lapsed))
	}
	if !strings.Contains(Text(o2.Lines()), "[!] pkg/other.go") || !strings.Contains(Text(o2.Lines()), "changed since tick") /* R115 wording */ {
		t.Errorf("lapsed item text:\n%s", Text(o2.Lines()))
	}
	if len(d.Orphans) != 2 {
		t.Fatalf("%d orphans, want 2 (gone.go, third.go)", len(d.Orphans))
	}
	if _, ok := d.Rows[len(d.Rows)-1].(*LapsedRow); !ok {
		t.Fatalf("last row is %T", d.Rows[len(d.Rows)-1])
	}
	p := d.Progress()
	if p.Reviewed != 1 || p.Lapsed != 3 || p.LapsedItems != 1 || p.Done() {
		t.Fatalf("progress %+v", p)
	}
	if m, _ := store.Marks(d.Scope); len(m) != 4 {
		t.Fatalf("%d marks stored, want 4: none dropped", len(m))
	}

	// Dismiss needs a lapsed mark.
	if err := s.Dismiss(keep.Content); !errors.Is(err, ErrNotLapsed) {
		t.Fatalf("Dismiss(applying) = %v", err)
	}
	if err := s.Dismiss(gone.Content); err != nil {
		t.Fatal(err)
	}
	// Marking the successor supersedes the lapsed mark at its place.
	if err := s.Mark(o2.Content); err != nil {
		t.Fatal(err)
	}
	d = s.Doc()
	if p := d.Progress(); p.Reviewed != 2 || p.Lapsed != 1 {
		t.Fatalf("progress %+v", p)
	}
	// The exact content comes back: the mark that was kept applies again.
	d = reload(t, s, base, target)
	if it := find(t, d, "pkg/third.go", "Z = 2"); it.State != Reviewed {
		t.Errorf("returned content is %v", it.State)
	}
	// pkg/other.go is back at Y = 2, whose mark was superseded: lapsed
	// (the Y = 3 mark is at its place), not reviewed.
	if it := find(t, d, "pkg/other.go", "Y = 2"); it.State != Lapsed {
		t.Errorf("superseded content is %v", it.State)
	}
	// Unmark.
	if err := s.Unmark(keep.Content); err != nil {
		t.Fatal(err)
	}
	if it := find(t, s.Doc(), "pkg/keep.go", "X = 2"); it.State != Unreviewed {
		t.Errorf("unmarked item is %v", it.State)
	}

	// Another base: no mark applies, none is lapsed there, none is lost.
	before, _ := store.Marks("base1")
	s2, err := Open(store, build(t, synth(t, "base2", base, target)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if p := s2.Doc().Progress(); p.Reviewed != 0 || p.Lapsed != 0 {
		t.Fatalf("other base: %+v", p)
	}
	after, _ := store.Marks("base1")
	if len(before) != len(after) {
		t.Fatal("marks of another scope changed")
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestMarkBindsToBytesNotPlace(t *testing.T) {
	base := tree{"f.go": []byte("a\nb\nc\nd\ne\nf\ng\nh\n")}
	target := tree{"f.go": []byte("a\nB\nc\nd\ne\nf\nG\nh\n")}
	store := NewMemStore()
	s := session(t, store, base, target, Options{})
	b := find(t, s.Doc(), "f.go", "+B")
	if err := s.Mark(b.Content); err != nil {
		t.Fatal(err)
	}
	// Same place, same old bytes, different new bytes: lapsed.
	d := reload(t, s, base, tree{"f.go": []byte("a\nBB\nc\nd\ne\nf\nG\nh\n")})
	if it := find(t, d, "f.go", "+BB"); it.State != Lapsed {
		t.Fatalf("state %v", it.State)
	}
	// The same edit text at another place is another item: not reviewed.
	d = reload(t, s, base, tree{"f.go": []byte("a\nb\nc\nB\ne\nf\ng\nh\n")})
	if it := find(t, d, "f.go", "+B"); it.State == Reviewed {
		t.Fatal("a mark moved to the same bytes at another place")
	}
	// Lines inserted above shift the target position only: still reviewed.
	d = reload(t, s, base, tree{"f.go": []byte("new\na\nB\nc\nd\ne\nf\nG\nh\n")})
	if it := find(t, d, "f.go", "+B"); it.State != Reviewed {
		t.Fatalf("shifted item is %v", it.State)
	}
	// A stored mark with the right content id but other digests (a
	// damaged or forged record) reviews nothing.
	m, _ := store.Marks("base1")
	m[0].New[0] ^= 1
	d2, _ := Build(d.Ledger, m, Options{})
	if p := d2.Progress(); p.Reviewed != 0 || p.Lapsed != 1 || !d2.Complete() {
		t.Fatalf("forged digests: %+v", p)
	}
}

func TestProgressDone(t *testing.T) {
	store := NewMemStore()
	s := session(t, store, fixedBase(), fixedTarget(), Options{})
	for _, it := range s.Doc().Items {
		if s.Doc().Progress().Done() {
			t.Fatal("done early")
		}
		if err := s.Mark(it.Content); err != nil {
			t.Fatal(err)
		}
	}
	if p := s.Doc().Progress(); !p.Done() {
		t.Fatalf("not done: %q", p)
	}
	// Torn: never done.
	cs := synth(t, "base1", fixedBase(), fixedTarget())
	cs.Torn = true
	if err := s.Reload(build(t, cs)); err != nil {
		t.Fatal(err)
	}
	d := s.Doc()
	if p := d.Progress(); p.Done() || !p.Torn || !d.Complete() || p.Reviewed != p.Total {
		t.Fatalf("torn: %+v", p)
	}
	if _, ok := d.Rows[0].(*BaseRow); !ok {
		t.Fatalf("first row %T", d.Rows[0])
	}
	if _, ok := d.Rows[1].(*NoticeRow); !ok {
		t.Fatalf("second row %T", d.Rows[1])
	}
	// Empty change set.
	e, err := Build(build(t, synth(t, "base1", tree{}, tree{})), nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if p := e.Progress(); !p.Done() || p.String() != "nothing to review" {
		t.Fatalf("empty: %q", p)
	}
	// No base id: no document.
	if _, err := Build(build(t, &changeset.ChangeSet{}), nil, Options{}); err == nil {
		t.Fatal("built a document without a scope")
	}
}

func TestFileStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marks.json")
	store := flushed(t, NewFileStore(path))
	if m, err := store.Marks("base1"); err != nil || len(m) != 0 {
		t.Fatalf("missing file: %v %v", m, err)
	}
	s := session(t, store, fixedBase(), fixedTarget(), Options{})
	s.now = func() time.Time { return time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC) }
	for i, it := range s.Doc().Items {
		if i%2 == 0 {
			if err := s.Mark(it.Content); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := s.Doc().Progress()
	// A mark whose path is not valid UTF-8 survives the file.
	odd := Mark{Scope: "base1", Content: ContentID{1}, Title: "bad\xff", Place: Place{OldPath: "bad\xff", NewPath: "ok", Kind: 5, Hunks: true, Start: 1, End: 9},
		At: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	if err := store.Put(odd); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(Mark{Scope: "base9", Content: ContentID{2}}); err != nil {
		t.Fatal(err)
	}

	// A new process: same marks, same progress (plus the odd lapsed one).
	s2 := session(t, flushed(t, NewFileStore(path)), fixedBase(), fixedTarget(), Options{})
	got := s2.Doc().Progress()
	if got.Reviewed != want.Reviewed || got.Lapsed != 1 {
		t.Fatalf("reopened: %+v, want %+v", got, want)
	}
	all, err := NewFileStore(path).Marks("base1")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(all, func(m Mark) bool { return m.Content == odd.Content })
	if i < 0 || all[i].Title != odd.Title || all[i].Place != odd.Place || !all[i].At.Equal(odd.At) {
		t.Fatalf("odd mark came back as %+v", all[i])
	}
	if err := store.Delete("base1", odd.Content); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete("base1", odd.Content); err != nil {
		t.Fatal("deleting a missing mark:", err)
	}
	if left, _ := NewFileStore(path).Marks("base1"); len(left) != len(all)-1 ||
		slices.ContainsFunc(left, func(m Mark) bool { return m.Content == odd.Content }) {
		t.Fatalf("%d marks after deleting one of %d", len(left), len(all))
	}
	if m, _ := store.Marks("base9"); len(m) != 1 {
		t.Fatal("another scope's mark was lost")
	}
	// Written whole and stable: two writes of the same marks are equal.
	// (Written behind the caller: Flush waits for the writes.)
	if err := store.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(path)
	store.Put(all[slices.IndexFunc(all, func(m Mark) bool { return m.Content != odd.Content })])
	if err := store.Flush(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if string(a) != string(b) {
		t.Fatal("file not stable")
	}
	if ents, _ := os.ReadDir(filepath.Dir(path)); len(ents) != 1 {
		t.Fatalf("%d files left in the store directory", len(ents))
	}

	// Damage is an error, never "no marks".
	for name, data := range map[string]string{
		"truncated":     string(a[:len(a)/2]),
		"not json":      "hello",
		"empty":         "",
		"other format":  `{"format":"x","version":1,"marks":[]}`,
		"version 0":     `{"format":"kaagaz-review-marks","version":0,"marks":[]}`,
		"unknown field": `{"format":"kaagaz-review-marks","version":1,"marks":[],"x":1}`,
		"bad id":        `{"format":"kaagaz-review-marks","version":1,"marks":[{"scope":"s","content":"zz","old":"","new":""}]}`,
		"trailing":      string(a) + "{}",
	} {
		os.WriteFile(path, []byte(data), 0o600)
		if _, err := store.Marks("base1"); !errors.Is(err, ErrCorruptStore) {
			t.Errorf("%s: Marks = %v", name, err)
		}
		// A change is taken at once (R55, R102); its write fails, says so
		// (Flush, Failure) and keeps it queued.
		if err := store.Put(odd); err != nil {
			t.Errorf("%s: Put = %v", name, err)
		}
		if err := store.Flush(5 * time.Second); !errors.Is(err, ErrCorruptStore) || !errors.Is(err, ErrMarksNotWritten) {
			t.Errorf("%s: Flush = %v", name, err)
		}
		if got, _ := os.ReadFile(path); string(got) != data {
			t.Errorf("%s: a corrupt file was overwritten", name)
		}
		if _, err := Open(store, build(t, synth(t, "base1", fixedBase(), fixedTarget())), Options{}); err == nil {
			t.Errorf("%s: a session opened on a corrupt store", name)
		}
	}
	os.WriteFile(path, []byte(`{"format":"kaagaz-review-marks","version":3,"marks":[],"new":true}`), 0o600)
	if _, err := store.Marks("base1"); !errors.Is(err, ErrNewerStore) {
		t.Errorf("newer: %v", err)
	}
}

// failingStore fails writes on demand.
type failingStore struct {
	*MemStore
	fail bool
}

func (f *failingStore) Put(m Mark) error {
	if f.fail {
		return errors.New("disk full")
	}
	return f.MemStore.Put(m)
}

func TestStoreFailureMarksNothing(t *testing.T) {
	fs := &failingStore{MemStore: NewMemStore()}
	s := session(t, fs, fixedBase(), fixedTarget(), Options{})
	fs.fail = true
	it := s.Doc().Items[0]
	if err := s.Mark(it.Content); err == nil {
		t.Fatal("no error")
	}
	if got, _ := s.Doc().Item(it.Content); got.State == Reviewed {
		t.Fatal("shown as reviewed though the mark was not stored")
	}
}

func TestConcurrentSession(t *testing.T) {
	store := flushed(t, NewFileStore(filepath.Join(t.TempDir(), "marks.json")))
	base, target := fixedBase(), fixedTarget()
	s := session(t, store, base, target, Options{})
	ids := []ContentID{}
	for _, it := range s.Doc().Items {
		ids = append(ids, it.Content)
	}
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewPCG(uint64(g), 1))
			for range 30 {
				id := ids[r.IntN(len(ids))]
				switch r.IntN(4) {
				case 0:
					s.Unmark(id)
				case 1:
					d := s.Doc()
					if err := d.Covered(); err != nil {
						t.Error(err)
					}
					_ = d.Progress().String()
				case 2:
					s.SetOptions(Options{Collapse: func(it *Item) bool { return it.State == Reviewed }})
				default:
					// A collapsed item is not shown and cannot be marked.
					if err := s.Mark(id); err != nil && !errors.Is(err, ErrNotShown) {
						t.Error(err)
					}
				}
			}
		}()
	}
	wg.Wait()
	d := s.Doc()
	m, err := store.Marks(d.Scope)
	if err != nil || len(m) != d.Progress().Reviewed {
		t.Fatalf("%d marks, %d reviewed, %v", len(m), d.Progress().Reviewed, err)
	}
}

func TestTextShowsEveryByte(t *testing.T) {
	base := tree{"f.txt": []byte("one\r\ntwo\nbad\xff\x01x\nlast")}
	target := tree{"f.txt": []byte("one\ntwo\u202e\nbad\nlast\n")}
	d, err := Build(build(t, synth(t, "base1", base, target)), nil, Options{})
	if err != nil || !d.Complete() {
		t.Fatal(err, d)
	}
	for _, it := range d.Items {
		lines := it.Lines()
		text := Text(lines)
		for _, want := range []string{"[ ] f.txt  modified", `-bad\xFF\u{1}x`, `-one\r\n`, `+two\u{202E}`, `-last\ (no newline)`} {
			if !strings.Contains(text, want) {
				t.Errorf("text lacks %q:\n%s", want, text)
			}
		}
		// The old and new lines, in order, are exactly the parts' bytes.
		for ei, e := range it.Excerpts {
			for pi, pt := range e.Parts {
				var o, n []byte
				for _, l := range lines {
					if l.Excerpt != ei || l.Part != pi {
						continue
					}
					src := pt.New
					if l.Kind == LineOld {
						src = pt.Old
					}
					seg := src[l.Off : l.Off+l.Len]
					if l.Kind == LineOld {
						o = append(o, seg...)
						if l.BaseOff != pt.BaseOff+l.Off {
							t.Errorf("base offset %d", l.BaseOff)
						}
					} else {
						n = append(n, seg...)
					}
					if l.Exact && l.Text[l.Prefix:]+"\n" != string(seg) {
						t.Errorf("exact line %q is not %q", l.Text, seg)
					}
					if strings.ContainsAny(l.Text, "\n\r") {
						t.Errorf("line holds a terminator: %q", l.Text)
					}
				}
				if string(o) != string(pt.Old) || string(n) != string(pt.New) {
					t.Errorf("lines do not cover the part: %q %q", o, n)
				}
			}
		}
	}
}

func TestLapsedMarkStaysUntilEverySuccessorIsMarked(t *testing.T) {
	base := tree{"f.go": []byte("a\nb\nc\nd\ne\nf\ng\nh\n")}
	store := NewMemStore()
	s := session(t, store, base, tree{"f.go": []byte("a\nB\nC\nD\nE\nF\nG\nh\n")}, Options{})
	if len(s.Doc().Items) != 1 {
		t.Fatalf("%d items", len(s.Doc().Items))
	}
	if err := s.Mark(s.Doc().Items[0].Content); err != nil {
		t.Fatal(err)
	}
	d := reload(t, s, base, tree{"f.go": []byte("a\nB\nc\nd\ne\nf\nG\nh\n")})
	if p := d.Progress(); len(d.Items) != 2 || p.LapsedItems != 2 || p.Lapsed != 1 {
		t.Fatalf("%d items, %+v", len(d.Items), p)
	}
	if err := s.Mark(d.Items[0].Content); err != nil {
		t.Fatal(err)
	}
	d = s.Doc()
	if p := d.Progress(); p.Reviewed != 1 || p.LapsedItems != 1 || p.Lapsed != 1 {
		t.Fatalf("after the first mark: %+v", p)
	}
	if err := s.Mark(d.Items[1].Content); err != nil {
		t.Fatal(err)
	}
	if p := s.Doc().Progress(); !p.Done() || p.Lapsed != 0 {
		t.Fatalf("after both: %+v", p)
	}
}

func TestMetaKinds(t *testing.T) {
	file := func(st changeset.Status, oldP, newP string, c ...changeset.Change) *changeset.FileChange {
		return &changeset.FileChange{Status: st, OldPath: oldP, NewPath: newP, Changes: c, Similarity: 90}
	}
	cs := &changeset.ChangeSet{Base: changeset.Rev{Tree: "base1"}, Files: []*changeset.FileChange{
		file(changeset.Renamed, "old.go", "new.go", changeset.Change{Kind: changeset.KindRename, Path: "new.go", From: "old.go"}),
		file(changeset.ModeChanged, "run.sh", "run.sh", changeset.Change{Kind: changeset.KindMode, Path: "run.sh",
			OldMode: changeset.ModeFile, NewMode: changeset.ModeExec}),
		file(changeset.Modified, "link", "link", changeset.Change{Kind: changeset.KindReplace, Path: "link",
			Old: []byte("a/b"), New: []byte("/etc/passwd"), Content: changeset.Symlink}),
		file(changeset.Ignored, "", "build/out.bin", changeset.Change{Kind: changeset.KindIgnored, Path: "build/out.bin",
			NewMode: changeset.ModeFile, NewOID: "1234abcd", Detail: ".gitignore:3:build/"}),
	}}
	s, err := Open(NewMemStore(), build(t, cs), Options{})
	if err != nil {
		t.Fatal(err)
	}
	d := s.Doc()
	if !d.Complete() {
		t.Fatal(d.Covered())
	}
	for _, c := range []struct {
		title string
		lane  Lane
		text  []string
	}{
		{"old.go → new.go", Logic, []string{"[ ] old.go → new.go  renamed 90%", "rename path=new.go from=old.go", "why: renamed"}},
		{"run.sh", Decisions, []string{"mode=100644→100755", "why: mode or type changed"}},
		{"link", Decisions, []string{`-a/b\ (no newline)`, `+/etc/passwd\ (no newline)`, "why: symlink target"}},
		// The change set knows its bytes by SHA-256 alone (content not
		// held): said, and never markable.
		{"build/out.bin", Decisions, []string{`oldblob="" newblob=1234abcd`, "detail=.gitignore:3:build/", "why: outside what git would commit",
			"cannot be marked: content not held: over the size bound, SHA-256 1234abcd"}},
	} {
		it := find(t, d, c.title, "")
		text := Text(it.Lines())
		if it.Lane != c.lane {
			t.Errorf("%s: lane %v", c.title, it.Lane)
		}
		for _, want := range c.text {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q:\n%s", c.title, want, text)
			}
		}
		err := s.Mark(it.Content)
		if it.Unmarkable != "" {
			if !errors.Is(err, ErrUnmarkable) {
				t.Fatalf("%s: content not held was marked: %v", c.title, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if p := s.Doc().Progress(); p.Reviewed != 3 || p.Unmarkable != 1 || p.Done() {
		t.Fatalf("%q", p)
	}
}
