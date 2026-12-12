package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// cr2LiveFile is one live file (inside the cap) with two changed functions
// far apart, so it makes two live items with text.
func cr2LiveSurface(t *testing.T) (*Loop, *surface, []*reviewdoc.Item) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	var oldA, newA strings.Builder
	oldA.WriteString("package p\n\nfunc A() int {\n\treturn 1\n}\n")
	newA.WriteString("package p\n\nfunc A() int {\n\treturn 2\n}\n")
	for i := range 30 {
		fmt.Fprintf(&oldA, "// filler %02d\n", i)
		fmt.Fprintf(&newA, "// filler %02d\n", i)
	}
	oldA.WriteString("func B() int {\n\treturn 10\n}\n")
	newA.WriteString("func B() int {\n\treturn 20\n}\n")
	if _, err := NewScratchWorkspace(root, map[string]string{"open.txt": "open\n", "a.go": oldA.String()}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte(newA.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "open.txt", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	w := l.W
	s := newSurface(t, w)
	s.size = port.Point{X: 1100, Y: 700}
	s.settle()
	s.until("review loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 2
	})
	for range 3 {
		s.frame()
	}
	var items []*reviewdoc.Item
	for _, it := range w.rv.shown.Items {
		if it.NewPath == "a.go" {
			items = append(items, it)
		}
	}
	if len(items) < 2 {
		l.Close()
		t.Fatalf("premise: want 2 live items in a.go, got %d", len(items))
	}
	return l, s, items
}

// TestZZCR2LiveItemFoldKeptOverEditElsewhereAfterFileOpened: a LIVE item
// with text, folded by hand, in a file folded and opened again (cv.opened),
// keeps its fold when the person types in another part of the file (its own
// lines do not change). On editor 22398ff58 it stays folded (only drift ends
// a live item's fold, R69a/job B); the piece's second loop in
// dropDriftedFolds compares the whole tab's hash for every item in
// changedFolded, live ones included, and opens it.
func TestZZCR2LiveItemFoldKeptOverEditElsewhereAfterFileOpened(t *testing.T) {
	l, s, items := cr2LiveSurface(t)
	defer l.Close()
	w := l.W
	a, b := items[0], items[1]
	if w.ReviewComposite().Drifted(a.Content) {
		t.Fatal("premise: A drifted at load")
	}

	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("a.go open", func() bool { return w.cur != nil && w.cur.path == "a.go" })

	w.setFolds(true, a.Content)
	for range 3 {
		s.frame()
	}
	if !w.rv.code.fold[a.Content] {
		t.Fatal("premise: A did not fold")
	}

	// fold the file and open it: its items are now "opened from a fold"
	ffFold(t, w, s, a.Header.Title, true)
	ffFold(t, w, s, a.Header.Title, false)
	if !w.rv.code.fold[a.Content] {
		t.Fatal("premise: A's fold did not come back with the file")
	}

	// type in B's lines: A's lines are untouched
	w.setFocus(s.h, paneLeft)
	if err := s.driver().GoTo("return 20"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("/*x*/ ")
	for range 4 {
		s.frame()
	}
	if !w.tabs["a.go"].doc.Modified() {
		t.Fatal("premise: a.go not modified")
	}
	snap := w.ReviewComposite()
	if snap.Drifted(a.Content) && snap.LiveSig(a.Content) != w.rv.code.foldSig[a.Content] {
		t.Fatal("premise: A's own lines drifted")
	}
	_ = b
	if !w.rv.code.fold[a.Content] {
		t.Fatalf("live item A (folded by hand, its lines untouched) opened when the person typed in B's lines of a file opened from a fold; editor keeps it folded (changedFolded[A]=%v)", w.changedFolded()[a.Content])
	}
}

// TestZZCR2TickedLiveItemFoldKeptOverEditElsewhereAfterFileOpened: the same
// with A folded by its tick (autoFold) rather than by hand.
func TestZZCR2TickedLiveItemFoldKeptOverEditElsewhereAfterFileOpened(t *testing.T) {
	l, s, items := cr2LiveSurface(t)
	defer l.Close()
	w := l.W
	a := items[0]

	w.markItem(a)
	for range 3 {
		s.frame()
	}
	if !w.rv.code.fold[a.Content] {
		t.Fatal("premise: A did not fold on its tick")
	}
	ffFold(t, w, s, a.Header.Title, true)
	ffFold(t, w, s, a.Header.Title, false)

	w.setFocus(s.h, paneLeft)
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.until("a.go open", func() bool { return w.cur != nil && w.cur.path == "a.go" })
	if err := s.driver().GoTo("return 20"); err != nil {
		t.Fatal(err)
	}
	s.driver().Type("/*x*/ ")
	for range 4 {
		s.frame()
	}
	if !w.rv.code.fold[a.Content] {
		t.Fatalf("ticked live item A opened when the person typed in B's lines of a file opened from a fold; editor keeps it folded (changedFolded[A]=%v)", w.changedFolded()[a.Content])
	}
}
