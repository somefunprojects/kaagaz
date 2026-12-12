package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// Piece 10: a folded file is its head row (foldfile.go). What targets
// something inside it opens it first, then lands; the keys on its head act
// on the file; its items' folds come back as they were.

// ffFold folds (or opens) title by its head's chevron, and checks it took.
func ffFold(t *testing.T, w *Workspace, s *surface, title string, fold bool) {
	t.Helper()
	if w.fileFoldedNow(title) != fold {
		w.codeAction(s.h, fileHeadID(t, w, title), reviewcomp.ActFoldFile)
	}
	s.until("the file's fold shown", func() bool { return !w.codeBuilding() && w.ReviewComposite().FoldsFiles(w.rv.code.foldFiles) })
	s.frame()
	if w.fileFoldedNow(title) != fold {
		t.Fatalf("%s folded %v, want %v", title, w.fileFoldedNow(title), fold)
	}
}

func TestFoldedFileStepOpensAndLands(t *testing.T) {
	l, s := fcSurface(t, 6)
	defer l.Close()
	w := l.W
	na := len(ffItemsOf(w, "a/a.go"))
	ffFold(t, w, s, "a/a.go", true)
	if len(ffItemsOf(w, "a/a.go")) != 0 {
		t.Fatal("premise: a/a.go's items have rows while it is folded")
	}
	// the item step from the top: when it reaches a/a.go, the file opens
	// and the caret is in its item's excerpt
	w.ReviewList().Unfocus(paneHost{s.h})
	w.dropAim()
	for range 20 {
		w.Run(s.h, CmdItemNext)
		s.frame()
		if it := w.caretItem(); it != nil && it.Header.Title == "a/a.go" {
			if w.fileFoldedNow("a/a.go") || len(ffItemsOf(w, "a/a.go")) != na {
				t.Fatalf("the step landed in a/a.go with it folded %v, %d of %d item heads", w.fileFoldedNow("a/a.go"), len(ffItemsOf(w, "a/a.go")), na)
			}
			return
		}
		if hd, ok := w.headWithCaret(); ok && len(w.ReviewComposite().FoldedItems(hd)) > 0 {
			t.Fatalf("the step stopped on a folded file's head (%q)", w.Message())
		}
	}
	t.Fatalf("the steps never reached a/a.go (%q)", w.Message())
}

// The call order's and an agent's walk land by landItem: a stop in a
// folded file opens it, then lands in the item.
func TestFoldedFileLandItemOpensIt(t *testing.T) {
	l, s := fcSurface(t, 6)
	defer l.Close()
	w := l.W
	ffFold(t, w, s, "gen/g.go", true)
	var c reviewdoc.ContentID
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "gen/g.go" {
			c = it.Content
		}
	}
	if !w.landItem(s.h, c) {
		t.Fatal("landItem refused an item of a folded file")
	}
	s.until("built", func() bool { return !w.codeBuilding() })
	s.frame()
	if w.fileFoldedNow("gen/g.go") {
		t.Fatal("landing in a folded file left it folded")
	}
	at := w.caretItem() // in its excerpt, or on its head when it has no live one (landItem)
	if hd, ok := w.headWithCaret(); at == nil && ok {
		at = w.ReviewComposite().ItemOf(hd)
	}
	if at == nil || at.Content != c {
		t.Fatalf("the caret is at %v, not the item landed on", at)
	}
	if _, ok := w.ReviewComposite().Head(c); !ok {
		t.Fatal("the item landed on has no head row")
	}
}

