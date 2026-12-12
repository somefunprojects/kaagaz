package reviewcomp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/view"
)

// A folded file (piece 10, Options.FoldFiles): its head row alone, in
// every run, saying how many items it holds; its items make no rows. A
// fold or an open (FoldFile), a mark inside one (Patch) and a reload
// (PatchReload) show what a build whole shows; each item's own fold is
// kept under the file's; the rows do not grow with the file's items.

// ffFixture is a review of a/a.go in two runs (One() with a suppression
// ranks first, two() after the others) and big/big.go of n changed
// functions, on disk under root.
type ffFixture struct {
	t      *testing.T
	root   string
	baseID string
	files  map[string]string
	sess   *reviewdoc.Session
	bufs   *lazyMemBuffers
}

func ffFuncs(n, v int) string {
	var b strings.Builder
	b.WriteString("package big\n\n")
	for i := range n {
		fmt.Fprintf(&b, "func F%d() int {\n\treturn %d\n}\n\n", i, v)
	}
	return b.String()
}

func newFFFixture(t *testing.T, n int) *ffFixture {
	t.Helper()
	f := &ffFixture{t: t, root: t.TempDir(), files: map[string]string{}}
	f.write("a/a.go", "package a\n\nfunc One() int {\n\treturn 1\n}\n\nfunc two() int {\n\treturn 1\n}\n")
	f.write("b/b.go", "package b\n\nfunc B() int {\n\treturn 1\n}\n")
	f.write("big/big.go", ffFuncs(n, 1))
	f.baseID = gitCommitBase(t, f.root)
	f.write("a/a.go", "package a\n\nfunc One() int {\n\treturn 1 //nolint\n}\n\nfunc two() int {\n\treturn 222\n}\n")
	f.write("b/b.go", "package b\n\nfunc B() int {\n\treturn 1 //nolint\n}\n")
	f.write("big/big.go", ffFuncs(n, 2))
	var err error
	if f.sess, err = reviewdoc.Open(reviewdoc.NewMemStore(), f.load(), reviewdoc.Options{}); err != nil {
		t.Fatal(err)
	}
	f.bufs = &lazyMemBuffers{t: t, texts: f.files, docs: map[string]*view.Document{}}
	t.Cleanup(func() {
		for _, vd := range f.bufs.docs {
			vd.Close()
		}
	})
	var titles []string
	for _, it := range f.sess.Doc().Items {
		if len(titles) == 0 || titles[len(titles)-1] != it.Header.Title {
			titles = append(titles, it.Header.Title)
		}
	}
	if n := strings.Count(strings.Join(titles, " "), "a/a.go"); n != 2 {
		t.Fatalf("premise: a/a.go in two runs: %v", titles)
	}
	return f
}

func (f *ffFixture) write(rel, s string) {
	f.t.Helper()
	p := filepath.Join(f.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		f.t.Fatal(err)
	}
	f.files[rel] = s
	if f.bufs != nil {
		if vd := f.bufs.docs[rel]; vd != nil {
			vd.Close()
			f.bufs.docs[rel] = view.NewDocument(s, buffer.Options{})
		}
	}
}

func (f *ffFixture) load() *ledger.Ledger {
	f.t.Helper()
	cs, err := changeset.Load(context.Background(), f.root, f.baseID, "", changeset.Options{Git: diskGit})
	if err != nil {
		f.t.Fatal(err)
	}
	l, err := ledger.Build(gounits.Split(cs))
	if err != nil {
		f.t.Fatal(err)
	}
	return l
}

func (f *ffFixture) items(title string) []*reviewdoc.Item {
	var out []*reviewdoc.Item
	for _, it := range f.sess.Doc().Items {
		if it.Header.Title == title {
			out = append(out, it)
		}
	}
	return out
}

func ffOpts(fold map[reviewdoc.ContentID]bool, files ...string) Options {
	o := Options{Fold: fold, FoldSig: map[reviewdoc.ContentID][32]byte{}, FoldNotes: map[reviewdoc.ContentID]string{}}
	if fold == nil {
		o.Fold = map[reviewdoc.ContentID]bool{}
	}
	if len(files) > 0 {
		o.FoldFiles = map[string]bool{}
		for _, t := range files {
			o.FoldFiles[t] = true
		}
	}
	return o
}

