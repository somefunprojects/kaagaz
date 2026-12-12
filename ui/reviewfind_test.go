package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/agentport/fake"
	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// Find in the review (reviewfind.go): cmd-F over the review's list finds
// in the new-side text it paints, walks it in the order shown, counts what
// it cannot walk, and changes no review state.

const (
	rfA0 = "package a\n\nfunc One() int {\n\treturn 1\n}\n\nfunc Two() int {\n\treturn 7\n}\n"
	rfA1 = "package a\n\nfunc One() int {\n\treturn 11 // needle\n}\n\nfunc Two() int {\n\treturn 8 // needle\n}\n"
	rfB0 = "package b\n\nfunc B() int {\n\treturn 1\n}\n"
	rfB1 = "package b\n\nfunc B() int {\n\treturn 2 // needle\n}\n"
	rfC0 = "package c\n\nfunc C() int {\n\treturn 3\n}\n"
	rfC1 = "package c\n\nfunc C() int {\n\treturn 4 // onlyinc\n}\n"
)

// rfSurface is a review of a/a.go (two items), b/b.go and c/c.go, the
// review with the keys. "needle" is on 3 added lines (a, a, b); "return 7"
// only on a removed line; "onlyinc" only in c.
func rfSurface(t *testing.T) (*Workspace, *surface) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := ScratchFiles("")
	files["a/a.go"], files["b/b.go"], files["c/c.go"] = rfA0, rfB0, rfC0
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
		l.Close()
	})
	s := newSurface(t, l.W)
	s.settle()
	fcWrite(t, root, "a/a.go", rfA1)
	fcWrite(t, root, "b/b.go", rfB1)
	fcWrite(t, root, "c/c.go", rfC1)
	l.W.Run(s.h, CmdReviewReload)
	rfBuilt(t, l.W, s)
	l.W.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}
	if l.W.Focus() != "review" {
		t.Fatalf("premise: focus %q", l.W.Focus())
	}
	return l.W, s
}

func rfBuilt(t *testing.T, w *Workspace, s *surface) {
	t.Helper()
	s.until("the review of three files", func() bool {
		if w.Busy() || w.rv.loading || w.codeBuilding() || w.rv.shown == nil {
			return false
		}
		return len(ffItemsOf(w, "a/a.go")) >= 2 && len(ffItemsOf(w, "b/b.go")) >= 1 && len(ffItemsOf(w, "c/c.go")) >= 1
	})
	s.frame()
}

// rfRemoved is what the count line over the review always ends with.
const rfRemoved = " · removed lines not searched"

// rfState is the review's state find must never change: each item's mark,
// the item and file folds' count, the files stamped opened.
func rfState(w *Workspace) string {
	var b strings.Builder
	for _, it := range w.ReviewComposite().Doc.Items {
		b.WriteString(it.Header.Title + ":" + it.State.String() + " ")
	}
	b.WriteString("| files folded " + strings.Repeat("f", len(w.rv.code.foldFiles)))
	b.WriteString(" | opened " + strings.Repeat("o", len(w.rv.code.opened)))
	return b.String()
}

func rfFind(w *Workspace, s *surface, q string) {
	s.chord('f', 0)
	s.frame()
	s.typ(q)
	s.frame()
}

// rfAt is the composite index of the excerpt the review's caret is in.
func rfAt(t *testing.T, w *Workspace) int {
	t.Helper()
	id, _ := w.ReviewList().Focused()
	i, ok := w.ReviewComposite().Index(id)
	if !ok {
		t.Fatal("the caret is in no excerpt")
	}
	return i
}

