package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// In file|file with a comment in the tray, clicking a crumb on the unfocused
// file side's header triggers focusSide -> relayout() (which moves the tray
// onto that side, changing body[hp] while head[hp] stays put). relayout() must
// not wipe the header's painted-tab guard and silently drop pressCrumbs.
func TestRev2Roles8UnfocusedFileCrumbClickWithTray(t *testing.T) {
	mid := func(r port.Rect) port.Point {
		return port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}
	}
	w, s, _ := newSearchIn(t, map[string]string{
		"sub1/a.go": "package sub1\n\nfunc Alpha() {}\n",
		"sub2/b.go": "package sub2\n\nfunc Beta() {}\n",
	})
	s.open("sub1/a.go")
	s.open("sub2/b.go")
	w.Open(s.h, "sub2/b.go", nil)
	s.settle()
	s.key("ctrl-cmd-right") // file|file: sub1/a.go on paneLeft, sub2/b.go on paneRight
	s.settle()
	w.focusSide(s.h, paneLeft)
	s.frame()
	wantKinds(t, w, "file|file")

	// Add a comment so the comment tray is visible on the file role's side.
	snap := w.sides[paneLeft].cur.file.doc.Buf.Snapshot()
	if _, err := w.cfg.Book.Add("sub1/a.go", comments.Selection{
		Rev:   uint64(snap.Rev()),
		Start: 0,
		End:   len("package sub1"),
		Quote: "package sub1",
	}, "note", comments.Human); err != nil {
		t.Fatalf("Add comment: %v", err)
	}
	w.BookChanged()
	s.frame()
	if w.lay.tray.Dy() <= 0 {
		t.Fatalf("setup: expected visible comment tray, got %+v", w.lay.tray)
	}

	// Find the painted "sub2" crumb on the unfocused paneRight header.
	var sub2Pt port.Point
	found := false
	for _, c := range w.lay.fileHeads[paneRight].Crumbs {
		if c.Text == "sub2" {
			sub2Pt = port.Point{
				X: w.lay.head[paneRight].Min.X + c.X + c.W/2,
				Y: mid(w.lay.head[paneRight]).Y,
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("setup: no 'sub2' crumb in paneRight header: %+v", w.lay.fileHeads[paneRight].Crumbs)
	}

	// Click the unfocused paneRight's "sub2" crumb.
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: sub2Pt})
	s.frame()
	if !w.dropdown.open() || filepath.Base(w.dropdown.dir) != "sub2" || w.dropdown.side != paneRight {
		var dir string
		var side paneID = noSide
		if w.dropdown != nil {
			dir, side = w.dropdown.dir, w.dropdown.side
		}
		t.Fatalf("clicking unfocused paneRight 'sub2' crumb with tray visible: open=%v dir=%q side=%v (want open, sub2, paneRight)",
			w.dropdown.open(), dir, side)
	}
}

// In a bottom-split file|file layout, when paneLeft's open dropdown extends
// downward over paneRight's header crumbs, clicking a visible dropdown row
// painted over paneRight's header must act on that dropdown row (R36), not
// click through the dropdown onto paneRight's occluded crumb.
func TestRev2Roles8BottomSplitDropdownOverOtherHeader(t *testing.T) {
	mid := func(r port.Rect) port.Point {
		return port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}
	}
	var src strings.Builder
	src.WriteString("package sub1\n\n")
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&src, "func Func%02d() {}\n\n", i)
	}
	w, s, _ := newSearchIn(t, map[string]string{
		"sub1/a.go": src.String(),
		"sub2/b.go": "package sub2\n\nfunc Beta() {}\n",
	})
	s.size = port.Point{X: 700, Y: 500}
	s.open("sub1/a.go")
	s.open("sub2/b.go")
	w.Open(s.h, "sub2/b.go", nil)
	s.settle()
	s.key("ctrl-cmd-right") // bottom split at 700px wide
	s.settle()
	if !w.bottom {
		w.turnSplit(s.h)
	}
	w.sides[paneLeft].cur.ed.SelectRange(paneHost{s.h}, len("package sub1\n\nfunc "), len("package sub1\n\nfunc "))
	w.focusSide(s.h, paneLeft)
	s.frame()
	s.frame()
	wantKinds(t, w, "file|file")

	// Open paneLeft's outline dropdown.
	d := w.lay.fileHeads[paneLeft].Decl
	if d.W <= 0 {
		t.Fatalf("setup: paneLeft has no Decl crumb")
	}
	declLeft := port.Point{X: w.lay.head[paneLeft].Min.X + d.X + d.W/2, Y: mid(w.lay.head[paneLeft]).Y}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: declLeft})
	s.frame()
	if !w.dropdown.open() || w.dropdown.dir != outlineKey || w.dropdown.side != paneLeft {
		t.Fatalf("setup: paneLeft outline did not open: open=%v dir=%q side=%v", w.dropdown.open(), w.dropdown.dir, w.dropdown.side)
	}

	// Find a point inside paneLeft's painted dropdown rows that also overlaps a
	// crumb on paneRight's occluded header underneath.
	var overlap port.Point
	found := false
	for _, c := range w.lay.fileHeads[paneRight].Crumbs {
		pt := port.Point{
			X: w.lay.head[paneRight].Min.X + c.X + c.W/2,
			Y: mid(w.lay.head[paneRight]).Y,
		}
		if in(w.lay.dropRows, pt) {
			overlap = pt
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("setup: paneLeft dropRows %+v did not overlap any paneRight crumb in head %+v (crumbs=%+v)",
			w.lay.dropRows, w.lay.head[paneRight], w.lay.fileHeads[paneRight].Crumbs)
	}

	// Click the visible dropdown row at overlap. It must select that outline
	// entry in paneLeft (keeping paneLeft focused and closing the dropdown),
	// NOT click through to paneRight's occluded crumb and open paneRight's dropdown.
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: overlap})
	s.frame()
	if w.dropdown.open() {
		t.Fatalf("clicking visible paneLeft dropdown row over paneRight header opened/kept dropdown (dir=%q side=%v) instead of selecting the dropdown row",
			w.dropdown.dir, w.dropdown.side)
	}
	if w.kside != paneLeft {
		t.Fatalf("clicking visible paneLeft dropdown row over paneRight header stole focus to side %v (want paneLeft)", w.kside)
	}
}