// ffRows is, per row of s that is of file title, its kind: "F" a file
// head (folded "F+"), "H" an item head, "t" any other.
func ffRows(s *Snapshot, title string) string {
	var b strings.Builder
	for i := 0; i < s.Len(); i++ {
		x := s.Item(i)
		it := s.ItemOf(x.ID)
		if it == nil || it.Header.Title != title {
			continue
		}
		switch {
		case x.Head != nil && x.Head.Kind == view.HeadFile && x.Head.Folded:
			b.WriteString("F+ ")
		case x.Head != nil && x.Head.Kind == view.HeadFile:
			b.WriteString("F ")
		case x.Head != nil && x.Head.Kind == view.HeadItem:
			b.WriteString("H ")
		default:
			b.WriteString("t ")
		}
	}
	return strings.TrimSpace(b.String())
}

// whole is a source built whole from doc with o.
func (f *ffFixture) whole(doc *reviewdoc.Doc, o Options) *Snapshot {
	s := New(f.bufs)
	f.t.Cleanup(s.Close)
	return s.Update(doc, o)
}

func TestFoldedFileIsOneRowARun(t *testing.T) {
	f := newFFFixture(t, 6)
	doc := f.sess.Doc()
	s := New(f.bufs)
	defer s.Close()
	snap := s.Update(doc, ffOpts(nil, "a/a.go", "big/big.go"))
	if got := ffRows(snap, "a/a.go"); got != "F+ F+" {
		t.Errorf("a/a.go folded, in two runs: rows %q, want two folded heads", got)
	}
	if got := ffRows(snap, "big/big.go"); got != "F+" {
		t.Errorf("big/big.go folded: rows %q, want one folded head", got)
	}
	if got := ffRows(snap, "b/b.go"); !strings.HasPrefix(got, "F H") {
		t.Errorf("b/b.go open: rows %q", got)
	}
	// its head says the file's words and "N items"; it stands for its
	// items: a stop of the item steps, the head of each of them
	for i := 0; i < snap.Len(); i++ {
		x := snap.Item(i)
		if it := snap.ItemOf(x.ID); it == nil || it.Header.Title != "big/big.go" {
			continue
		}
		var words []string
		for _, c := range x.Head.Cells {
			if c.Text != "" {
				words = append(words, c.Text)
			}
		}
		if w := strings.Join(words, " "); !strings.Contains(w, "big.go") || !strings.Contains(w, "+6") || !strings.Contains(w, "6 items") {
			t.Errorf("the folded head says %q", w)
		}
		cs := snap.FoldedItems(x.ID)
		if len(cs) != 6 {
			t.Errorf("the folded head stands for %d items, want 6", len(cs))
		}
		for _, it := range f.items("big/big.go") {
			if hd, ok := snap.FoldedHead(it.Content); !ok || hd != x.ID {
				t.Errorf("FoldedHead of an item of big/big.go: %v %v", hd, ok)
			}
			if _, ok := snap.Head(it.Content); ok {
				t.Error("an item of a folded file has a head row of its own")
			}
		}
		found := false
		for _, hd := range snap.ItemHeads() {
			found = found || hd == x.ID
		}
		if !found {
			t.Error("the folded head is not among the item steps' stops (ItemHeads)")
		}
		if snap.Heads() != len(snap.ItemHeads()) || snap.Folded() != 3 {
			t.Errorf("heads %d (list %d), folded %d: want the three folded heads counted folded", snap.Heads(), len(snap.ItemHeads()), snap.Folded())
		}
		break
	}
}

