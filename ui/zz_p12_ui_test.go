package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// Attack (7) & Promise: in a tour, file headers (HeadFile) use key "head|..."
// rather than "file|...". OnHeadDouble in ui/mbview.go only skips keys with
// prefix "file|", so double-clicking the rest of a tour file header row enters
// the file instead of doing nothing.
func TestZZP12TourHeadRestDoubleClick(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	w, h := x.l.W, x.s.h
	req := tourOf(t, x, tourText)
	ctl := NewControl(w, wire.NewHub(nil))
	_, xs, err := ctl.checks().showTour(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.openTour(h, req.Title, req.Tour, xs, true); err != nil {
		t.Fatal(err)
	}
	x.s.settle()
	p := w.focusedResults()
	if p == nil || p.by != byTour {
		t.Fatal("premise: no tour shown")
	}

	var fh view.ItemID
	snap := p.list.Painted()
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Kind == view.Header && it.Head != nil && it.Head.Kind == view.HeadFile {
			fh = it.ID
			break
		}
	}
	if fh == 0 {
		t.Fatal("premise: no HeadFile painted in tour")
	}
	p.list.ScrollToItem(fh)
	x.s.frame()
	x.s.frame()
	prs := p.list.PathRects(fh)
	if len(prs) == 0 {
		t.Fatal("premise: no path rects on tour HeadFile")
	}
	lastPR := prs[len(prs)-1]
	body := w.reviewRect()
	restPt := port.Point{X: body.Min.X + lastPR.Max.X + 16, Y: body.Min.Y + (lastPR.Min.Y+lastPR.Max.Y)/2}
	if got := w.shapeAt(restPt); got != port.CursorDefault {
		t.Errorf("shape over rest of tour HeadFile = %v, want CursorDefault", got)
	}

	w.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 1, Pos: restPt})
	w.Event(h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: restPt})
	w.Event(h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Clicks: 2, Pos: restPt})
	w.Event(h, port.PointerEvent{Kind: port.PointerRelease, Button: port.ButtonPrimary, Pos: restPt})
	x.s.settle()

	if w.Focus() == "file" || w.curPath() == "pkg/c.go" {
		t.Fatalf("double-click on rest of tour HeadFile opened file: focus=%q cur=%q", w.Focus(), w.curPath())
	}
}

func (w *Workspace) curPath() string {
	if w.cur == nil {
		return ""
	}
	return w.cur.path
}

// Attack (6): a results file that has since been deleted on disk (while held in
// w.tabs by search results' live excerpt, without opening a file tab) still
// opens its stale in-memory buffer on path click instead of reporting deleted
// and opening nothing.
func TestZZP12ResultsDeletedOnDiskOpensStaleBuffer(t *testing.T) {
	files := map[string]string{
		"a.go":   "package a\n\nfunc One() {}\n",
		"del.go": "package del\n\nfunc One() {}\n",
	}
	r := newDefRigOf(t, files)
	r.showHits(refLine("a.go", 3), refLine("del.go", 3))
	w := r.w
	res := w.listResults()
	list := res.list

	// del.go was never opened as a file tab; delete it from disk and inform CheckDisk.
	if w.fileTab(w.tabs["del.go"]) != nil {
		t.Fatal("premise: del.go should not be an open file tab")
	}
	delFull := filepath.Join(w.cfg.Root, "del.go")
	if err := os.Remove(delFull); err != nil {
		t.Fatal(err)
	}
	r.g.mu.Lock()
	r.g.fail[delFull] = os.ErrNotExist
	r.g.mu.Unlock()
	w.CheckDisk("del.go")
	r.settle()
	r.frame()

	w.setFocus(r.h, paneRight)
	did := mbID(t, r, "file|del.go")
	list.ScrollToItem(did)
	r.frame()
	r.frame()
	r.press(pathCenter(t, list, w.reviewRect(), did, 0), 0)
	r.settle()
	r.frame()

	if w.fileTab(w.tabs["del.go"]) != nil || w.curPath() == "del.go" {
		t.Fatalf("deleted results file opened as a tab (cur=%q)", w.curPath())
	}
	if msg := w.Message(); !strings.Contains(strings.ToLower(msg), "deleted") {
		t.Fatalf("deleted results file status = %q, want deleted", msg)
	}
}