// On a folded file's head the keys act on the file: the mark key ticks
// all of it (the file stays folded, its boxes ticked in both runs), the
// item key and the fold caret open it, and clicking the rest of the row
// does nothing (piece 12).
func TestFoldedFileHeadKeys(t *testing.T) {
	l, s := fcSurface(t, 6)
	defer l.Close()
	w := l.W
	fcTabsCaughtUp(t, l, s, 6) // a tab taking in the writes late reloads the review: a mark then waits ("Review reloading")
	s.until("a/a.go's excerpt live", func() bool { return w.CodeGoTo(s.h, "return 222") == nil })
	s.frame()
	w.Run(s.h, CmdFoldFile)
	s.frame()
	if _, ok := w.aimedFile(); !ok {
		t.Fatal("premise: the caret is not on the folded file's head")
	}
	w.Run(s.h, CmdMarkReviewed)
	s.frame()
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "a/a.go" && it.State != reviewdoc.Reviewed {
			t.Fatalf("the mark key on a folded file's head left %s unticked (%q)", it.Header.Title, w.Message())
		}
		if it.Header.Title != "a/a.go" && it.State == reviewdoc.Reviewed {
			t.Fatal("the mark key ticked another file")
		}
	}
	if !w.fileFoldedNow("a/a.go") {
		t.Fatal("ticking the folded file opened it")
	}
	snap := w.ReviewComposite()
	boxes := 0
	for i := 0; i < snap.Len(); i++ {
		x := snap.Item(i)
		if x.Head != nil && x.Head.Kind == view.HeadFile && snap.ItemOf(x.ID).Header.Title == "a/a.go" {
			if x.Head.Cells[0].Mark != view.MarkDone {
				t.Errorf("a folded run's box is %v after the tick", x.Head.Cells[0].Mark)
			}
			boxes++
		}
	}
	if boxes != 2 {
		t.Fatalf("%d heads of a/a.go, want its two runs'", boxes)
	}
	w.Run(s.h, CmdFoldItem)
	s.frame()
	if w.fileFoldedNow("a/a.go") {
		t.Fatal("the item key on a folded file's head did not open it")
	}
	ffFold(t, w, s, "a/a.go", true)
	fh := fileHeadID(t, w, "a/a.go")
	list := w.ReviewList()
	list.ScrollToItem(fh)
	s.frame()
	s.frame()
	// Piece 12: a folded file's row is a HeadFile like any other — rest of row
	// does nothing (arrow pointer), fold caret unfolds it, path opens the file.
	restPt := offPathPoint(t, list, w.reviewRect(), fh)
	if got := w.shapeAt(restPt); got != port.CursorDefault {
		t.Errorf("shape over rest of folded file's head = %v, want CursorDefault", got)
	}
	s.click(restPt, 1)
	s.frame()
	if !w.fileFoldedNow("a/a.go") {
		t.Fatal("a click on the rest of a folded file's head unfolded it")
	}
	fp, ok := list.ActionPoint(fh, reviewcomp.ActFoldFile)
	if !ok {
		t.Fatal("no fold caret on folded a/a.go")
	}
	s.click(screenOf(w, fp), 1)
	s.frame()
	if w.fileFoldedNow("a/a.go") {
		t.Fatal("the fold caret on a folded file's head did not unfold it")
	}
}

// An item folded in a file, the file folded and opened: the item is still
// folded. Fold All leaves files as they are; Open All opens them.
func TestFoldedFileKeepsItemFoldsAndAllKeys(t *testing.T) {
	l, s := fcSurface(t, 6)
	defer l.Close()
	fcTabsCaughtUp(t, l, s, 6) // manager edit 2026-12-05: a copy's fold is kept only while its tab matches the load (fold record parked)
	w := l.W
	var g []reviewdoc.ContentID
	for _, it := range w.rv.shown.Items {
		if it.Header.Title == "gen/g.go" {
			g = append(g, it.Content)
		}
	}
	w.setFolds(true, g[1])
	s.frame()
	ffFold(t, w, s, "gen/g.go", true)
	ffFold(t, w, s, "gen/g.go", false)
	snap := w.ReviewComposite()
	for k, c := range g {
		hd, ok := snap.Head(c)
		if !ok {
			t.Fatalf("item %d of gen/g.go has no head after the file opened", k)
		}
		i, _ := snap.Index(hd)
		if f := snap.Item(i).Head.Folded; f != (k == 1) {
			t.Errorf("item %d of gen/g.go folded %v after the file folded and opened", k, f)
		}
	}
	ffFold(t, w, s, "a/a.go", true)
	w.Run(s.h, CmdFoldCloseAll)
	for range 10 {
		s.frame()
	}
	if !w.fileFoldedNow("a/a.go") || w.fileFoldedNow("gen/g.go") || w.fileFoldedNow("b/b.go") {
		t.Fatalf("fold all changed the files' folds: %v", w.rv.code.foldFiles)
	}
	w.Run(s.h, CmdFoldOpenAll)
	s.until("built", func() bool { return !w.codeBuilding() })
	for range 10 {
		s.frame()
	}
	if len(w.rv.code.foldFiles) != 0 || len(ffItemsOf(w, "a/a.go")) == 0 {
		t.Fatalf("open all left files folded: %v", w.rv.code.foldFiles)
	}
}