func TestReviewFindWalksInOrder(t *testing.T) {
	w, s := rfSurface(t)
	before := rfState(w)
	rfFind(w, s, "needle")
	if w.inp == nil || w.inp.find == nil || !w.inp.review() {
		t.Fatalf("cmd-F in the review: no find over it (%q)", w.Message())
	}
	if got := w.FindCount(); !strings.HasPrefix(got, "1 of 3") {
		t.Fatalf("count %q", got)
	}
	// next three times: the matches in the order the review shows them,
	// then wrapped to the first
	// next, six times: the three matches in the order the review shows
	// them, twice round, wrapping once a round
	var at []int
	wraps := 0
	for range 6 {
		s.press(port.KeyEnter, 0)
		s.frame()
		at = append(at, rfAt(t, w))
		if strings.Contains(w.FindCount(), "wrapped to top") {
			wraps++
		}
		if _, ed := w.ReviewList().Focused(); ed != nil {
			r := ed.Selections().Main()
			if txt := ed.Text()[r.From():r.To()]; txt != "needle" {
				t.Fatalf("selection %q", txt)
			}
		} else {
			t.Fatal("no excerpt has the caret")
		}
	}
	down := 0
	for i := 1; i < len(at); i++ {
		if at[i] < at[i-1] {
			down++
		}
	}
	if down != 2 || wraps != 2 || at[0] != at[3] || at[1] != at[4] || at[2] != at[5] || at[0] == at[1] || at[1] == at[2] {
		t.Fatalf("walk %v, %d wraps", at, wraps)
	}
	// previous from the first match wraps to the last
	for rfAt(t, w) != min(at[0], at[1], at[2]) {
		s.press(port.KeyEnter, 0)
		s.frame()
	}
	s.press(port.KeyEnter, port.ModShift)
	s.frame()
	if !strings.Contains(w.FindCount(), "wrapped to bottom") || rfAt(t, w) != max(at[0], at[1], at[2]) {
		t.Fatalf("previous from the first: %q at %d", w.FindCount(), rfAt(t, w))
	}
	s.press(port.KeyEscape, 0)
	s.frame()
	if w.inp != nil || w.Focus() != "review" {
		t.Fatalf("esc: open %v focus %q", w.inp != nil, w.Focus())
	}
	if after := rfState(w); after != before {
		t.Fatalf("find changed the review:\n%s\n%s", before, after)
	}
}

// Matches are tinted in the review's excerpts, the current one apart.
func TestReviewFindTints(t *testing.T) {
	w, s := rfSurface(t)
	rfFind(w, s, "needle")
	l := w.ReviewList()
	var find, cur int
	snap := w.ReviewComposite()
	for i := 0; i < snap.Len(); i++ {
		it := snap.Item(i)
		if it.Kind != view.TextWindow || it.Text == nil || it.Text.Doc == nil || l.Decor == nil {
			continue
		}
		d := l.Decor(it.Text)
		if d == nil {
			continue
		}
		ts := it.Text.Doc.Buf.Snapshot()
		for _, sp := range d(ts, 0, ts.Text().Len()) {
			switch sp.Bg {
			case w.th.Tints.Find:
				find++
			case w.th.Tints.FindCurrent:
				cur++
			}
		}
	}
	if find < 2 || cur != 1 {
		t.Fatalf("tints: %d matches, %d current", find, cur)
	}
}

// A match in a folded item: not searched, its file counted; the fold
// stays and no mark changes (find opens no fold).
func TestReviewFindFoldedItemNotSearched(t *testing.T) {
	w, s := rfSurface(t)
	var c reviewdoc.ContentID
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "b/b.go" {
			c = it.Content
		}
	}
	w.setFolds(true, c)
	s.frame()
	if !w.rv.code.fold[c] {
		t.Fatal("premise: b's item not folded")
	}
	before := rfState(w)
	rfFind(w, s, "return 2")
	if got := w.FindCount(); got != "no matches · 1 file not searched"+rfRemoved {
		t.Fatalf("count %q", got)
	}
	s.press(port.KeyEnter, 0)
	s.frame()
	if !w.rv.code.fold[c] {
		t.Fatal("find opened the folded item")
	}
	s.chord('f', 0)
	s.typ("needle") // a and a's: b's is folded
	if got := w.FindCount(); !strings.HasPrefix(got, "1 of 2 · 1 file not searched") {
		t.Fatalf("count %q", got)
	}
	if after := rfState(w); after != before {
		t.Fatalf("find changed the review:\n%s\n%s", before, after)
	}
}

