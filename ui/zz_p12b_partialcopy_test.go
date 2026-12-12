package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// p12bMixedSrc is a file whose one review item has two parts: one shown
// live (an LF change) and one only as a read-only copy (its line given a
// CRLF ending: a changed ending is shown in the document's words). live
// says which of the two changes (line 4 "a", line 11 "b") stays LF.
func p12bMixedSrc(liveA bool) (before, after string) {
	lines := []string{
		"package mix",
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
	}
	before = strings.Join(lines, "\n")
	ch := append([]string(nil), lines...)
	if liveA {
		ch[3] = "\ta := 100"
		ch[10] = "\tb := 200\r"
	} else {
		ch[3] = "\ta := 100\r"
		ch[10] = "\tb := 200"
	}
	return before, strings.Join(ch, "\n")
}

// p12bMixedItem returns the one item head of mix.go, its live text item and
// its copy text item, failing when the premise (one item shown partly live,
// partly as a copy) does not hold.
func p12bMixedItem(t *testing.T, w *Workspace) (live, cp view.ItemID) {
	t.Helper()
	snap := w.ReviewComposite()
	for _, hd := range ffItemsOf(w, "mix.go") {
		it := snap.ItemOf(hd)
		if it == nil {
			continue
		}
		live, cp = 0, 0
		for _, tid := range snap.Texts(it.Content) {
			if snap.PathOf(tid) != "" {
				live = tid
			} else {
				cp = tid
			}
		}
		if live != 0 && cp != 0 {
			return live, cp
		}
	}
	t.Fatalf("premise: no item of mix.go shown partly live and partly as a copy (items %v)", ffItemsOf(w, "mix.go"))
	return 0, 0
}

// p12bTypeAtLine types text at the start of 1-based line n of the open tab
// path (unsaved).
func p12bTypeAtLine(t *testing.T, s *surface, w *Workspace, path string, n int, text string) {
	t.Helper()
	s.open(path)
	s.settle()
	tb := w.tabs[path]
	if tb == nil || w.cur != tb {
		t.Fatalf("premise: %s not open", path)
	}
	off := tb.doc.Buf.Snapshot().Text().LineStart(n - 1)
	tb.ed.Jump(paneHost{s.h}, off, off)
	s.driver().Type(text)
	s.frame()
}

// Attack (2)/(3): a double-click on the line number of a copy's row in an
// item that is partly live maps the copy's target line through the LIVE
// part's place (Snapshot.LiveLine: "the lines between are taken as
// unedited") instead of through the unsaved edits (mapSavedLine). With five
// unsaved lines typed between the live part (line 4) and the copied change
// (line 11), the double-click on "b := 200" lands on line 11, five lines
// above where that change now is (16).
func TestZZP12bPartialCopyLineNumDoubleClickUnsavedBetween(t *testing.T) {
	before, after := p12bMixedSrc(true)
	l, s, _ := openReviewFixture(t, map[string]string{"mix.go": before}, map[string]*string{"mix.go": strPtr(after)}, false)
	w := l.W
	_, cp := p12bMixedItem(t, w)

	p12bTypeAtLine(t, s, w, "mix.go", 7, "// u1\n// u2\n// u3\n// u4\n// u5\n")
	if got := strings.Count(w.tabs["mix.go"].doc.Buf.Snapshot().Text().String(), "\n"); got != 18 {
		t.Fatalf("premise: mix.go has %d lines after typing, want 18", got)
	}
	s.open("keep.go")
	s.settle()
	w.setFocus(s.h, paneRight)

	list := w.ReviewList()
	list.ScrollToItem(cp)
	s.frame()
	s.frame()
	ed := list.EditorOf(cp)
	if ed == nil {
		t.Fatal("premise: the copy has no editor")
	}
	edText := ed.Text()
	off := strings.Index(edText, "b := 200")
	if off < 0 {
		t.Fatalf("premise: no b := 200 in the copy:\n%s", edText)
	}
	list.RevealOffset(cp, off)
	s.frame()
	s.frame()
	top, ok := list.TextOrigin(cp)
	if !ok {
		t.Fatal("premise: the copy is not painted")
	}
	minX, maxX := ed.LineNumX()
	_, rows := ed.PaintedRows()
	edLines := strings.Split(edText, "\n")
	var y float32
	found := false
	for _, pr := range rows {
		if pr.Line >= 0 && pr.Line < len(edLines) && strings.Contains(edLines[pr.Line], "b := 200") {
			y, found = pr.Y, true
			break
		}
	}
	if !found {
		t.Fatalf("premise: no painted row of b := 200 in the copy:\n%s", edText)
	}
	pt := screenOf(w, port.Point{X: (minX + maxX) / 2, Y: top + y + 4})
	s.click(pt, 1)
	s.click(pt, 2)
	tab := waitFileTab(t, s, w, "mix.go")
	if got := curLine1(tab); got != 16 {
		t.Fatalf("copy row of b := 200 opened at line %d, want 16 (11 moved down by the 5 unsaved lines above it)", got)
	}
}