// Fold and open by FoldFile, a mark inside a folded file and an agent's
// edit there (a reload) each show what a build whole shows, and an item's
// own fold comes back with the file.
func TestFoldFilePatchesAsBuiltWhole(t *testing.T) {
	f := newFFFixture(t, 6)
	doc := f.sess.Doc()
	bigs, as := f.items("big/big.go"), f.items("a/a.go")
	fold := map[reviewdoc.ContentID]bool{bigs[2].Content: true} // an item's own fold, under the file's
	s := New(f.bufs)
	defer s.Close()
	s.Update(doc, ffOpts(fold))
	same := func(what string, o Options) {
		t.Helper()
		if got, want := dumpShown(s.Current()), dumpShown(f.whole(f.sess.Doc(), o)); got != want {
			t.Fatalf("%s: patched\n%s\nwhole\n%s", what, got, want)
		}
	}
	for _, step := range []struct {
		title string
		files []string
	}{
		{"big/big.go", []string{"big/big.go"}},
		{"a/a.go", []string{"big/big.go", "a/a.go"}},
		{"big/big.go", []string{"a/a.go"}},
		{"a/a.go", nil},
	} {
		o := ffOpts(fold, step.files...)
		if !s.FoldFile(o, step.title) {
			t.Fatalf("FoldFile %s to %v refused: %s", step.title, step.files, s.Refusal())
		}
		same(fmt.Sprintf("%s to %v", step.title, step.files), o)
	}
	if got := ffRows(s.Current(), "big/big.go"); strings.Count(got, "H") != 6 {
		t.Fatalf("big/big.go open again: rows %q", got)
	}
	if !s.Current().Item(mustIndex(t, s.Current(), mustHead(t, s.Current(), bigs[2].Content))).Head.Folded {
		t.Fatal("big/big.go opened again: its folded item came back open")
	}

	// a mark in a folded file (its second run's item): a patch, both runs'
	// boxes as built whole
	o := ffOpts(fold, "a/a.go")
	if !s.FoldFile(o, "a/a.go") {
		t.Fatal(s.Refusal())
	}
	for _, it := range as {
		prev := f.sess.Doc()
		if err := f.sess.Mark(it.Content); err != nil {
			t.Fatal(err)
		}
		next := f.sess.Doc()
		rows, tail, _ := next.Since(prev.Gen())
		if !s.Patch(next, o, Change{Rows: rows, Tail: tail}) {
			t.Fatalf("a mark in a folded file refused: %s", s.Refusal())
		}
		same("a mark in a folded file", o)
	}

	// an agent's edit inside the folded file: patched, still folded, its
	// head's +N −M the new ones
	from := f.sess.Doc()
	f.write("a/a.go", strings.Replace(f.files["a/a.go"], "return 222", "return 222\n}\n\nfunc three() int {\n\treturn 3", 1))
	if err := f.sess.ReloadWith(f.load(), nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.PatchReload(o, PlanReloadFolding(from, f.sess.Doc(), 0, o.FoldFiles)); !ok {
		t.Fatalf("a reload's patch refused: %s", s.Refusal())
	}
	w := New(f.bufs) // built whole over the document before, as its banner says
	defer w.Close()
	w.Update(from, o)
	if got, want := dumpShown(s.Current()), dumpShown(w.Update(f.sess.Doc(), o)); got != want {
		t.Fatalf("an agent's edit in a folded file: patched\n%s\nwhole\n%s", got, want)
	}
	if got := ffRows(s.Current(), "a/a.go"); !strings.HasPrefix(got, "F+") || strings.Contains(got, "H") {
		t.Fatalf("an agent's edit opened the folded file: %q", got)
	}
	// a plan cut for other folds is refused, not shown wrong
	from = f.sess.Doc()
	if err := f.sess.ReloadWith(f.load(), nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.PatchReload(o, PlanReloadFolding(from, f.sess.Doc(), 0, nil)); ok {
		t.Fatal("a reload planned with no folded files patched a composite that folds one")
	}
}

func mustIndex(t *testing.T, s *Snapshot, id view.ItemID) int {
	t.Helper()
	i, ok := s.Index(id)
	if !ok {
		t.Fatalf("no row %d", id)
	}
	return i
}

// The rows, a fold's work and a mark's in a folded file do not grow with
// its items beyond a word each: 20 against 2000 functions (note 24's
// classes A and B: one row however many items).
func TestFoldedFileCostDoesNotGrow(t *testing.T) {
	type cost struct {
		rows, fold, mark int
		refusal          string
	}
	measure := func(n int) cost {
		f := newFFFixture(t, n)
		s := New(f.bufs)
		defer s.Close()
		doc := f.sess.Doc()
		s.Update(doc, ffOpts(nil))
		o := ffOpts(nil, "big/big.go")
		var c cost
		if !s.FoldFile(o, "big/big.go") {
			c.refusal = s.Refusal()
			return c
		}
		c.rows, c.fold = s.Current().Len(), s.Ticks()
		if err := f.sess.Mark(f.items("big/big.go")[n/2].Content); err != nil {
			t.Fatal(err)
		}
		next := f.sess.Doc()
		rows, tail, _ := next.Since(doc.Gen())
		if !s.Patch(next, o, Change{Rows: rows, Tail: tail}) {
			c.refusal = s.Refusal()
		}
		c.mark = s.Ticks()
		return c
	}
	small, big := measure(20), measure(2000)
	t.Logf("20 items %+v · 2000 items %+v", small, big)
	if small.refusal != "" || big.refusal != "" {
		t.Fatalf("refused: %q, %q", small.refusal, big.refusal)
	}
	if big.rows != small.rows {
		t.Fatalf("a folded file of 2000 items leaves %d rows, of 20 %d", big.rows, small.rows)
	}
	for _, c := range []struct {
		what   string
		lo, hi int
	}{{"fold", small.fold, big.fold}, {"mark", small.mark, big.mark}} {
		if per := float64(c.hi-c.lo) / 1980; per > 2 {
			t.Errorf("a %s costs %.1f ticks an item of the folded file, want a word (tickRow is %d)", c.what, per, tickRow)
		}
	}
}

// A ghost between folded files (the reader's item left the review on a
// reload) still shows: a ghost never hides with a fold. The files stay
// one head row a run.
func TestFoldedFileGhostBesideStillShows(t *testing.T) {
	f := newFFFixture(t, 3)
	src := New(f.bufs)
	defer src.Close()
	src.Update(f.sess.Doc(), ffOpts(nil))
	b := f.items("b/b.go")
	if len(b) != 1 {
		t.Fatalf("premise: %d items of b/b.go", len(b))
	}
	reader, ok := src.Current().Head(b[0].Content)
	if !ok {
		t.Fatal("premise: b/b.go has no head")
	}
	f.write("b/b.go", "package b\n\nfunc B() int {\n\treturn 1\n}\n") // back as it was: b/b.go leaves the review
	if err := f.sess.ReloadWith(f.load(), nil); err != nil {
		t.Fatal(err)
	}
	const note = "removed from review since last viewed"
	o := ffOpts(nil)
	o.Reader = reader
	if got := dumpShown(src.Update(f.sess.Doc(), o)); strings.Count(got, note) != 1 {
		t.Fatalf("premise: one ghost of b/b.go, got:\n%s", got)
	}
	o = ffOpts(nil, "a/a.go", "big/big.go")
	o.Reader = reader
	got := src.Update(f.sess.Doc(), o)
	if d := dumpShown(got); strings.Count(d, note) != 1 {
		t.Fatalf("the ghost between folded files shows %d times:\n%s", strings.Count(d, note), d)
	}
	if r := ffRows(got, "a/a.go"); r != "F+ F+" {
		t.Errorf("a/a.go's rows with a ghost beside: %q, want a head a run", r)
	}
	if r := ffRows(got, "big/big.go"); r != "F+" {
		t.Errorf("big/big.go's rows with a ghost beside: %q", r)
	}
	for _, it := range f.sess.Doc().Items {
		hd, ok := got.FoldedHead(it.Content)
		if !ok {
			t.Fatalf("%s has no folded head", it.Header.Title)
		}
		if i, _ := got.Index(hd); got.Item(i).Head == nil || got.Item(i).Head.Kind != view.HeadFile {
			t.Fatalf("%s's folded head is not its file head row", it.Header.Title)
		}
	}
}

// An agent's edit that gives an item of a folded file a suspicion (a
// //nolint): the fold does not hide it. The file stays folded and its head
// says the item's words, as the item's head would, patched as built whole.
func TestFoldedFileHeadSaysItsSuspicions(t *testing.T) {
	f := newFFFixture(t, 3)
	s := New(f.bufs)
	defer s.Close()
	o := ffOpts(nil, "big/big.go")
	s.Update(f.sess.Doc(), o)
	from := f.sess.Doc()
	f.write("big/big.go", strings.Replace(ffFuncs(3, 2), "return 2\n}\n\nfunc F1", "return 2 //nolint\n}\n\nfunc F1", 1))
	if err := f.sess.ReloadWith(f.load(), nil); err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, it := range f.items("big/big.go") {
		for _, rs := range it.Reasons {
			if rs.Lane == reviewdoc.Decisions {
				want = append(want, rs.Plain())
			}
		}
	}
	if len(want) == 0 {
		t.Fatal("premise: the //nolint gave no item of big/big.go a suspicion")
	}
	if _, ok := s.PatchReload(o, PlanReloadFolding(from, f.sess.Doc(), 0, o.FoldFiles)); !ok {
		t.Fatalf("the reload's patch refused: %s", s.Refusal())
	}
	if got := ffRows(s.Current(), "big/big.go"); got != "F+" {
		t.Fatalf("the edit opened the folded file: %q", got)
	}
	head := ""
	for i := 0; i < s.Current().Len(); i++ {
		x := s.Current().Item(i)
		if it := s.Current().ItemOf(x.ID); it != nil && it.Header.Title == "big/big.go" && x.Head != nil {
			for _, c := range x.Head.Cells {
				if c.Role == view.CellSuspicion {
					head += c.Text + ";"
				}
			}
		}
	}
	for _, w := range want {
		if !strings.Contains(head, w) {
			t.Fatalf("the folded head's suspicions %q lack %q", head, w)
		}
	}
	w := New(f.bufs)
	defer w.Close()
	w.Update(from, o)
	if got, whole := dumpShown(s.Current()), dumpShown(w.Update(f.sess.Doc(), o)); got != whole {
		t.Fatalf("patched\n%s\nwhole\n%s", got, whole)
	}
}