// A match only in a folded file: not walked, counted as not searched; the
// file stays folded.
func TestReviewFindFoldedFileNotSearched(t *testing.T) {
	w, s := rfSurface(t)
	w.codeAction(s.h, fileHeadID(t, w, "c/c.go"), reviewcomp.ActFoldFile)
	s.until("c folded", func() bool { return !w.codeBuilding() && w.ReviewComposite().FoldsFiles(w.rv.code.foldFiles) })
	s.frame()
	if !w.fileFoldedNow("c/c.go") {
		t.Fatal("premise: c/c.go not folded")
	}
	before := rfState(w)
	rfFind(w, s, "onlyinc")
	if got := w.FindCount(); got != "no matches · 1 file not searched"+rfRemoved {
		t.Fatalf("count %q", got)
	}
	s.press(port.KeyEnter, 0)
	s.press(port.KeyEnter, port.ModShift)
	s.frame()
	if !w.fileFoldedNow("c/c.go") {
		t.Fatal("find opened the folded file")
	}
	// a query that matches elsewhere still says it
	s.chord('f', 0)
	s.typ("needle")
	if got := w.FindCount(); !strings.HasSuffix(got, " · 1 file not searched"+rfRemoved) {
		t.Fatalf("count %q", got)
	}
	if after := rfState(w); after != before {
		t.Fatalf("find changed the review:\n%s\n%s", before, after)
	}
}

// A match only on a removed line: never searched, never walked; the
// count line says removed lines are not searched, once.
func TestReviewFindRemovedNotSearched(t *testing.T) {
	w, s := rfSurface(t)
	rfFind(w, s, "return 7")
	if got := w.FindCount(); got != "no matches"+rfRemoved {
		t.Fatalf("count %q", got)
	}
	s.chord('f', 0)
	s.typ("return")
	if got := w.FindCount(); got != "1 of 4"+rfRemoved {
		t.Fatalf("count %q", got)
	}
}

// Typing in the box reaches neither the review's text nor its keys.
func TestReviewFindTypingStaysInBox(t *testing.T) {
	w, s := rfSurface(t)
	before := rfState(w)
	texts := map[string]string{}
	for _, p := range []string{"a/a.go", "b/b.go"} {
		if t := w.tabs[p]; t != nil {
			texts[p] = t.doc.Buf.Snapshot().Text().String()
		}
	}
	rfFind(w, s, "zz x")
	s.press(port.KeyBackspace, 0)
	s.frame()
	s.press(port.KeyBackspace, 0)
	s.press(port.KeyTab, 0)
	s.frame()
	if w.inp == nil || w.inp.query() != "zz" {
		t.Fatalf("box %v %q", w.inp != nil, w.inp.query())
	}
	for p, txt := range texts {
		if w.tabs[p].doc.Buf.Snapshot().Text().String() != txt {
			t.Fatalf("%s edited", p)
		}
	}
	if after := rfState(w); after != before {
		t.Fatalf("typing changed the review:\n%s\n%s", before, after)
	}
}

// Replace is refused over the review, the box open or not.
func TestReviewFindReplaceRefused(t *testing.T) {
	w, s := rfSurface(t)
	if w.Run(s.h, CmdReplace); w.inp != nil || w.Message() != replaceNotHere {
		t.Fatalf("closed: open %v said %q", w.inp != nil, w.Message())
	}
	rfFind(w, s, "needle")
	w.Run(s.h, CmdReplace)
	if w.inp == nil || w.inp.repl || w.Message() != replaceNotHere {
		t.Fatalf("open: box %v repl %v said %q", w.inp != nil, w.inp != nil && w.inp.repl, w.Message())
	}
	s.chord('R', port.ModAlt) // cmd-alt-F? the replace key as bound
	s.frame()
	if w.inp != nil && w.inp.repl {
		t.Fatal("the replace line opened")
	}
}

// The review reloading while find is open: no crash, the count follows.
func TestReviewFindAcrossReload(t *testing.T) {
	w, s := rfSurface(t)
	rfFind(w, s, "needle")
	if got := w.FindCount(); !strings.HasPrefix(got, "1 of 3") {
		t.Fatalf("count %q", got)
	}
	fcWrite(t, w.cfg.Root, "c/c.go", strings.Replace(rfC1, "onlyinc", "onlyinc needle", 1))
	w.reviewDirty.Store(true) // as the reload key, without the key closing the box first
	w.wakeUp()
	rfBuilt(t, w, s)
	s.until("the count follows", func() bool { return w.inp == nil || strings.Contains(w.FindCount(), " of 4") })
	if w.inp == nil {
		t.Fatal("the reload closed the box")
	}
	for range 5 {
		s.press(port.KeyEnter, 0)
		s.frame()
	}
}

// No review to find in: refused in words, nothing opens.
func TestReviewFindNoReview(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	s.chord('R', port.ModAlt)
	s.frame()
	if w.Focus() != "review" {
		t.Fatalf("focus %q", w.Focus())
	}
	s.chord('f', 0)
	s.frame()
	if w.inp != nil || w.Message() != findNotHere {
		t.Fatalf("open %v said %q", w.inp != nil, w.Message())
	}
}