// A comment on removed lines of a folded file, opened from the tray: the
// file opens and the comment's box shows (note 24's class G).
func TestFoldedFileCommentJumpOpensIt(t *testing.T) {
	l, s, d := hsSurface(t, 2)
	defer l.Close()
	w := l.W
	at, ok := w.CodeRemovedPoint("x := 1")
	if !ok {
		t.Fatalf("premise: no removed row\n%s", dump(w))
	}
	d.Click(at, 1)
	d.Type("why was this dropped")
	d.Key(port.KeyEnter, 0)
	s.frame()
	vs := l.Book.ListBase("")
	if len(vs) != 1 {
		t.Fatalf("premise: %d base comments", len(vs))
	}
	ffFold(t, w, s, "a/a_test.go", true)
	if _, ok := w.ReviewComposite().BaseHome(vs[0].Path, vs[0].Start); ok {
		t.Fatal("premise: a folded file's removed row is a row")
	}
	if !w.hiddenBase(&vs[0]) {
		t.Error("the tray takes a comment of a folded file for one with no place")
	}
	w.jumpToComment(s.h, vs[0].ID)
	s.until("built", func() bool { return !w.codeBuilding() })
	s.frame()
	if w.fileFoldedNow("a/a_test.go") {
		t.Fatal("opening the comment left its file folded")
	}
	if _, ok := w.ReviewComposite().BaseHome(vs[0].Path, vs[0].Start); !ok || !w.box.open[vs[0].ID] {
		t.Fatalf("the comment's row %v, its box %v (%q)", ok, w.box.open[vs[0].ID], w.Message())
	}
}

// An agent's edit inside a folded file (a reload): it stays folded, its
// head's +N −M the new ones.
func TestFoldedFileStaysFoldedOverAnEdit(t *testing.T) {
	l, s := fcSurface(t, 6)
	defer l.Close()
	w := l.W
	ffFold(t, w, s, "b/b.go", true)
	before := ffHeadWords(t, w, "b/b.go")
	fcWrite(t, w.cfg.Root, "b/b.go", "package b\n\nfunc B() int {\n\treturn 1 //nolint\n}\n\nfunc C() int {\n\treturn 3\n}\n")
	w.Run(s.h, CmdReviewReload)
	s.until("reloaded", func() bool {
		return !w.Busy() && !w.rv.loading && !w.codeBuilding() && w.rv.code.doc == w.rv.shown && ffHeadWords(t, w, "b/b.go") != before
	})
	if !w.fileFoldedNow("b/b.go") || len(ffItemsOf(w, "b/b.go")) != 0 {
		t.Fatal("an edit inside the folded file opened it")
	}
	if got := ffHeadWords(t, w, "b/b.go"); !strings.Contains(got, fmt.Sprintf("%d items", len(w.rv.shown.FileContents("b/b.go")))) {
		t.Fatalf("the folded head after the edit says %q", got)
	}
}

func ffHeadWords(t *testing.T, w *Workspace, title string) string {
	t.Helper()
	snap := w.ReviewComposite()
	for i := 0; i < snap.Len(); i++ {
		x := snap.Item(i)
		if x.Head != nil && x.Head.Kind == view.HeadFile && snap.ItemOf(x.ID) != nil && snap.ItemOf(x.ID).Header.Title == title {
			var ws []string
			for _, c := range x.Head.Cells {
				if c.Text != "" {
					ws = append(ws, c.Text)
				}
			}
			return fmt.Sprint(ws)
		}
	}
	return ""
}

