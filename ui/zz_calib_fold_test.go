package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

type foldMutSnap struct {
	view.SourceSnapshot
	head, forceFold view.ItemID
	lines           int
}

func (m foldMutSnap) Item(i int) view.Item {
	it := m.SourceSnapshot.Item(i)
	if it.ID == m.forceFold {
		it.Folded = true
	}
	if it.ID == m.head && it.Head != nil { // the head says it (R70a)
		h := *it.Head
		h.Folded = true
		h.Cells = append(slices.Clone(h.Cells), view.HeadCell{Role: view.CellSpring},
			view.HeadCell{Role: view.CellDim, Text: fmt.Sprintf("%d lines", m.lines)})
		it.Head = &h
	}
	return it
}

func plantFold(snap view.SourceSnapshot, head, body view.ItemID) foldMutSnap {
	m := foldMutSnap{SourceSnapshot: snap, head: head, forceFold: body}
	for i := range snap.Len() {
		if it := snap.Item(i); it.ID == body {
			m.lines = reviewcomp.FoldedLines([]view.Item{it})
		}
	}
	return m
}

// BIG: BaseHome includes folded excerpts, so a draft removed-line comment under
// a folded reviewed item reports placeless=false (evicted from tray) and clicking
// it scrolls to the folded excerpt without unfolding it.
//
// ev-calib: finding 12. Added: the tray row itself, with an older row selected. The
// promise is ui/DECISIONS "Every draft has a place on the screen"; that a jump
// opens the fold is the test's own demand, no ruling says it.
func TestZZCalibFoldedBaseCommentPlacelessAndReachable(t *testing.T) {
	l, s, d := codeSurface(t)
	defer l.Close()
	s.size.Y = 1400
	s.frame()
	w := l.W

	p := filepath.Join(w.cfg.Root, Sample)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	out := strings.Replace(string(data), "\tw := r.Dx()\n\th := r.Dy()\n\treturn w * h\n", "\treturn r.Dx() * r.Dy()\n", 1)
	if err := os.WriteFile(p, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	s.until("write and reload", func() bool {
		snap := w.ReviewComposite()
		return !w.Busy() && snap.Doc != nil && len(snap.Doc.Items) >= 2 && strings.Contains(w.Text(), "return r.Dx() * r.Dy()")
	})
	s.frame()

	at, ok := w.CodeRemovedPoint("h := r.Dy()")
	if !ok {
		t.Fatalf("premise: no removed row in view:\n%s", dump(w))
	}
	d.Click(at, 1)
	s.frame()
	if !w.Composing() {
		t.Fatalf("premise: clicking removed row did not open comment box: %q", w.Message())
	}
	d.Type("why inline?")
	d.Key(port.KeyEnter, 0)
	s.frame()

	vs := l.Book.ListBase("")
	if len(vs) != 1 {
		t.Fatalf("premise: expected 1 base comment, got %d", len(vs))
	}
	v := &vs[0]

	// Locate the Area item holding that removed row and mark it Reviewed so its body folds.
	snap := w.ReviewComposite()
	var areaHead, areaBody view.ItemID
	for _, it := range snap.Doc.Items {
		if strings.Contains(strings.Join(it.Decls, ","), "Area") {
			areaHead, _ = snap.Head(it.Content)
			if tx := snap.Texts(it.Content); len(tx) > 0 {
				areaBody = tx[0]
			}
		}
	}
	if areaHead == 0 || areaBody == 0 {
		t.Fatalf("premise: could not find Area item head/body in review composite")
	}

	w.codeAction(s.h, areaHead, reviewcomp.ActMark)
	s.frame()

	snap = w.ReviewComposite()
	var folded bool
	for i := 0; i < snap.Len(); i++ {
		if snap.Item(i).ID == areaBody {
			folded = snap.Item(i).Folded
		}
	}
	if !folded {
		t.Fatalf("premise: expected Area body %v to fold when marked reviewed", areaBody)
	}

	// Because BaseHome skips nothing for Folded, placeless reports false even though
	// the removed row is hidden inside the fold, and jumping does not unfold it.
	if !w.placeless(v) {
		t.Errorf("base comment %s on folded excerpt %v reported placeless=false (invisible on screen and omitted from tray)", v.ID, areaBody)
	}
	bs := w.Document().Buf.Snapshot()
	for ln := range 8 {
		a, z := bs.Text().LineStart(ln+2), bs.Text().LineEnd(ln+2)
		if _, err := l.Book.Add(Sample, comments.Selection{Rev: uint64(bs.Rev()), Start: a, End: z, Quote: bs.Text().Slice(a, z).String()}, "another draft", comments.Human); err != nil {
			t.Fatal(err)
		}
	}
	w.bookChanged()
	w.traySel = w.trayList()[0].ID // an older row is selected
	s.frame()
	s.frame()
	ids, _, _ := w.TrayRows()
	if _, mark := w.CodeMarkOf(v.ID); !mark && !slices.Contains(ids, v.ID) {
		t.Errorf("draft %s has no place on the screen: no mark, and none of the %d tray rows", v.ID, len(ids))
	}
	w.jumpToComment(s.h, v.ID)
	s.frame()

	snap = w.ReviewComposite()
	for i := 0; i < snap.Len(); i++ {
		if snap.Item(i).ID == areaBody && snap.Item(i).Folded {
			t.Errorf("jumpToComment left target folded excerpt %v folded", areaBody)
		}
	}
}

// BIG: Snapshot.Home delegates to lives.Home without skipping folded excerpts,
// hiding gutter marks on lines still visible via an open overlapping excerpt.
//
// ev-calib: finding 13. Unchanged.
func TestZZCalibCommentStaysOnOpenExcerptWhenHomeFolds(t *testing.T) {
	t.Skip("listed, not fixed (front: only crashes, lost text/comments, wrong answers shown as right): calibration #13, a mark's home is folded though an open excerpt shows the line (eleventh manager, 2026-11-22; see notes/NEXT.md)")
	l, s, _ := codeSurface(t)
	defer l.Close()
	s.size.Y = 1400
	s.frame()
	w := l.W

	// Create two adjacent top-level functions separated by a single line so both items'
	// context windows cover the boundary between them.
	p := filepath.Join(w.cfg.Root, Sample)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	idx := strings.Index(text, "func (r Rect) Area()")
	if idx < 0 {
		t.Fatalf("premise: Area not found in %s", Sample)
	}
	// Modify Dy AND Area so two separate items exist, then expand Dy's context
	// via Grow so its excerpt overlaps "// Area returns the area of r." with Area.
	text = strings.Replace(text, "func (r Rect) Dy() float64 { return r.Max.Y - r.Min.Y }",
		"func (r Rect) Dy() float64 { return r.Max.Y - r.Min.Y + 0 }", 1)
	text = strings.Replace(text, "func (r Rect) Area() float64 {",
		"func (r Rect) Area(scale float64) float64 {", 1)
	text = strings.Replace(text, "return w * h", "return w * h * scale", 1)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	s.until("write and reload", func() bool {
		snap := w.ReviewComposite()
		return !w.Busy() && snap.Doc != nil && len(snap.Doc.Items) >= 3 && strings.Contains(w.Text(), "Area(scale")
	})
	s.frame()

	snap := w.ReviewComposite()
	// Grow Dy's excerpt downward so both Dy and Area cover "// Area returns the area of r.".
	for _, it := range snap.Doc.Items {
		if strings.Contains(strings.Join(it.Decls, ","), "Dy") {
			for _, id := range snap.Texts(it.Content) {
				w.rv.code.src.Grow(id, 0, 4)
			}
		}
	}
	s.frame()
	snap = w.ReviewComposite()

	buf := w.rv.code.bufs.Open(Sample)
	if buf == nil {
		t.Fatalf("premise: sample buffer not open")
	}
	bsnap := buf.Buf.Snapshot()
	bt := bsnap.Text()
	lineAnchor := "// Area returns the area of r."
	off := strings.Index(bt.String(), lineAnchor)
	if off < 0 {
		t.Fatalf("premise: %q not in buffer", lineAnchor)
	}
	line := strings.Count(bt.String()[:off], "\n")
	v, err := l.Book.Add(Sample, comments.Selection{
		Rev:   uint64(bsnap.Rev()),
		Start: off,
		End:   off + len(lineAnchor),
		Quote: lineAnchor,
	}, "overlap comment", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	s.frame()

	covering := 0
	for i := 0; i < snap.Len(); i++ {
		item := snap.Item(i)
		if item.Kind == view.TextWindow && !item.Folded && item.Text != nil && item.Text.Path == Sample && item.Text.Window != nil {
			if win, ok := item.Text.Window(bsnap); ok && !win.Hide && win.First <= line && line <= win.Last {
				covering++
			}
		}
	}
	if covering < 2 {
		t.Fatalf("premise: expected >= 2 distinct open TextWindow items covering line %d, got %d", line, covering)
	}

	homeID, _, _, ok := snap.Home(Sample, bsnap, line, line)
	if !ok {
		t.Fatalf("premise: expected snap.Home to find an excerpt containing line %d (%q)", line, lineAnchor)
	}
	homeItem := snap.ItemOf(homeID)
	if homeItem == nil {
		t.Fatalf("premise: homeID %v has no review item", homeID)
	}
	headID, ok := snap.Head(homeItem.Content)
	if !ok {
		t.Fatalf("premise: no head for %x", homeItem.Content)
	}
	// Mark the item owning homeID reviewed so homeID folds, while the overlapping item stays open.
	w.codeAction(s.h, headID, reviewcomp.ActMark)
	s.frame()

	snap = w.ReviewComposite()
	newHome, _, _, ok := snap.Home(Sample, buf.Buf.Snapshot(), line, line)
	if !ok {
		t.Fatalf("after folding %v, snap.Home returned ok=false even though an overlapping open excerpt shows line %d", homeID, line)
	}
	for i := 0; i < snap.Len(); i++ {
		if snap.Item(i).ID == newHome && snap.Item(i).Folded {
			_, markVisible := w.CodeMarkOf(v.ID)
			t.Fatalf("Snapshot.Home picked folded excerpt %v instead of an open overlapping excerpt; CodeMarkOf=%v", newHome, markVisible)
		}
	}
	if _, markVisible := w.CodeMarkOf(v.ID); !markVisible {
		t.Fatalf("expected live comment gutter mark to remain visible on open overlapping excerpt (home=%v)", newHome)
	}
}

// SMALL: DECISIONS.md says marking an item reviewed collapses it immediately when
// opened, yet markMany fails to clear rv.code.open[it.Content], leaving a previously
// opened item unfolded after bulk marking.
//
// ev-calib: finding 14.
func TestZZCalibBulkMarkFoldsPreviouslyOpenedItem(t *testing.T) {
	l, s, _ := codeSurface(t)
	defer l.Close()
	w := l.W

	it, headID, bodyID := onlyItem(t, w)
	// First mark reviewed so it folds, then open it with ActFold, then unmark it, then bulk-mark it reviewed.
	w.codeAction(s.h, headID, reviewcomp.ActMark)
	s.frame()
	// Port: ActFold and rv.code.open are gone (R69, R69a): a folded item is opened
	// by a press on its head, and an open one is one not in rv.code.fold.
	if !w.rv.code.fold[it.Content] {
		t.Fatalf("premise (R69a): the mark did not fold the item")
	}
	r, ok := w.ReviewList().ItemRect(headID)
	if !ok {
		t.Fatalf("premise: the folded head was not painted")
	}
	s.driver().Click(reviewPoint(w, port.Point{X: r.Max.X - 4, Y: (r.Min.Y + r.Max.Y) / 2}), 1)
	s.frame()
	if w.rv.code.fold[it.Content] {
		t.Fatalf("premise: a press on the folded head did not open it: %q", w.Message())
	}
	w.codeAction(s.h, headID, reviewcomp.ActMark) // unmark so it's open + unreviewed
	s.frame()

	// Trigger bulk marking via a real bulk-mark header cell (mark file / mark lane).
	snap := w.ReviewComposite()
	var bulkID view.ItemID
	var bulkAct string
	for i := 0; i < snap.Len() && bulkAct == ""; i++ {
		n := snap.Item(i)
		if n.Kind == view.Header && n.Head != nil {
			for _, cell := range n.Head.Cells {
				if cell.Action == reviewcomp.ActMarkFile || strings.HasPrefix(cell.Action, reviewcomp.ActMarkLane) {
					bulkID = n.ID
					bulkAct = cell.Action
					break
				}
			}
		}
	}
	if bulkAct == "" {
		t.Fatalf("premise: no bulk-mark header button found in snapshot")
	}
	w.codeAction(s.h, bulkID, bulkAct)
	s.frame()

	snap = w.ReviewComposite()
	for i := 0; i < snap.Len(); i++ {
		if snap.Item(i).ID == bodyID {
			if !snap.Item(i).Folded {
				t.Fatalf("bulk-marked reviewed item stayed unfolded because rv.code.open was not cleared")
			}
			return
		}
	}
	t.Fatalf("premise: body excerpt %v missing from snapshot", bodyID)
}