// Narrow: the misses take their short form before any of them is cut
// (below about 560 px of window, two panes, they are cut as the rest).
func TestReviewFindNarrowKeepsMisses(t *testing.T) {
	w, s := rfSurface(t)
	w.codeAction(s.h, fileHeadID(t, w, "c/c.go"), reviewcomp.ActFoldFile)
	s.until("c folded", func() bool { return !w.codeBuilding() && w.ReviewComposite().FoldsFiles(w.rv.code.foldFiles) })
	s.c.keep = true
	rfFind(w, s, "return")
	for _, c := range []struct {
		width   float32
		missing []string
	}{
		{1600, []string{"1 of 3 · 1 file not searched · removed lines not searched"}},
		{560, []string{"1+removed unsearched"}},
	} {
		s.size.X = c.width
		s.c.texts = nil
		s.frame()
		painted := strings.Join(s.c.texts, " ")
		for _, m := range c.missing {
			if !strings.Contains(painted, m) {
				t.Fatalf("%v px: no %q in the count %q", c.width, m, painted[max(0, strings.LastIndex(painted, "1 item")):])
			}
		}
	}
}

// An edit in a searched text recounts: the match it adds is walked. The
// edit goes into the needle's own line, so the excerpt still shows it.
func TestReviewFindRecountsOnEdit(t *testing.T) {
	w, s := rfSurface(t)
	rfFind(w, s, "needle")
	if got := w.FindCount(); !strings.HasPrefix(got, "1 of 3") {
		t.Fatalf("count %q", got)
	}
	p := w.inp.find.parts[w.inp.find.ms[0].part]
	snap := p.doc.Buf.Snapshot()
	at := w.inp.find.ms[0].b
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: at, End: at, Text: " needle"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	s.frame()
	if got := w.FindCount(); !strings.Contains(got, " of 4") {
		t.Fatalf("count after the edit %q", got)
	}
}