// Promise & Attack (1): a file in the review pane that had live excerpts (so
// wsBuffers opened it in w.tabs) and was subsequently deleted on disk opens its
// stale in-memory buffer on path click instead of saying deleted.
func TestZZP12ReviewDeletedOnDiskOpensStaleBuffer(t *testing.T) {
	base := map[string]string{
		"keep.go": "package keep\n",
		"mod.go":  "package mod\n\nfunc F() int {\n\treturn 1\n}\n",
	}
	after := map[string]*string{
		"mod.go": strPtr("package mod\n\nfunc F() int {\n\treturn 2\n}\n"),
	}
	l, s, root := openReviewFixture(t, base, after, false)
	w := l.W
	if w.fileTab(w.tabs["mod.go"]) != nil {
		t.Fatal("premise: mod.go should not be an open file tab")
	}
	if err := os.Remove(filepath.Join(root, "mod.go")); err != nil {
		t.Fatal(err)
	}
	w.CheckDisk("mod.go")
	s.settle()
	s.frame()

	w.setFocus(s.h, paneRight)
	list := w.ReviewList()
	id := fileHeadID(t, w, "mod.go")
	list.ScrollToItem(id)
	s.frame()
	s.frame()
	s.click(pathCenter(t, list, w.reviewRect(), id, 0), 1)
	s.settle()
	s.frame()

	if w.fileTab(w.tabs["mod.go"]) != nil || w.curPath() == "mod.go" {
		t.Fatalf("deleted review file opened as a tab (cur=%q)", w.curPath())
	}
	if msg := w.Message(); !strings.Contains(strings.ToLower(msg), "deleted") {
		t.Fatalf("deleted review file status = %q, want deleted", msg)
	}
}