// A folded file with unsaved edits: its box ticks none of its items, as a
// tick skips an item whose lines drifted (R115) and says so in the strip;
// the item key on one of them refuses as it does on a drifted item. The
// file stays folded.
func TestFoldedFileUnsavedTicksNothing(t *testing.T) {
	r := threeItems(t, -1)
	w, s := r.w, r.s
	if err := w.CodeGoTo(s.h, "// Point is"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.driver().Type("/*unsaved*/ ")
	s.frame()
	if !w.ReviewComposite().Drifted(r.content(1)) {
		t.Fatal("premise: item 1 did not drift after unsaved edit")
	}
	title := w.rv.shown.Items[0].Header.Title
	ffFold(t, w, s, title, true)
	if w.ReviewComposite().Drifted(r.content(1)) {
		t.Fatal("premise: a folded file's item counts drifted (no excerpt shown)")
	}
	r.pressFileBox()
	if !strings.Contains(w.Message(), "0 ticked, 3 unsaved skipped") {
		t.Fatalf("the folded file's box said %q", w.Message())
	}
	for _, it := range w.rv.shown.Items {
		if it.State == reviewdoc.Reviewed {
			t.Fatalf("the box of a folded file with unsaved edits ticked %v", it.Content)
		}
	}
	if !w.fileFoldedNow(title) || r.fileBox() != view.MarkOpen {
		t.Fatalf("after the press: folded %v, box %v", w.fileFoldedNow(title), r.fileBox())
	}
	w.markItem(w.rv.shown.Items[0])
	if w.Message() != "Unsaved changes — save to tick" || w.rv.shown.Items[0].State == reviewdoc.Reviewed {
		t.Fatalf("the item key on an item of a folded file with unsaved edits: %q", w.Message())
	}
}

// A folded file's head says what its fold hides, as a folded item's head:
// "unsaved" with the file's unsaved edits, and its drafts (job B).
func TestFoldedFileHeadSaysUnsavedAndDrafts(t *testing.T) {
	r := threeItems(t, -1)
	w, s := r.w, r.s
	title := w.rv.shown.Items[0].Header.Title
	if err := w.CodeGoTo(s.h, "// Point is"); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.driver().Type("/*unsaved*/ ")
	s.frame()
	ffFold(t, w, s, title, true)
	s.until("the head's words", func() bool { return !w.codeBuilding() && strings.Contains(ffHeadWords(t, w, title), "unsaved") })
	words := ffHeadWords(t, w, title)
	if strings.Contains(words, "draft") {
		t.Fatalf("premise: a draft before one was made: %q", words)
	}
	tb := w.tabs[title]
	if tb == nil {
		t.Fatalf("premise: %s not open in a tab", title)
	}
	bs := tb.doc.Buf.Snapshot()
	txt := bs.Text().String()
	at := strings.Index(txt, "func Zero")
	if at < 0 {
		t.Fatalf("premise: no func Zero in %q", txt)
	}
	if _, err := r.l.Book.Add(title, comments.Selection{Rev: uint64(bs.Rev()), Start: at, End: at + len("func Zero"), Quote: "func Zero"}, "why", comments.Human); err != nil {
		t.Fatal(err)
	}
	w.bookChanged()
	s.until("the draft on the head", func() bool { return !w.codeBuilding() && strings.Contains(ffHeadWords(t, w, title), "1 draft") })
	if !strings.Contains(ffHeadWords(t, w, title), "unsaved") || !w.fileFoldedNow(title) {
		t.Fatalf("the folded head says %q", ffHeadWords(t, w, title))
	}
}

// fcTabsCaughtUp waits for fcSurface's open tabs to take in its writes and
// for the review that taking in loads again (pollTab) to be shown: a key
// pressed while that load is under way is refused ("Review reloading").
func fcTabsCaughtUp(t *testing.T, l *Loop, s *surface, n int) {
	t.Helper()
	s.until("the tabs took in the writes, the review loaded after", func() bool {
		for name, want := range map[string]string{"gen/g.go": fcFuncs("G", n, 2), "a/a.go": "return 222", "b/b.go": "return 1 //nolint"} {
			if tb := l.W.tabs[name]; tb != nil && !strings.Contains(tb.doc.Buf.Snapshot().Text().String(), want) {
				return false
			}
		}
		rv := &l.W.rv
		return !l.W.Busy() && !rv.loading && !l.W.reviewDirty.Load() && !l.W.codeBuilding() && rv.sess != nil && rv.sess.Doc() == rv.shown
	})
	s.frame()
}

// The mark key on a folded file's head whose items are all ticked unticks
// them, as on a ticked item; again, it ticks them. The file stays folded.
func TestFoldedFileHeadKeyUnticks(t *testing.T) {
	l, s := fcSurface(t, 6)
	defer l.Close()
	w := l.W
	fcTabsCaughtUp(t, l, s, 6)
	s.until("a/a.go's excerpt live", func() bool { return w.CodeGoTo(s.h, "return 222") == nil })
	s.frame()
	w.Run(s.h, CmdFoldFile)
	s.frame()
	state := func() (ticked, open int) {
		for _, it := range w.rv.shown.Items {
			if it.Header.Title == "a/a.go" {
				if it.State == reviewdoc.Reviewed {
					ticked++
				} else {
					open++
				}
			}
		}
		return
	}
	w.Run(s.h, CmdMarkReviewed)
	s.frame()
	if tk, op := state(); op != 0 || tk == 0 {
		t.Fatalf("premise: the key ticked %d, left %d (%q)", tk, op, w.Message())
	}
	if _, ok := w.aimedFile(); !ok {
		t.Fatal("premise: the caret left the folded head")
	}
	w.Run(s.h, CmdMarkReviewed)
	s.frame()
	if tk, _ := state(); tk != 0 || !strings.Contains(w.Message(), "unticked") {
		t.Fatalf("the key on a ticked folded file left %d ticked (%q)", tk, w.Message())
	}
	if !w.fileFoldedNow("a/a.go") {
		t.Fatal("unticking opened the file")
	}
	w.Run(s.h, CmdMarkReviewed)
	s.frame()
	if _, op := state(); op != 0 {
		t.Fatalf("the key again left %d unticked (%q)", op, w.Message())
	}
}