// reviewPart: only a live window over a file's own document, shown whole,
// is searched (not folded, a copy, a fixed document, a fallback with no
// window, no window yet, loading).
func TestReviewPartNotWhole(t *testing.T) {
	doc, err := view.NewDocumentBytes([]byte("a\nb\nc\n"), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(doc.Close)
	win := func(ok bool) func(*buffer.Snapshot) (view.Window, bool) {
		return func(*buffer.Snapshot) (view.Window, bool) { return view.Window{First: 1, Last: 1}, ok }
	}
	loading := func(*buffer.Snapshot, int, int) bool { return true }
	fixed, err := view.NewDocumentBytes([]byte("a\nb\nc\n"), buffer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fixed.Close)
	fixed.SetFixed("copy")
	for name, c := range map[string]struct {
		it   view.Item
		want bool
	}{
		"live":     {view.Item{Text: &view.TextItem{Path: "a", Doc: doc, Window: win(true)}}, true},
		"folded":   {view.Item{Folded: true, Text: &view.TextItem{Path: "a", Doc: doc, Window: win(true)}}, false},
		"unbound":  {view.Item{Text: &view.TextItem{Window: win(true)}}, false},
		"copy":     {view.Item{Text: &view.TextItem{Doc: doc, Window: win(true)}}, false},
		"fixed":    {view.Item{Text: &view.TextItem{Path: "a", Doc: fixed, Window: win(true)}}, false},
		"fallback": {view.Item{Text: &view.TextItem{Path: "a", Doc: doc}}, false},
		"nowin":    {view.Item{Text: &view.TextItem{Path: "a", Doc: doc, Window: win(false)}}, false},
		"loading":  {view.Item{Text: &view.TextItem{Path: "a", Doc: doc, Window: win(true), Loading: loading}}, false},
	} {
		p, ok := reviewPart(c.it)
		if ok != c.want || ok && (p.a != 2 || p.b != 3) {
			t.Fatalf("%s: ok %v [%d, %d)", name, ok, p.a, p.b)
		}
	}
}

// A not-examined row (a nested repository) is one file not searched,
// folded or not (restated from Neon's round 3, whose count named removed
// lines no more).
func TestReviewFindNotExaminedOnce(t *testing.T) {
	r := newR77(t, nil)
	if err := os.MkdirAll(filepath.Join(r.o.Root, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, filepath.Join(r.o.Root, "nested"), "init", "-q")
	r.write("nested/s.txt", "nested content\n")
	r.write("f1.txt", "changed line\n")
	r.reload()
	if p := r.w.rv.shown.Progress(); p.NotExamined != 1 {
		t.Fatalf("premise: expected NotExamined=1, got %+v", p)
	}
	r.w.setFocus(r.s.h, paneRight)
	for range 3 {
		r.s.frame()
	}
	want := "no matches · 1 file not searched" + rfRemoved
	rfFind(r.w, r.s, "nonexistent_query_xyz")
	if got := r.w.FindCount(); got != want {
		t.Fatalf("unfolded: got %q, want %q", got, want)
	}
	var nested string
	for _, it := range r.w.rv.shown.Items {
		if !it.Counted() {
			nested = it.Header.Title
		}
	}
	r.w.codeAction(r.s.h, fileHeadID(t, r.w, nested), reviewcomp.ActFoldFile)
	r.s.until("nested folded", func() bool {
		return !r.w.codeBuilding() && r.w.fileFoldedNow(nested) && r.w.ReviewComposite().FoldsFiles(r.w.rv.code.foldFiles)
	})
	r.s.frame()
	if got := r.w.FindCount(); got != want {
		t.Fatalf("folded: got %q, want %q", got, want)
	}
}

// A folded file in a hidden section is one file not searched (restated
// from Neon's round 1).
func TestReviewFindFoldedHiddenOnce(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := ScratchFiles("")
	files["a/a.go"] = rfA0
	files["t/t_test.go"] = "package t\n\nfunc helper() int {\n\tx := 1\n\treturn x\n}\n"
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
		l.Close()
	})
	s := newSurface(t, l.W)
	s.settle()
	fcWrite(t, root, "a/a.go", rfA1)
	fcWrite(t, root, "t/t_test.go", "package t\n\nfunc helper() int {\n\treturn 2 // onlyintest\n}\n")
	l.W.Run(s.h, CmdReviewReload)
	s.until("a.go and t_test.go in review", func() bool {
		return !l.W.Busy() && !l.W.rv.loading && !l.W.codeBuilding() && l.W.rv.shown != nil &&
			len(ffItemsOf(l.W, "a/a.go")) >= 1 && len(ffItemsOf(l.W, "t/t_test.go")) >= 1
	})
	l.W.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}
	fid := fileHeadID(t, l.W, "t/t_test.go")
	l.W.ReviewList().ScrollToItem(fid)
	s.frame()
	l.W.codeAction(s.h, fid, reviewcomp.ActFoldFile)
	s.until("t_test.go folded", func() bool {
		return !l.W.codeBuilding() && l.W.fileFoldedNow("t/t_test.go") && l.W.ReviewComposite().FoldsFiles(l.W.rv.code.foldFiles)
	})
	l.W.Run(s.h, CmdHideTests)
	s.until("Tests hidden", func() bool { return !l.W.codeBuilding() && l.W.rv.code.hide.Has(reviewdoc.SectionTests) })
	s.frame()
	rfFind(l.W, s, "onlyintest")
	if got, want := l.W.FindCount(), "no matches · 1 file not searched"+rfRemoved; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// The required idle test: on a 2,000-file review with the box open, idle
// frames do no find work (no recount: the parts are the same slice, and
// findSync allocates only the query's string); per-frame time and allocs, open and closed,
// are logged.
func TestReviewFindIdleNoRecount2000(t *testing.T) {
	w, h, frame := rf2000(t)
	measure := func(n int, fn func()) (time.Duration, uint64) {
		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		t0 := time.Now()
		for range n {
			fn()
		}
		d := time.Since(t0) / time.Duration(n)
		runtime.ReadMemStats(&m1)
		return d, (m1.Mallocs - m0.Mallocs) / uint64(n)
	}
	closedT, closedA := measure(20, frame)
	w.Run(h, CmdFind)
	frame()
	(&Driver{W: w, H: h}).Type("v15")
	for range 5 {
		frame()
	}
	f := w.inp.find
	if f == nil || !w.inp.review() || len(f.parts) == 0 || f.unsearched == 0 {
		t.Fatalf("premise: find over the review with parts and misses (%q)", w.FindCount())
	}
	parts, rv := &f.parts[0], f.rv
	openT, openA := measure(20, frame)
	_, syncA := measure(20, func() { w.findSync(nopHost{}) })
	if &f.parts[0] != parts || f.rv != rv {
		t.Fatal("an idle frame recounted")
	}
	t.Logf("2000 files, %d parts, %q: closed %v %d allocs/frame; open %v %d allocs/frame; findSync %d allocs", len(f.parts), w.FindCount(), closedT, closedA, openT, openA, syncA)
	if syncA > 1 { // the one: the box's text read as a string (input.query)
		t.Fatalf("an idle findSync allocates %d", syncA)
	}
}