// Attack (5): double-click on a line number in a read-only copy excerpt
// (e.g., line-endings changed LF -> CRLF so the excerpt is a copy with
// snap.PathOf(id) == "") ignores the clicked line and always opens at
// itemFirstLine(it).
func TestZZP12CopyExcerptLineNumDoubleClickOpensClickedLine(t *testing.T) {
	before := strings.Join([]string{
		"package copy",
		"",
		"func F() int {",
		"\ta := 1",
		"\tx1 := 1",
		"\tx2 := 2",
		"\tx3 := 3",
		"\tx4 := 4",
		"\tx5 := 5",
		"\tx6 := 6",
		"\tb := 2",
		"\treturn a + b + x1 + x2 + x3 + x4 + x5 + x6",
		"}",
		"",
	}, "\n")
	// Modify line 4 (a := 100\r\n) and line 11 (b := 200\r\n): mixed endings make
	// the item a read-only copy excerpt while keeping both lines in one item.
	lines := strings.Split(strings.TrimSuffix(before, "\n"), "\n")
	lines[3] = "\ta := 100\r"
	lines[10] = "\tb := 200\r"
	after := strings.Join(lines, "\n") + "\n"

	l, s, _ := openReviewFixture(t, map[string]string{"copy.go": before}, map[string]*string{"copy.go": strPtr(after)}, false)
	w := l.W
	list := w.ReviewList()
	items := ffItemsOf(w, "copy.go")
	if len(items) == 0 {
		t.Fatal("premise: no items for copy.go")
	}
	snap := w.ReviewComposite()
	var copyID view.ItemID
	for _, itID := range items {
		it := snap.ItemOf(itID)
		if it == nil {
			continue
		}
		for _, tid := range snap.Texts(it.Content) {
			if snap.PathOf(tid) == "" {
				copyID = tid
				break
			}
		}
		if copyID != 0 {
			break
		}
	}
	if copyID == 0 {
		t.Fatal("premise: expected copy excerpt for mixed-CRLF file")
	}

	list.ScrollToItem(copyID)
	s.frame()
	s.frame()
	ed := list.EditorOf(copyID)
	if ed == nil {
		t.Fatal("premise: copy excerpt has no editor")
	}
	edText := ed.Text()
	off200 := strings.Index(edText, "b := 200")
	if off200 < 0 {
		t.Fatalf("premise: b := 200 missing from copy excerpt:\n%s", edText)
	}
	list.RevealOffset(copyID, off200)
	s.frame()
	s.frame()
	top, ok := list.TextOrigin(copyID)
	if !ok {
		t.Fatal("premise: copy excerpt not painted")
	}
	minX, maxX := ed.LineNumX()
	_, rows := ed.PaintedRows()
	var targetRowY float32
	found := false
	edLines := strings.Split(edText, "\n")
	for _, pr := range rows {
		if pr.Line >= 0 && pr.Line < len(edLines) && strings.Contains(edLines[pr.Line], "b := 200") {
			targetRowY = pr.Y
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("premise: did not find painted row for second change in copy excerpt:\n%s", edText)
	}
	lnPt := screenOf(w, port.Point{X: (minX + maxX) / 2, Y: top + targetRowY + 4})
	s.click(lnPt, 1)
	s.click(lnPt, 2)
	tab := waitFileTab(t, s, w, "copy.go")
	if got := curLine1(tab); got != 11 {
		t.Fatalf("copy excerpt line-num double-click landed on line %d, want 11 (fell back to itemFirstLine=4)", got)
	}
}

// Attack (1): when a file's review item is a copy excerpt (liveID == 0, e.g.,
// mixed CRLF endings at line 15) and the open tab has unsaved edits inserting
// lines above the first change, clicking the file header path opens at the
// stale review line instead of the first change's line in the current text.
func TestZZP12CopyExcerptUnsavedEditsFirstChange(t *testing.T) {
	var b strings.Builder
	b.WriteString("package crlf\n\n")
	for i := 3; i <= 20; i++ {
		b.WriteString("// line\n")
	}
	before := b.String()
	lines := strings.Split(strings.TrimSuffix(before, "\n"), "\n")
	// Change only line 15 (0-based 14) with a CRLF ending -> mixed endings (copy excerpt, TargetLine=14).
	lines[14] = "// first change here\r"
	after := strings.Join(lines, "\n") + "\n"

	l, s, _ := openReviewFixture(t, map[string]string{"crlf.go": before}, map[string]*string{"crlf.go": strPtr(after)}, false)
	w := l.W
	s.open("crlf.go")
	s.settle()
	tCRLF := w.tabs["crlf.go"]
	if tCRLF == nil {
		t.Fatal("premise: crlf.go not open")
	}
	// Insert 6 lines at top of crlf.go (unsaved edits) so line 15 becomes line 21.
	tCRLF.ed.Jump(paneHost{s.h}, 0, 0)
	s.driver().Type("// u1\n// u2\n// u3\n// u4\n// u5\n// u6\n")
	s.frame()

	s.open("keep.go")
	s.settle()
	w.setFocus(s.h, paneRight)
	list := w.ReviewList()
	id := fileHeadID(t, w, "crlf.go")
	list.ScrollToItem(id)
	s.frame()
	s.frame()
	s.click(pathCenter(t, list, w.reviewRect(), id, 0), 1)
	tab := waitFileTab(t, s, w, "crlf.go")
	if got := curLine1(tab); got != 21 {
		t.Fatalf("CRLF copy excerpt with unsaved edits landed on line %d, want 21", got)
	}
}

// Promise & Attack (1): when ranking puts a later item (e.g. a Decisions/nolint
// item at line 15) first under a file's HeadFile header, clicking the file
// header's path opens at that later item (line 15) instead of the file's first
// change (line 4).
func TestZZP12RankedLateItemOpensBeforeFirstChange(t *testing.T) {
	before := strings.Join([]string{
		"package ranked",
		"",
		"func Early() int {",
		"\treturn 1",
		"}",
		"",
		"// gap",
		"// gap",
		"// gap",
		"// gap",
		"// gap",
		"// gap",
		"",
		"func Late() int {",
		"\treturn 1",
		"}",
		"",
	}, "\n")
	after := strings.Join([]string{
		"package ranked",
		"",
		"func Early() int {",
		"\treturn 2",
		"}",
		"",
		"// gap",
		"// gap",
		"// gap",
		"// gap",
		"// gap",
		"// gap",
		"",
		"func Late() int {",
		"\t//nolint:errcheck",
		"\treturn 2",
		"}",
		"",
	}, "\n")

	l, s, _ := openReviewFixture(t, map[string]string{"ranked.go": before}, map[string]*string{"ranked.go": strPtr(after)}, false)
	w := l.W
	list := w.ReviewList()
	id := fileHeadID(t, w, "ranked.go")
	list.ScrollToItem(id)
	s.frame()
	s.frame()
	s.click(pathCenter(t, list, w.reviewRect(), id, 0), 1)
	tab := waitFileTab(t, s, w, "ranked.go")
	if got := curLine1(tab); got != 4 {
		t.Fatalf("file header path click on ranked.go landed on line %d, want first change at line 4", got)
	}
}