// Moving the active tab out of a side with moveTab (ctrl-cmd-right) reveals its
// neighbour tab on the source side; the source side's crumbBack must reset to 0
// so the newly revealed file does not inherit the moved file's stepped crumbs.
func TestRev2Roles8MoveTabResetsSourceCrumbBack(t *testing.T) {
	mid := func(r port.Rect) port.Point {
		return port.Point{X: (r.Min.X + r.Max.X) / 2, Y: (r.Min.Y + r.Max.Y) / 2}
	}
	w, s, _ := newSearchIn(t, map[string]string{
		"d1/d2/d3/d4/d5/d6/alpha.go": "package alpha\n",
		"x1/x2/x3/x4/x5/x6/beta.go":  "package beta\n",
	})
	s.size = port.Point{X: 500, Y: 500}
	s.open("d1/d2/d3/d4/d5/d6/alpha.go")
	s.open("x1/x2/x3/x4/x5/x6/beta.go")
	w.focusSide(s.h, paneLeft)
	s.frame()
	if w.sides[paneLeft].cur == nil || w.sides[paneLeft].cur.file.path != "x1/x2/x3/x4/x5/x6/beta.go" {
		t.Fatalf("setup: expected beta.go active on paneLeft, got %v", w.sides[paneLeft].cur)
	}
	if !w.lay.fileHeads[paneLeft].Prev.On {
		t.Fatalf("setup: expected Prev arrow on paneLeft: %+v", w.lay.fileHeads[paneLeft].Prev)
	}

	// Step crumbs back on beta.go.
	prevPt := port.Point{
		X: w.lay.head[paneLeft].Min.X + w.lay.fileHeads[paneLeft].Prev.X + w.lay.fileHeads[paneLeft].Prev.W/2,
		Y: mid(w.lay.head[paneLeft]).Y,
	}
	w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Button: port.ButtonPrimary, Pos: prevPt})
	s.frame()
	if !w.lay.fileHeads[paneLeft].Next.On || w.sides[paneLeft].crumbBack == 0 {
		t.Fatalf("setup: Prev click did not step beta.go crumbs back (Next.On=%v crumbBack=%d)",
			w.lay.fileHeads[paneLeft].Next.On, w.sides[paneLeft].crumbBack)
	}

	// Move beta.go to paneRight; alpha.go becomes active on paneLeft.
	s.key("ctrl-cmd-right")
	s.settle()
	s.frame()
	if w.sides[paneLeft].cur == nil || w.sides[paneLeft].cur.file.path != "d1/d2/d3/d4/d5/d6/alpha.go" {
		t.Fatalf("setup: expected alpha.go active on paneLeft after moveTab, got %v", w.sides[paneLeft].cur)
	}
	if w.sides[paneLeft].crumbBack != 0 || w.lay.fileHeads[paneLeft].Next.On {
		t.Errorf("moveTab leaked beta.go's crumbBack onto newly revealed alpha.go on paneLeft: crumbBack=%d Next.On=%v",
			w.sides[paneLeft].crumbBack, w.lay.fileHeads[paneLeft].Next.On)
	}
}