// rf2000 is a built review of 2,000 files (64 on disk, the rest copies
// past the cap), with the keys, and its frame.
func rf2000(t *testing.T) (*Workspace, *testHost, func()) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cs := syntheticMassiveChangeSet(dir, 2000)
	for i, f := range cs.Files {
		f.Content = changeset.Text
		if i < 64 {
			p := filepath.Join(dir, filepath.FromSlash(f.NewPath))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, f.New.Data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	book, err := comments.OpenBook(&comments.MemJournal{}, comments.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = book.Close() })
	w, err := New(Config{Root: dir, Base: "HEAD", Font: testFont(), Book: book, Marks: reviewdoc.NewMemStore(), Port: fake.New(), Strict: true,
		ReviewLoad: func(context.Context, string, changeset.Options) (*changeset.ChangeSet, *wsfacts.Facts, error) {
			return cs, nil, nil
		},
	}, "main.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	w.SetWake(func() {})
	h, c := &testHost{}, &testCanvas{}
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	frame := func() {
		now = now.Add(16 * time.Millisecond)
		w.Frame(h, port.FrameInfo{Now: now, Size: port.Point{X: 1200, Y: 900}, Scale: 1}, c, testShaper{W: 8})
	}
	deadline := time.Now().Add(30 * time.Second)
	for w.rv.shown == nil || w.Busy() || w.rv.loading || w.codeBuilding() {
		frame()
		if time.Now().After(deadline) {
			t.Fatal("the 2,000-file review did not build")
		}
		time.Sleep(time.Millisecond)
	}
	w.Event(h, port.FocusEvent{Focused: true})
	w.setFocus(h, paneRight)
	for range 10 {
		frame()
	}
	return w, h, frame
}

// Six deleted files show as copies (painted or not), never searched: each
// is one file not searched, none collapsed onto another (restated from
// Neon's round 1, which counted only the unpainted ones: the whitelist
// counts every copy).
func TestReviewFindDeletedCopiesEachCounted(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := ScratchFiles("")
	files["a/a.go"] = rfA0
	var delPaths []string
	for k := 1; k <= 6; k++ {
		p := fmt.Sprintf("d%d/d%d.go", k, k)
		delPaths = append(delPaths, p)
		var b strings.Builder
		fmt.Fprintf(&b, "package d%d\n\nfunc D%d() int {\n", k, k)
		for line := range 30 {
			fmt.Fprintf(&b, "\t_ = %d // deleted_only_%d\n", line, k)
		}
		b.WriteString("\treturn 0\n}\n")
		files[p] = b.String()
	}
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: Sample, Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if b, ok := l.W.cfg.Marks.(reviewdoc.Behind); ok {
			b.Flush(10 * time.Second)
		}
		l.Close()
	})
	s := newSurface(t, l.W)
	s.settle()
	fcWrite(t, root, "a/a.go", rfA1)
	for _, p := range delPaths {
		if err := os.Remove(filepath.Join(root, p)); err != nil {
			t.Fatal(err)
		}
	}
	l.W.Run(s.h, CmdReviewReload)
	s.until("review built with 6 deleted files", func() bool {
		if l.W.Busy() || l.W.rv.loading || l.W.codeBuilding() || l.W.rv.shown == nil {
			return false
		}
		if len(ffItemsOf(l.W, "a/a.go")) < 1 {
			return false
		}
		for _, p := range delPaths {
			if len(ffItemsOf(l.W, p)) < 1 {
				return false
			}
		}
		return true
	})
	l.W.setFocus(s.h, paneRight)
	for range 3 {
		s.frame()
	}

	rfFind(l.W, s, "deleted_only_6")
	if got, want := l.W.FindCount(), fmt.Sprintf("no matches · %d files not searched", len(delPaths))+rfRemoved; got != want {
		t.Fatalf("got %q, want %q (each deleted file's copy counted once, by item)", got, want)
	}
}