// Attack (2)/(4): the file header's path opens the file's first change by
// line. When that change is the copied part (line 4) and the live part is
// below it (line 11), its line is mapped through the live part's place, as
// if the unsaved lines typed between them (at line 7) were above it: the
// click lands at line 9, not at the change on line 4.
func TestZZP12bPartialCopyPathClickFirstChangeUnsavedBetween(t *testing.T) {
	before, after := p12bMixedSrc(false)
	l, s, _ := openReviewFixture(t, map[string]string{"mix.go": before}, map[string]*string{"mix.go": strPtr(after)}, false)
	w := l.W
	p12bMixedItem(t, w)

	p12bTypeAtLine(t, s, w, "mix.go", 7, "// u1\n// u2\n// u3\n// u4\n// u5\n")
	s.open("keep.go")
	s.settle()
	w.setFocus(s.h, paneRight)

	list := w.ReviewList()
	id := fileHeadID(t, w, "mix.go")
	list.ScrollToItem(id)
	s.frame()
	s.frame()
	s.click(pathCenter(t, list, w.reviewRect(), id, 0), 1)
	tab := waitFileTab(t, s, w, "mix.go")
	if got := curLine1(tab); got != 4 {
		t.Fatalf("path click on mix.go landed on line %d, want its first change at line 4 (edits were typed below it)", got)
	}
}

// p12bCaretLineText is the text of the line the caret of tab tb is on.
func p12bCaretLineText(tb *tab) string {
	tx := tb.doc.Buf.Snapshot().Text()
	ln := tx.OffsetToPoint(tb.ed.Selections().Main().Head).Line
	end := tx.Len()
	if ln+1 < tx.LineCount() {
		end = tx.LineStart(ln + 1)
	}
	return tx.Slice(tx.LineStart(ln), end).String()
}

// Attack (2) CRLF / (4): the review counts a lone CR as the end of a line
// (bytetext), the buffer does not (rope: "\n" only). A copy item's line
// (no live excerpt: its change has a CRLF ending) goes to the buffer as
// that count (lineStartClamped of TargetLine): with one lone CR in an
// unchanged line above, the path click lands one line below the change.
func TestZZP12bLoneCRAboveCopyPathClickOffByOne(t *testing.T) {
	lines := []string{
		"package lone",
		"// a\rb", // a lone CR in a line nobody changed
		"",
		"func F() int {",
		"\tx1 := 1",
		"\tx2 := 2",
		"\tx3 := 3",
		"\tb := 2",
		"\treturn b + x1 + x2 + x3",
		"}",
		"",
	}
	before := strings.Join(lines, "\n")
	ch := append([]string(nil), lines...)
	ch[7] = "\tb := 200\r" // a changed ending: shown only as a copy
	after := strings.Join(ch, "\n")

	l, s, _ := openReviewFixture(t, map[string]string{"lone.go": before}, map[string]*string{"lone.go": strPtr(after)}, false)
	w := l.W
	snap := w.ReviewComposite()
	live := false
	for _, hd := range ffItemsOf(w, "lone.go") {
		if it := snap.ItemOf(hd); it != nil {
			for _, tid := range snap.Texts(it.Content) {
				live = live || snap.PathOf(tid) != ""
			}
		}
	}
	if live {
		t.Fatal("premise: lone.go's change is shown live, not as a copy")
	}
	list := w.ReviewList()
	id := fileHeadID(t, w, "lone.go")
	list.ScrollToItem(id)
	s.frame()
	s.frame()
	s.click(pathCenter(t, list, w.reviewRect(), id, 0), 1)
	tab := waitFileTab(t, s, w, "lone.go")
	if got := p12bCaretLineText(tab); !strings.Contains(got, "b := 200") {
		t.Fatalf("path click on lone.go put the caret on line %d %q, not on its change \"b := 200\" (line 8)", curLine1(tab), got)
	}
}
